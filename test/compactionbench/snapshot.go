// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/internal/codingagent/compaction"
)

type snapshot struct {
	sessionInfo
	Turn    int               `json:"turn"`
	Reason  string            `json:"reason"`
	Retry   bool              `json:"will_retry"`
	Notes   string            `json:"session_notes"`
	Entries []json.RawMessage `json:"entries"`
}

func capture(dir string) func(*coding.Session, string, bool) error {
	index := 0
	return func(s *coding.Session, reason string, retry bool) error {
		notes, _, err := s.ReadSessionMemory()
		if err != nil {
			return err
		}
		manager := s.SessionManager()
		data := snapshot{sessionInfo: (&trial{Session: s}).info(), Turn: manager.Accounting().UserMessages, Reason: reason, Retry: retry, Notes: notes}
		// Preserve parent IDs and context edits, including the entries that
		// precede the last compaction. Projection alone loses this information.
		for _, e := range manager.GetBranch() {
			data.Entries = append(data.Entries, e.Raw())
		}
		index++
		path := filepath.Join(dir, fmt.Sprintf("%04d.json", index))
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		return errors.Join(json.NewEncoder(f).Encode(data), f.Close())
	}
}

type replayResult struct {
	SnapshotID  string             `json:"snapshot_id"`
	Variant     string             `json:"variant"`
	Turn        int                `json:"turn"`
	Reason      string             `json:"reason"`
	Model       string             `json:"model"`
	Window      int                `json:"context_window"`
	HasNotes    bool               `json:"snapshot_has_notes"`
	Before      int                `json:"estimated_tokens_before"`
	After       int                `json:"estimated_tokens_after"`
	DurationMS  int64              `json:"duration_ms"`
	Compactions []compactionMetric `json:"compactions"`
	Usage       usage              `json:"incremental_usage"`
}

func replay(ctx context.Context, opts options, root string, out io.Writer) error {
	if opts.snapshotDir != "" || opts.metricsPath != "" || opts.cwd != "" {
		return errors.New("replay uses fresh workspaces and emits JSON lines on stdout")
	}
	raw, err := os.ReadFile(opts.replay)
	if err != nil {
		return err
	}
	var data snapshot
	if err := json.Unmarshal(raw, &data); err != nil {
		return err
	}
	if data.Model != opts.model || data.ContextWindow <= 0 || (opts.window != 0 && opts.window != data.ContextWindow) || len(data.Entries) == 0 {
		return errors.New("snapshot model/window mismatch or empty branch")
	}
	opts.window = data.ContextWindow
	enc := json.NewEncoder(out)
	for _, variant := range []string{"full-summary", "multi-tier-without-notes", "multi-tier-frozen-notes"} {
		r, err := replayOne(ctx, opts, filepath.Join(root, variant), data, variant)
		if err != nil {
			return fmt.Errorf("%s: %w", variant, err)
		}
		r.SnapshotID = fmt.Sprintf("%x", sha256.Sum256(raw))
		if err := enc.Encode(r); err != nil {
			return err
		}
	}
	return nil
}

func replayOne(ctx context.Context, opts options, root string, data snapshot, variant string) (replayResult, error) {
	r := replayResult{Turn: data.Turn, Model: data.Model, Window: data.ContextWindow, Reason: data.Reason, Variant: variant, HasNotes: data.Notes != ""}
	if err := os.Mkdir(root, 0o700); err != nil {
		return r, err
	}
	opts.strategy = "multi-tier"
	if variant == "full-summary" {
		opts.strategy = "full-summary"
	}
	opts.restore = data.Entries
	s, err := newSession(ctx, opts, root)
	if err != nil {
		return r, err
	}
	defer s.Services().Close()
	defer s.Close()
	if variant == "multi-tier-frozen-notes" && data.Notes != "" {
		if err := s.UpdateSessionMemory(data.Notes); err != nil {
			return r, err
		}
	}
	m := s.SessionManager()
	estimate := func() int {
		return compaction.EstimateProjectedContextTokens(m.BuildSessionProjection(), m.GetContextBranch()).Tokens
	}
	r.Before = estimate()
	startEntries := len(s.Entries())
	s.metrics.startTurn(data.Turn)
	ctx, cancel := context.WithTimeout(ctx, opts.timeout)
	defer cancel()
	start := time.Now()
	if err := s.ReplayAutoCompaction(ctx, data.Reason, data.Retry); err != nil {
		return r, err
	}
	r.DurationMS = time.Since(start).Milliseconds()
	r.After = estimate()
	r.Compactions = s.metrics.report(s, nil).Compactions
	r.Usage = attributeUsage(m.Accounting().Tokens, s.Entries()[startEntries:]).Summary
	for _, c := range r.Compactions {
		if c.Status != "ok" {
			return r, fmt.Errorf("%s: %s", c.Method, c.Status)
		}
	}
	return r, nil
}
