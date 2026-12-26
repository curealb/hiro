package runner

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"unicode/utf8"

	"github.com/Pi-in-Go/PiG/ai"
)

// One snapshot per member and read tool. A child has no access to the
// parent's artifact store. In particular, paging must never re-run a wait,
// acknowledge new mail, or reveal a sibling's private messages.
type pendingPage struct {
	cursor, id, rest string
}

type resultPage struct {
	Chunk  string `json:"chunk"`
	Cursor string `json:"cursor,omitempty"`
}

func (t *memberTool) paged() bool {
	switch t.name {
	case "list_agents", "wait_agent", "read_mailbox", "task_get", "task_list":
		return true
	}
	return false
}

func (t *memberTool) Schema() ai.ToolSchema {
	schema := t.tool.Schema()
	if t.paged() {
		schema.Parameters["properties"].(map[string]any)["cursor"] = map[string]any{
			"type": "string", "minLength": 1,
			"description": "For a chunked result, repeat this call with the returned cursor. Concatenate chunk strings until no cursor remains.",
		}
	}
	return schema
}

func (t *memberTool) boundedResult(ctx context.Context, a arguments, limit int) (string, error) {
	// Allow room for an ID/status receipt or a cursor plus one escaped rune.
	// send_message and close_agent have fixed short acknowledgement strings.
	minimum := 64
	switch t.name {
	case "send_message":
		minimum = len("message queued")
	case "close_agent":
		minimum = len("agent closed")
	}
	if limit < minimum {
		return "", fmt.Errorf("insufficient result budget (%d bytes required); operation not run", minimum)
	}
	if a.Cursor != "" || t.page.cursor != "" && (t.name == "read_mailbox" || t.name == "wait_agent") {
		t.s.team.mu.Lock()
		err := t.s.checkAgentTool(ctx, t.actor, t.name)
		t.s.team.mu.Unlock()
		if err != nil {
			return "", err
		}
		if a.Cursor == "" {
			return "", fmt.Errorf("finish the pending result with cursor %s first", t.page.cursor)
		}
		if a.Cursor != t.page.cursor || a.ID != t.page.id {
			return "", errors.New("invalid or expired result cursor")
		}
		return t.nextPage(limit)
	}

	text, err := t.s.agentToolAs(ctx, t.actor, t.name, a)
	if err != nil {
		return "", err
	}
	t.page = pendingPage{}
	if len(text) <= limit {
		return text, nil
	}
	if t.paged() {
		t.page = pendingPage{id: a.ID, rest: text}
		return t.nextPage(limit)
	}
	// Mutation responses can echo a long task description or a previous
	// worker result. Preserve the server-assigned identity and final status.
	var receipt struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal([]byte(text), &receipt); err != nil {
		return "", err
	}
	return memberJSON(receipt)
}

// Count the encoded JSON, including framing, cursor and escaping. Each page
// is independently valid UTF-8 and concatenating chunks is lossless.
func (t *memberTool) nextPage(limit int) (string, error) {
	rest := t.page.rest
	cursor := rand.Text()
	empty, _ := json.Marshal(resultPage{Cursor: cursor})
	available := limit - len(empty) + len(`""`)
	prefix := func(n int) string {
		for n > 0 && n < len(rest) && !utf8.RuneStart(rest[n]) {
			n--
		}
		return rest[:n]
	}
	end := sort.Search(min(len(rest), available)+1, func(i int) bool {
		raw, _ := json.Marshal(prefix(i))
		return len(raw) > available
	})
	chunk := prefix(end - 1)
	if len(chunk) == len(rest) {
		t.page = pendingPage{}
		return memberJSON(resultPage{Chunk: chunk})
	}
	t.page.rest = rest[len(chunk):]
	t.page.cursor = cursor
	return memberJSON(resultPage{Chunk: chunk, Cursor: cursor})
}
