package webui

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/Pi-in-Go/PiG/coding"
)

type compactionProgress struct {
	ID         string `json:"id"`
	Reason     string `json:"reason"`
	Seconds    int    `json:"seconds"`
	Tokens     int64  `json:"tokens"`
	Cancelling bool   `json:"cancelling,omitempty"`
	started    time.Time
}

func (a *app) compact(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Instructions string `json:"instructions"`
	}
	if !decode(w, r, &in) {
		return
	}
	accepted(w, a.startCompact(r, in.Instructions))
}

func (a *app) startCompact(r *http.Request, instructions string) error {
	if r.Header.Get("X-Hiro-Session") == "" {
		return errBusy
	}
	return a.startRequest(r, "compact", func(ctx context.Context, s *coding.Session) error {
		_, err := s.Compact(ctx, strings.TrimSpace(instructions))
		// The synchronous end event distinguishes cancellation (including
		// an extension veto) from a failed summary request.
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.session == s && a.compactAborted {
			return nil
		}
		return err
	})
}

func (a *app) abortCompact(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID string `json:"id"`
	}
	if !decode(w, r, &in) {
		return
	}
	a.mu.Lock()
	if a.compaction == nil || a.compaction.ID != in.ID || a.compaction.Cancelling || r.Header.Get("X-Hiro-Session") != a.SessionID {
		a.mu.Unlock()
		accepted(w, errBusy)
		return
	}
	// AbortCompaction only cancels the summary context. Keep its lookup
	// serialized with synchronous start/end events so a delayed click
	// cannot cancel the next compaction of the same session.
	a.compaction.Cancelling = true
	a.session.AbortCompaction()
	a.signal()
	a.mu.Unlock()
	accepted(w, nil)
}

// Query the all-entry totals on demand. A compaction changes the model
// context, not the amount already spent, including on other branches.
func (a *app) accounting(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	if r.Header.Get("X-Hiro-Session") != a.SessionID {
		a.mu.Unlock()
		accepted(w, errBusy)
		return
	}
	session := a.session.Inner()
	a.mu.Unlock()
	stats := session.Accounting()
	type modelUsage struct {
		Name   string  `json:"name"`
		Tokens int     `json:"tokens"`
		Cost   float64 `json:"cost"`
	}
	models := make([]modelUsage, 0, len(stats.UsageBreakdown))
	for _, m := range stats.UsageBreakdown {
		models = append(models, modelUsage{Name: m.Key, Tokens: m.Tokens, Cost: m.Cost})
	}
	t := stats.Tokens
	writeJSON(w, map[string]any{
		"input": t.Input, "output": t.Output, "cacheRead": t.CacheRead, "cacheWrite": t.CacheWrite, "total": t.Total,
		"latestCacheHitRate": stats.LatestCacheHitRate, "cost": t.Cost, "models": models,
	})
}
