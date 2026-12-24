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

// Search treats the index as disposable. Discard all tentative matches on
// failure and scan the authoritative logs using a fresh collector.
func (h *HistoryService) Search(ctx context.Context, req HistorySearchRequest) (HistorySearchResult, error) {
	c, err := newHistorySearch(req)
	if err != nil {
		return HistorySearchResult{}, err
	}
	got, err := h.indexedSearch(ctx, c)
	if err == nil {
		return got, nil
	}
	if err := ctx.Err(); err != nil {
		return HistorySearchResult{}, err
	}
	if errors.Is(err, errHistoryCold) {
		h.scheduleHistory(ctx, false)
	} else if historyIndexBusy(err) {
		// An exclusive writer prevented even a checkpoint read. Queue a
		// recheck, since this call may have observed a newer branch.
		h.scheduleHistory(ctx, true)
	}
	return h.SearchJSONL(ctx, req)
}

// SearchJSONL is the read-only fallback and the baseline for comparisons.
func (h *HistoryService) SearchJSONL(ctx context.Context, req HistorySearchRequest) (HistorySearchResult, error) {
	c, err := newHistorySearch(req)
	if err != nil {
		return HistorySearchResult{}, err
	}
	sources, partial, err := h.sources(ctx)
	if err != nil {
		return HistorySearchResult{}, err
	}
	c.result.Partial = partial
	if err := h.searchHistorySources(ctx, c, sources); err != nil {
		return HistorySearchResult{}, err
	}
	return c.finish(), nil
}

func (h *HistoryService) searchHistorySources(ctx context.Context, c *historySearch, sources []historySource) error {
	for _, src := range sources {
		s, err := h.open(ctx, src)
		if err == nil {
			err = walkHistory(ctx, s, c.query, c.add)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			c.result.Partial = true
		}
	}
	return ctx.Err()
}

// historySearch applies the same literal match, ranking and response budget
// regardless of how candidate records were selected.
type historySearch struct {
	query, role string
	limit       int
	result      HistorySearchResult
}

func newHistorySearch(req HistorySearchRequest) (*historySearch, error) {
	query := strings.ToLower(strings.TrimSpace(req.Query))
	if query == "" {
		return nil, errors.New("history_search: query is required")
	}
	limit := 10
	if req.Limit != nil {
		limit = *req.Limit
	}
	if limit < 1 || limit > 30 {
		return nil, errors.New("history_search: limit must be 1..30")
	}
	switch req.Role {
	case "", "all":
		req.Role = ""
	case "user", "assistant", "toolCall", "toolResult":
	default:
		return nil, errors.New("history_search: unsupported role")
	}
	return &historySearch{
		query: query, role: req.Role, limit: limit,
		result: HistorySearchResult{Matches: make([]HistoryMatch, 0, limit+1)},
	}, nil
}

func (c *historySearch) add(r HistoryRecord) {
	if c.role != "" && r.Role != c.role {
		return
	}
	folded := strings.ToLower(r.Content)
	i := strings.Index(folded, c.query)
	if i < 0 && !strings.Contains(strings.ToLower(r.ToolName), c.query) {
		return
	}
	at, _ := time.Parse(time.RFC3339Nano, r.Timestamp)
	match := HistoryMatch{SessionID: r.SessionID, EntryID: r.EntryID, Timestamp: r.Timestamp, Role: r.Role, ToolName: r.ToolName, at: at}
	pos, _ := slices.BinarySearchFunc(c.result.Matches, match, compareHistory)
	if len(c.result.Matches) == c.limit {
		c.result.Truncated = true
	}
	if pos >= c.limit {
		return
	}
	match.Snippet = historySnippet(r.Content, utf8.RuneCountInString(folded[:max(i, 0)]), utf8.RuneCountInString(c.query))
	c.result.Matches = slices.Insert(c.result.Matches, pos, match)
	if len(c.result.Matches) > c.limit {
		c.result.Matches = c.result.Matches[:c.limit]
	}
}

func (c *historySearch) finish() HistorySearchResult {
	out := c.result
	for len(out.Matches) > 0 {
		raw, _ := json.Marshal(out)
		if len(raw) <= historyResponseLimit {
			break
		}
		out.Truncated = true
		out.Matches = out.Matches[:len(out.Matches)-1]
	}
	return out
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
