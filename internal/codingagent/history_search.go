package codingagent

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const historyResponseLimit = 32 << 10

type HistorySearchRequest struct {
	Query string `json:"query"`
	Limit *int   `json:"limit,omitempty"`
	Role  string `json:"role,omitempty"`
}

type HistoryMatch struct {
	SessionID string `json:"sessionId"`
	EntryID   string `json:"entryId"`
	Timestamp string `json:"timestamp"`
	Role      string `json:"role"`
	ToolName  string `json:"toolName,omitempty"`
	Snippet   string `json:"snippet"`
	at        time.Time
}

type HistorySearchResult struct {
	Matches   []HistoryMatch `json:"matches"`
	Truncated bool           `json:"truncated"`
	Partial   bool           `json:"partial,omitempty"`
}

// Search keeps only the best limit matches while walking one session at a time.
func (h *HistoryService) Search(ctx context.Context, req HistorySearchRequest) (HistorySearchResult, error) {
	var out HistorySearchResult
	query := strings.ToLower(strings.TrimSpace(req.Query))
	if query == "" {
		return out, errors.New("history_search: query is required")
	}
	limit := 10
	if req.Limit != nil {
		limit = *req.Limit
	}
	if limit < 1 || limit > 30 {
		return out, errors.New("history_search: limit must be 1..30")
	}
	switch req.Role {
	case "", "all":
		req.Role = ""
	case "user", "assistant", "toolCall", "toolResult":
	default:
		return out, errors.New("history_search: unsupported role")
	}
	sources, partial, err := h.sources(ctx)
	if err != nil {
		return out, err
	}
	out.Partial = partial
	out.Matches = make([]HistoryMatch, 0, limit+1)
	visit := func(r HistoryRecord) {
		if req.Role != "" && r.Role != req.Role {
			return
		}
		folded := strings.ToLower(r.Content)
		i := strings.Index(folded, query)
		if i < 0 && !strings.Contains(strings.ToLower(r.ToolName), query) {
			return
		}
		at, _ := time.Parse(time.RFC3339Nano, r.Timestamp)
		match := HistoryMatch{SessionID: r.SessionID, EntryID: r.EntryID, Timestamp: r.Timestamp, Role: r.Role, ToolName: r.ToolName, at: at}
		pos, _ := slices.BinarySearchFunc(out.Matches, match, compareHistory)
		if len(out.Matches) == limit {
			out.Truncated = true
		}
		if pos >= limit {
			return
		}
		match.Snippet = historySnippet(r.Content, utf8.RuneCountInString(folded[:max(i, 0)]), utf8.RuneCountInString(query))
		out.Matches = slices.Insert(out.Matches, pos, match)
		if len(out.Matches) > limit {
			out.Matches = out.Matches[:limit]
		}
	}
	for _, src := range sources {
		s, err := h.open(ctx, src)
		if err == nil {
			err = walkHistory(ctx, s, query, visit)
		}
		if ctx.Err() != nil {
			return HistorySearchResult{}, ctx.Err()
		}
		if err != nil {
			out.Partial = true
		}
	}
	for len(out.Matches) > 0 {
		raw, _ := json.Marshal(out)
		if len(raw) <= historyResponseLimit {
			break
		}
		out.Truncated = true
		out.Matches = out.Matches[:len(out.Matches)-1]
	}
	return out, nil
}

func compareHistory(a, b HistoryMatch) int {
	return cmp.Or(b.at.Compare(a.at), strings.Compare(a.SessionID, b.SessionID), strings.Compare(a.EntryID, b.EntryID), strings.Compare(a.Role, b.Role))
}

func historySnippet(text string, position, width int) string {
	const size = 240
	n := utf8.RuneCountInString(text)
	if n <= size {
		return text
	}
	start := min(n-size, max(0, position-max(0, size-width)/2))
	var first, index int
	for i := range text {
		if index == start {
			first = i
		}
		if index == start+size {
			return strings.Clone(text[first:i])
		}
		index++
	}
	return strings.Clone(text[first:])
}
