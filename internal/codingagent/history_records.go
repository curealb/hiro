package codingagent

import (
	"context"
	"encoding/json"
	"regexp/syntax"
	"strings"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/internal/lazyregexp"
)

// HistoryRecord is a model-visible part of a log entry. One assistant entry
// can contain text and several tool calls with the same entry ID.
type HistoryRecord struct {
	SessionID  string `json:"sessionId"`
	EntryID    string `json:"entryId"`
	Timestamp  string `json:"timestamp"`
	Role       string `json:"role"`
	ToolName   string `json:"toolName,omitempty"`
	ToolCallID string `json:"toolCallId,omitempty"`
	Content    string `json:"content"`
	IsError    bool   `json:"isError,omitempty"`
	ExitCode   *int   `json:"exitCode,omitempty"`
	Truncated  bool   `json:"truncated,omitempty"`
}

const historyMask = "[redacted]"

var (
	historyPrivateKey = lazyregexp.New(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?(?:-----END [A-Z0-9 ]*PRIVATE KEY-----|$)`)
	historyToken      = lazyregexp.New(`(?i)\b(?:(?:bearer|basic)[ \t]+[a-z0-9._+/=-]+|(?:sk-|gh[pousr]_|github_pat_|xox[baprs]-)[a-z0-9_-]{12,}|AKIA[A-Z0-9]{16})`)
	historyCredential = lazyregexp.New(`(?i)(\b[\w-]*(?:api[_-]?key|access[_-]?key|private[_-]?key|password|passwd|secret|token|authorization|cookie)[\w-]*["']?\s*[:=]\s*|--(?:password|token|api-key|secret)\s+)(?:"(?:\\.|[^"\\])*"|'[^']*'|[^\s,;&"']+)`)
	historyURLAuth    = lazyregexp.New(`(://)[^/\s@]+@`)
)

// Redact before matching or clipping, including when a secret crosses the
// edge of a snippet. This is best effort for free-form shell output.
func redactHistory(text string) string {
	// Indexing visits every record. Skip a regexp only if none of its
	// required literals can occur. Keep these guards in sync with the rules
	// above. Go's case-insensitive regexp also folds long s to ASCII s.
	if strings.Contains(text, "-----BEGIN ") {
		text = historyPrivateKey.ReplaceAllString(text, historyMask)
	}
	lower := strings.ToLower(text)
	if hasHistoryTokenMarker(text, lower) {
		text = historyToken.ReplaceAllString(text, historyMask)
	}
	if strings.Contains(text, "://") {
		text = historyURLAuth.ReplaceAllString(text, "$1"+historyMask+"@")
	}
	if containsHistoryMarker(lower, "key", "pass", "secret", "token", "authorization", "cookie", "ſ") {
		text = historyCredential.ReplaceAllString(text, "$1"+historyMask)
	}
	return text
}

// The token rule requires a word boundary. Avoid matching "sk-" inside
// "task-..." in ordinary logs. Folding can change byte offsets and word
// boundaries, so only check the preceding byte in unchanged text.
func hasHistoryTokenMarker(text, lower string) bool {
	for _, marker := range []string{"bearer", "basic", "sk-", "gh", "github_pat_", "xox", "akia", "ſ"} {
		for rest := lower; ; {
			i := strings.Index(rest, marker)
			if i < 0 {
				break
			}
			if text != lower || i == 0 || !syntax.IsWordChar(rune(rest[i-1])) || marker == "ſ" {
				return true
			}
			rest = rest[i+1:]
		}
	}
	return false
}

func containsHistoryMarker(text string, markers ...string) bool {
	for _, marker := range markers {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

func historyTool(name string) bool { return name == "history_read" || name == "history_search" }

// walkHistory follows the complete branch, including pre-compaction records.
// Only the latest edit on that branch controls visibility of a given entry.
func walkHistory(ctx context.Context, s *Session, query string, visit func(HistoryRecord)) error {
	return walkHistoryRefs(ctx, s, s.BranchRefs(), query, visit)
}

// A suffix is safe only for a straight append with no context edits.
func walkHistoryRefs(ctx context.Context, s *Session, refs []BranchRef, query string, visit func(HistoryRecord)) error {
	// A replacement can create a match inside the mask or across its edges.
	// In those cases (and for reads) pass every record through redaction.
	// Search always verifies the final match on the redacted record.
	if strings.Contains(historyMask, query) || strings.ContainsAny(query, "[]") {
		query = ""
	}
	send := func(r HistoryRecord, text string) {
		if query != "" && !strings.Contains(strings.ToLower(text), query) && !strings.Contains(strings.ToLower(r.ToolName), query) {
			return
		}
		r.Content = redactHistory(text)
		visit(r)
	}
	var edits []string
	for _, ref := range refs {
		if ref.Type == "context_edit" {
			edits = append(edits, ref.ID)
		}
	}
	changes, err := s.ReadEntries(ctx, edits)
	if err != nil {
		return err
	}
	latest := make(map[string]*ContextEditEntry)
	for _, change := range changes {
		var edit ContextEditEntry
		if json.Unmarshal(change.Raw(), &edit) != nil || edit.TargetID == "" {
			return errHistoryUnavailable
		}
		latest[edit.TargetID] = &edit
	}
	for len(refs) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		batch := refs[:min(64, len(refs))]
		refs = refs[len(batch):]
		var ids []string
		for _, ref := range batch {
			switch ref.Type {
			case "message", "bash_execution", "compaction":
				if edit := latest[ref.ID]; edit == nil || edit.Replacement != nil {
					ids = append(ids, ref.ID)
				}
			}
		}
		entries, err := s.ReadEntries(ctx, ids)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			emitHistory(s.ID(), entry, latest[entry.Base().ID], send)
		}
	}
	return ctx.Err()
}

func emitHistory(sessionID string, entry SessionEntry, edit *ContextEditEntry, send func(HistoryRecord, string)) {
	base := entry.Base()
	record := HistoryRecord{SessionID: sessionID, EntryID: base.ID, Timestamp: base.Timestamp}
	if base.Type == "compaction" {
		var c CompactionEntry
		if json.Unmarshal(entry.Raw(), &c) == nil && c.Summary != "" {
			record.Role = "compaction"
			send(record, c.Summary)
		}
		return
	}
	m, ok := asMessage(entry)
	if base.Type == "bash_execution" || ok && m.Message.Role() == agent.RoleBashExecution {
		var b BashExecutionEntry
		if edit != nil || json.Unmarshal(entry.Raw(), &b) != nil || b.ExcludeFromContext != nil && *b.ExcludeFromContext {
			return
		}
		record.Role, record.ToolName, record.ToolCallID = "toolCall", "bash", base.ID
		send(record, b.Command)
		record.Role, record.ExitCode, record.Truncated = "toolResult", b.ExitCode, b.Truncated
		record.IsError = b.Cancelled || b.ExitCode != nil && *b.ExitCode != 0
		send(record, b.Output)
		return
	}
	if !ok {
		return
	}
	msg := m.Message
	record.Role = msg.Role()
	switch record.Role {
	case agent.RoleUser, agent.RoleAssistant:
	case agent.RoleToolResult:
		result := msg.ToolResult
		if result == nil || historyTool(result.ToolName) {
			return
		}
		record.ToolName, record.ToolCallID, record.IsError = result.ToolName, result.ToolCallID, result.IsError
		if result.Details != nil {
			var d struct {
				Truncated      bool
				Truncation     *struct{ Truncated bool }
				FullOutputPath string
			}
			raw, _ := json.Marshal(result.Details)
			if json.Unmarshal(raw, &d) == nil {
				record.Truncated = d.Truncated || d.Truncation != nil && d.Truncation.Truncated || d.FullOutputPath != ""
			}
		}
	default:
		return
	}
	if edit != nil {
		// Never fall back to the original message on an invalid replacement.
		if edit.Replacement == nil {
			return
		}
		var replacement string
		if json.Unmarshal(edit.Replacement.Content, &replacement) != nil {
			var blocks []struct{ Type, Text string }
			if json.Unmarshal(edit.Replacement.Content, &blocks) != nil {
				return
			}
			for _, b := range blocks {
				if b.Type == "text" {
					replacement += b.Text
				}
			}
		}
		if replacement != "" {
			send(record, replacement)
		}
		return
	}
	var text strings.Builder
	for _, block := range msg.ContentBlocks() {
		switch b := block.(type) {
		case ai.TextContent:
			text.WriteString(b.Text)
		case ai.ToolCall:
			if historyTool(b.Name) {
				continue
			}
			call := record
			call.Role, call.ToolName, call.ToolCallID = "toolCall", b.Name, b.ID
			args, err := RedactBugReportJSON(b.Arguments)
			if err != nil {
				continue
			}
			if cmd, ok := args.(map[string]any); ok && (b.Name == "bash" || b.Name == "powershell") {
				if command, ok := cmd["command"].(string); ok {
					send(call, command)
					continue
				}
			}
			raw, err := json.Marshal(args)
			if err == nil {
				send(call, string(raw))
			}
		}
	}
	if text.Len() > 0 || msg.ToolResult != nil {
		send(record, text.String())
	}
}
