// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/internal/codingagent/memory"
)

func fauxOptions(t *testing.T) options {
	t.Helper()
	t.Setenv("PIG_TEST_FAUX", "1")
	t.Setenv("PIG_TEST_FAUX_SCENARIO", "parity-basic")
	return options{model: "test-faux/faux-1", strategy: "full-summary", timeout: 10 * time.Second, memoryWait: 5 * time.Second}
}

func TestMultiTurn(t *testing.T) {
	const input = `{"prompt":"Remember this exact code: letters A L P H A\ndigits 7 7 4 9"}
{"prompt":"What was the code I told you to remember?"}
`
	for _, strategy := range []string{"full-summary", "multi-tier"} {
		t.Run(strategy, func(t *testing.T) {
			opts := fauxOptions(t)
			opts.strategy = strategy
			var previous string
			for _, window := range []int{65536, ai.TestFauxContextWindow} {
				opts.window = 0
				if window != ai.TestFauxContextWindow {
					opts.window = window
				}
				var buf bytes.Buffer
				if err := run(t.Context(), opts, strings.NewReader(input), &buf); err != nil {
					t.Fatal(err)
				}
				var id string
				for i, want := range []string{"Alpha", "ALPHA-7749"} {
					var got reply
					line, err := buf.ReadBytes('\n')
					if err != nil {
						t.Fatal(err)
					}
					if err := json.Unmarshal(line, &got); err != nil {
						t.Fatal(err)
					}
					if i == 0 {
						id = got.SessionID
					}
					if id == "" || id == previous || got.SessionID != id || got.Turn != i+1 || got.Text != want ||
						got.Model != opts.model || got.ContextWindow != window || got.Strategy != strategy {
						t.Fatalf("window %d turn %d: %+v", window, i+1, got)
					}
				}
				if buf.Len() != 0 {
					t.Fatalf("extra output: %s", buf.String())
				}
				previous = id
			}
		})
	}
}

func TestCompactionUsesActiveWindowAndStrategy(t *testing.T) {
	checkCompaction(t, "full-summary", "multi-tier")
}

func TestFullCompaction(t *testing.T) {
	fullOptions(t)
	checkCompaction(t, "full")
}

