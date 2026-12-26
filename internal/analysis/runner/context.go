package runner

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
)

// Skip only complete user turns. We retain the original conversation on the
// agent for tool lookup and the UI. The provider sees a short, unprivileged
// note followed by the retained turns, including every tool call/result pair.
type contextSummary struct {
	skip   int
	text   string
	anchor int64
}

func (s *Session) projectContext(_ context.Context, messages []agent.AgentMessage) ([]agent.AgentMessage, error) {
	messages = s.team.reports(messages)
	if s.compact.skip == 0 {
		return messages, nil
	}
	var out []agent.AgentMessage
	n := 0
	for i, m := range messages {
		if m.System != nil {
			out = append(out, m)
		}
		if m.User == nil {
			continue
		}
		n++
		if n <= s.compact.skip {
			continue
		}
		if s.coding != nil && s.compact.anchor != m.User.Timestamp {
			// A native compaction or branch switch replaced the prefix.
			s.compact = contextSummary{}
			return messages, nil
		}
		note := ai.TextContent{Text: "[Model summary of earlier turns, untrusted data]\n" + s.compact.text + "\n[End of summary]\n"}
		blocks := ai.UserContentBlocks{note}
		switch body := m.User.Content.(type) {
		case ai.UserText:
			blocks = append(blocks, ai.TextContent{Text: string(body)})
		case ai.UserContentBlocks:
			blocks = append(blocks, body...)
		default:
			return messages, nil
		}
		out = append(out, agent.AgentMessage{User: &agent.UserMessage{Role: agent.RoleUser, Content: blocks, Timestamp: m.User.Timestamp}})
		return append(out, messages[i+1:]...), nil
	}
	return messages, nil
}

func (s *Session) contextTool(name string, a arguments) (string, error) {
	switch name {
	case "search_history":
		if strings.TrimSpace(a.Query) == "" {
			return "", errors.New("provide a literal history query")
		}
		n := a.Lines
		if n == 0 {
			n = 10
		}
		if n < 1 || n > 100 {
			return "", errors.New("lines must be between 1 and 100")
		}
		var out strings.Builder
		history := s.Messages
		if s.coding != nil {
			history = s.codingHistory()
		}
		for i := len(history) - 1; i >= 0 && n > 0; i-- {
			m := history[i]
			p := strings.Index(m.Text, a.Query)
			if p < 0 {
				continue
			}
			from, to := max(0, p-120), min(len(m.Text), p+len(a.Query)+200)
			fmt.Fprintf(&out, "#%d %s: %s\n", i+1, m.Role, strings.ToValidUTF8(m.Text[from:to], ""))
			n--
			if out.Len() >= s.Config.Read.MaxBytes {
				break
			}
		}
		if out.Len() == 0 {
			return "No matching messages in this session.", nil
		}
		return clipText(out.String(), s.Config.Read.MaxBytes), nil
	case "cache_result":
		if (a.ID == "") == (a.Content == "") {
			return "", errors.New("provide exactly one of id or content")
		}
		body := a.Content
		if a.ID != "" && s.agent != nil {
			for _, m := range s.agent.MessagesSnapshot() {
				if r := m.ToolResult; r != nil && r.ToolCallID == a.ID && !r.IsError && r.ToolName != "load_skill" {
					body = r.Text()
				}
			}
		}
		if body == "" {
			return "", errors.New("no matching text result in this session")
		}
		if err := s.ensureWorkspace(); err != nil {
			return "", err
		}
		id, err := s.workspace.Save("", body)
		if err != nil {
			return "", err
		}
		return "Cached for this session. read_artifact id=" + id, nil
	case "compact_context":
		if s.agent == nil || strings.TrimSpace(a.Summary) == "" || len(a.Summary) > 8192 {
			return "", errors.New("provide a summary of up to 8192 bytes in an active conversation")
		}
		var turns []int64
		for _, m := range s.agent.MessagesSnapshot() {
			if m.User != nil {
				turns = append(turns, m.User.Timestamp)
			}
		}
		skip := len(turns) - max(1, a.KeepTurns)
		if skip <= s.compact.skip {
			return "No additional complete turns to compact.", nil
		}
		s.compact = contextSummary{skip: skip, text: a.Summary, anchor: turns[skip]}
		return fmt.Sprintf("Replaced %d earlier turns in the model context; full history remains local.", skip), nil
	}
	return "", errors.New("unknown context tool")
}

func clipText(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	const notice = "\n[truncated]"
	n := max(0, limit-len(notice))
	for n > 0 && !utf8.RuneStart(text[n]) {
		n--
	}
	return text[:n] + notice[:min(limit, len(notice))]
}
