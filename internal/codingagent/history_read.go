package codingagent

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"unicode/utf8"
)

type HistoryReadRequest struct {
	SessionID string   `json:"sessionId"`
	EntryIDs  []string `json:"entryIds"`
	Before    *int     `json:"before,omitempty"`
	After     *int     `json:"after,omitempty"`
}

type HistoryReadResult struct {
	SessionID string          `json:"sessionId"`
	Entries   []HistoryRecord `json:"entries"`
	Truncated bool            `json:"truncated"`
}

// Read resolves IDs against the visible branch again, never against a path or
// a cached search hit. Windows count entries, not individual content blocks.
func (h *HistoryService) Read(ctx context.Context, req HistoryReadRequest) (HistoryReadResult, error) {
	var empty HistoryReadResult
	if req.SessionID == "" || len(req.EntryIDs) == 0 || len(req.EntryIDs) > 10 {
		return empty, errors.New("history_read: supply a sessionId and 1..10 entryIds")
	}
	before, after := 2, 2
	if req.Before != nil {
		before = *req.Before
	}
	if req.After != nil {
		after = *req.After
	}
	if before < 0 || before > 10 || after < 0 || after > 10 {
		return empty, errors.New("history_read: before and after must be 0..10")
	}
	sources, _, err := h.sources(ctx)
	if err != nil {
		return empty, err
	}
	idx := slices.IndexFunc(sources, func(src historySource) bool { return src.id == req.SessionID })
	if idx < 0 {
		return empty, errHistoryUnavailable
	}
	s, err := h.open(ctx, sources[idx])
	if err != nil {
		return empty, historyReadError(ctx)
	}
	revision := s.Revision()

	var records []HistoryRecord
	var ids []string
	positions := make(map[string]int)
	err = walkHistory(ctx, s, "", func(r HistoryRecord) {
		if _, ok := positions[r.EntryID]; !ok {
			positions[r.EntryID] = len(ids)
			ids = append(ids, r.EntryID)
		}
		if len(r.Content) > 8192 {
			r.Content = historyPrefix(r.Content, 8192)
			r.Truncated = true
		}
		records = append(records, r)
	})
	if err != nil {
		return empty, historyReadError(ctx)
	}
	wanted := make(map[string]bool)
	window := make(map[string]bool)
	for _, id := range req.EntryIDs {
		pos, ok := positions[id]
		if !ok {
			return empty, errHistoryUnavailable
		}
		wanted[id] = true
		for _, neighbor := range ids[max(0, pos-before):min(len(ids), pos+after+1)] {
			window[neighbor] = true
		}
	}
	// Pair only a result and its nearest preceding call of the same tool in
	// this branch. A provider can reuse a call ID later in a long transcript.
	type key struct{ name, id string }
	calls := make(map[key]int)
	paired := make(map[int]bool)
	for i, r := range records {
		if r.ToolCallID == "" {
			continue
		}
		k := key{r.ToolName, r.ToolCallID}
		if r.Role == "toolCall" {
			calls[k] = i
			continue
		}
		if j, ok := calls[k]; ok {
			if window[r.EntryID] || window[records[j].EntryID] {
				paired[i], paired[j] = true, true
			}
			delete(calls, k)
		}
	}
	// Spend the byte budget on the requested entries first, then their pairs,
	// then other context. Emit the selected records in original branch order.
	out := HistoryReadResult{SessionID: req.SessionID, Entries: []HistoryRecord{}}
	header, _ := json.Marshal(out)
	remaining := historyResponseLimit - len(header)
	if remaining <= 0 {
		return empty, errHistoryUnavailable
	}
	selected := make([]bool, len(records))
	for priority := 0; priority < 3; priority++ {
		for i, r := range records {
			if err := ctx.Err(); err != nil {
				return empty, err
			}
			rank := 2
			if wanted[r.EntryID] {
				rank = 0
			} else if paired[i] {
				rank = 1
			} else if !window[r.EntryID] {
				continue
			}
			if rank != priority {
				continue
			}
			encoded, _ := json.Marshal(r)
			for len(encoded)+1 > remaining && len(r.Content) > 0 && priority == 0 && remaining > 512 {
				r.Content = historyPrefix(r.Content, len(r.Content)/2)
				r.Truncated = true
				encoded, _ = json.Marshal(r)
			}
			if len(encoded)+1 > remaining {
				out.Truncated = true
				continue
			}
			remaining -= len(encoded) + 1
			records[i] = r
			selected[i] = true
			out.Truncated = out.Truncated || r.Truncated
		}
	}
	for i, ok := range selected {
		if ok {
			out.Entries = append(out.Entries, records[i])
		}
	}
	// A read may take long enough for a tree switch, context edit or log
	// replacement. Never return a window whose source has since changed.
	refreshed, _, err := h.sources(ctx)
	if err != nil {
		return empty, err
	}
	if !slices.ContainsFunc(refreshed, func(src historySource) bool {
		return sameHistorySource(sources[idx], src)
	}) || s.Revision() != revision {
		return empty, errHistoryUnavailable
	}
	return out, nil
}

func historyReadError(ctx context.Context) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return errHistoryUnavailable
}

func historyPrefix(text string, n int) string {
	for n > 0 && !utf8.RuneStart(text[n]) {
		n--
	}
	return text[:n]
}

// WalkConversation visits redacted user and assistant text from the visible
// branch of a saved conversation. It never opens a caller-supplied path.
func (h *HistoryService) WalkConversation(ctx context.Context, id string, visit func(HistoryRecord)) error {
	sources, _, err := h.sources(ctx)
	if err != nil {
		return err
	}
	for _, source := range sources {
		if source.id != id || source.id == h.current.ID() {
			continue
		}
		s, err := h.open(ctx, source)
		if err != nil {
			return historyReadError(ctx)
		}
		return walkHistory(ctx, s, "", func(r HistoryRecord) {
			if r.Role == "user" || r.Role == "assistant" {
				visit(r)
			}
		})
	}
	return errHistoryUnavailable
}