func checkCompaction(t *testing.T, strategies ...string) {
	t.Helper()
	for _, tc := range []struct {
		strategy string
		window   int
		want     []string
	}{
		{"full-summary", 0, nil},
		{"multi-tier", 0, nil},
		{"full", 0, nil},
		{"full-summary", 65536, []string{"compaction"}},
		{"multi-tier", 65536, []string{"context_edit", "context_edit"}},
		{"full", 65536, []string{"context_edit", "context_edit"}},
	} {
		if !slices.Contains(strategies, tc.strategy) {
			continue
		}
		opts := fauxOptions(t)
		opts.strategy, opts.window = tc.strategy, tc.window
		opts.cwd = t.TempDir()
		opts.metricsPath = filepath.Join(t.TempDir(), "metrics.json")
		// Five tool results cross the reduced threshold of 49,152 tokens.
		// The last three alone fit, so multi-tier can skip the summary.
		payload := strings.Repeat(strings.Repeat("a", 109)+"\n", 400)
		if err := os.WriteFile(filepath.Join(opts.cwd, "parity-read-target.txt"), []byte(payload), 0o600); err != nil {
			t.Fatal(err)
		}
		s, err := newSession(t.Context(), opts, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		input := strings.Repeat("{\"prompt\":\"Run: read parity-read-target.txt\"}\n", 5)
		err = runTurns(t.Context(), s, opts.timeout, strings.NewReader(input), io.Discard)
		err = errors.Join(err, finishSession(s, opts.memoryWait))
		s.Services().Close()
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, entry := range s.Entries() {
			if kind := entry.Base().Type; kind == "compaction" || kind == "context_edit" {
				got = append(got, kind)
			}
		}
		if !slices.Equal(got, tc.want) {
			t.Fatalf("%s window %d: got %v, want %v", tc.strategy, tc.window, got, tc.want)
		}
		report := s.metrics.report(s, nil)
		if report.ToolCalls != 5 || report.ToolResults != 5 || len(report.Turns) != 5 {
			t.Fatalf("tool loop: %+v", report)
		}
		if tc.window == 0 {
			if len(report.Compactions) != 0 {
				t.Fatalf("unexpected native-window compactions: %+v", report.Compactions)
			}
			continue
		}
		if len(report.Compactions) != 1 {
			t.Fatalf("expected one batch, got %+v", report.Compactions)
		}
		c := report.Compactions[0]
		if c.Turn != 5 || c.Status != "ok" || c.Reason != "threshold" {
			t.Fatalf("threshold event: %+v", c)
		}
		if tc.strategy == "full-summary" && (c.Method != "llm_summary" || c.Before <= c.After || c.After == 0) {
			t.Fatalf("full-summary: %+v", c)
		}
		if tc.strategy != "full-summary" && (c.Method != "micro" || c.Cleared != 2 || c.TokensSaved <= 0) {
			t.Fatalf("micro: %+v", c)
		}
	}
}

func TestMemoryIsolationAndDrain(t *testing.T) {
	opts := fauxOptions(t)
	opts.metricsPath = filepath.Join(t.TempDir(), "metrics.json")
	opts.cwd = t.TempDir()
	opts.strategy = "multi-tier"
	s, err := newSession(t.Context(), opts, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Services().Close()
	// The faux provider handles the main turn. Hold the background request
	// open until the foreground has returned, then let both writes finish.
	release := make(chan struct{})
	s.SetMemoryCompleter(memory.ExtractCompleterFunc(func(ctx context.Context, system, _ string) (string, error) {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-release:
		}
		if strings.Contains(system, "rolling session-memory") {
			return "# Current State\nTask one", nil
		}
		return `{"memories":[{"filename":"fact.md","name":"Fact","type":"project","description":"Test","body":"Task one"}]}`, nil
	}))
	// Cross the real initial 10k token threshold without pre-filling notes.
	input := `{"prompt":"` + strings.Repeat("a", 42000) + ` What is 20+22?"}`
	err = runTurns(t.Context(), s, opts.timeout, strings.NewReader(input), io.Discard)
	close(release)
	if err := errors.Join(err, finishSession(s, opts.memoryWait)); err != nil {
		t.Fatal(err)
	}
	if notes, ok, err := s.ReadSessionMemory(); err != nil || !ok || !strings.Contains(notes, "Task one") {
		t.Fatalf("session memory: %q, %v", notes, err)
	}
	if index, ok, err := s.ProjectMemoryStore().ReadEntrypoint(); err != nil || !ok || !strings.Contains(index.Content, "fact.md") {
		t.Fatalf("project memory: %+v, %v", index, err)
	}
	report := s.metrics.report(s, nil)
	jobs := report.MemoryJobs
	if report.MemoryWait != "ok" || len(jobs) != 2 ||
		jobs[0].Kind != "session_memory" || jobs[0].Status != "updated" || jobs[0].BytesWritten <= 0 ||
		jobs[1].Kind != "project_memory" || jobs[1].Status != "updated" || jobs[1].FilesWritten != 1 {
		t.Fatalf("drained memory jobs: %+v", report)
	}

	// Reusing the same task path must still give the next trial a clean slate.
	opts.strategy = "full-summary"
	other, err := newSession(t.Context(), opts, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer other.Services().Close()
	defer other.Close()
	if _, ok, err := other.ReadSessionMemory(); err != nil || ok {
		t.Fatalf("unexpected session memory: present=%v, err=%v", ok, err)
	}
	if _, ok, err := other.ProjectMemoryStore().ReadEntrypoint(); err != nil || ok {
		t.Fatalf("unexpected project memory: present=%v, err=%v", ok, err)
	}
}

func TestMemoryWaitTimeout(t *testing.T) {
	opts := fauxOptions(t)
	opts.metricsPath = filepath.Join(t.TempDir(), "metrics.json")
	opts.strategy = "multi-tier"
	s, err := newSession(t.Context(), opts, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Services().Close()
	s.SetMemoryCompleter(memory.ExtractCompleterFunc(func(ctx context.Context, _, _ string) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	}))
	if _, err := send(t.Context(), s, "What is 20+22?"); err != nil {
		_ = s.Close()
		t.Fatal(err)
	}
	err = finishSession(s, 20*time.Millisecond)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected drain timeout, got %v", err)
	}
	report := s.metrics.report(s, err)
	if report.Status != "timeout" || report.MemoryWait != "timeout" || len(report.MemoryJobs) != 2 ||
		report.MemoryJobs[0].Reason != "threshold_not_met" || report.MemoryJobs[1].Status != "cancelled" {
		t.Fatalf("timeout report: %+v", report)
	}
	ctx, cancel := context.WithTimeout(t.Context(), opts.memoryWait)
	defer cancel()
	if err := s.WaitPostTurnMemoryJobs(ctx); err != nil {
		t.Fatalf("Close did not cancel memory job: %v", err)
	}
}

func TestFailures(t *testing.T) {
	const prompt = `{"prompt":"What is 20+22?"}`
	for _, tc := range []struct {
		strategy string
		window   int
		input    string
		want     string
	}{
		{"typo", 0, prompt, "unknown strategy"},
		{"summary", 0, prompt, "unknown strategy"},
		{"layered", 0, prompt, "unknown strategy"},
		{"full-summary", 100, prompt, "reserve"},
		{"full-summary", ai.TestFauxContextWindow + 1, prompt, "native window"},
		{"full-summary", 0, "", "at least one"},
		{"full-summary", 0, "{", "invalid JSON"},
		{"full-summary", 0, `{"prompt":"  "}`, "prompt is required"},
		{"full-summary", 0, `{"prompt":"What was the code I told you to remember?"}`, "missing memory context"},
	} {
		opts := fauxOptions(t)
		opts.strategy, opts.window = tc.strategy, tc.window
		var out bytes.Buffer
		err := run(t.Context(), opts, strings.NewReader(tc.input), &out)
		if err == nil || !strings.Contains(err.Error(), tc.want) || out.Len() != 0 {
			t.Fatalf("want error containing %q and no reply, got %v, %q", tc.want, err, out.String())
		}
	}
}
