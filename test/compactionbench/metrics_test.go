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
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/coding/extension"
	"github.com/Pi-in-Go/PiG/internal/codingagent/memory"
)

func TestMetricsFile(t *testing.T) {
	for _, fail := range []bool{false, true} {
		opts := fauxOptions(t)
		opts.metricsPath = filepath.Join(t.TempDir(), "metrics.json")
		input := `{"prompt":"Remember this exact code: letters A L P H A digits 7 7 4 9"}` + "\n"
		want := "ok"
		if fail {
			input += "{"
			want = "failed"
		}
		var out bytes.Buffer
		if err := run(t.Context(), opts, strings.NewReader(input), &out); (err != nil) != fail {
			t.Fatalf("fail=%v, err=%v", fail, err)
		}
		var response reply
		if err := json.Unmarshal(out.Bytes(), &response); err != nil || response.Text != "Alpha" {
			t.Fatalf("stdout = %s, err = %v", out.String(), err)
		}
		raw, err := os.ReadFile(opts.metricsPath)
		if err != nil {
			t.Fatal(err)
		}
		var r taskReport
		if err := json.Unmarshal(raw, &r); err != nil {
			t.Fatal(err)
		}
		if r.sessionInfo != response.sessionInfo || r.Status != want || len(r.Turns) != 1 ||
			r.Turns[0].Status != "ok" || r.MemoryWait != "ok" || len(r.MemoryJobs) != 0 {
			t.Fatalf("report = %s", raw)
		}
		if bytes.Contains(raw, []byte("Remember")) || bytes.Contains(raw, []byte("Alpha")) {
			t.Fatalf("transcript leaked: %s", raw)
		}
		out.Reset()
		if err := run(t.Context(), opts, strings.NewReader(input), &out); !errors.Is(err, os.ErrExist) || out.Len() != 0 {
			t.Fatalf("expected existing metrics to fail before first turn, got %v", err)
		}
	}
}

func TestReplyUsageIsOptInAndCumulative(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		opts := fauxOptions(t)
		opts.reportUsage = enabled
		input := "{\"prompt\":\"Trigger: over-window response\"}\n{\"prompt\":\"What is 20+22?\"}\n"
		var out bytes.Buffer
		if err := run(t.Context(), opts, strings.NewReader(input), &out); err != nil {
			t.Fatal(err)
		}
		decoder := json.NewDecoder(&out)
		for range 2 {
			var r reply
			if err := decoder.Decode(&r); err != nil {
				t.Fatal(err)
			}
			if enabled != (r.Usage != nil) || (enabled && r.Usage.Total < 131000) {
				t.Fatalf("enabled=%v, usage=%+v", enabled, r.Usage)
			}
		}
	}
}

func TestUsageAttribution(t *testing.T) {
	opts := fauxOptions(t)
	opts.metricsPath = filepath.Join(t.TempDir(), "metrics.json")
	s, err := newSession(t.Context(), opts, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Services().Close()
	defer s.Close()
	log := s.SessionManager()
	main := &ai.Usage{Input: 2, Output: 3, CacheRead: 4, CacheWrite: 5, Cost: ai.UsageCost{Total: .5}}
	message, err := log.AppendMessage(agent.AgentMessage{Assistant: &agent.AssistantMessage{
		Role: agent.RoleAssistant, Usage: main, Provider: "provider", ModelID: "model",
	}})
	if err != nil {
		t.Fatal(err)
	}
	summary := &ai.Usage{Input: 3, Output: 4, Cost: ai.UsageCost{Total: .25}}
	if _, err := log.AppendCompaction("private", message, 10, nil, false, summary); err != nil {
		t.Fatal(err)
	}
	s.metrics.onEvent(agent.CompactionStartEvent{Reason: "threshold"})
	s.metrics.onMaintenance(coding.ContextMaintenanceEvent{Kind: "llm_summary"})
	s.metrics.onEvent(agent.CompactionEndEvent{Reason: "threshold", HasResult: true, Usage: summary})
	for i, note := range []string{"session-memory", "project-memory", "other"} {
		v := ai.Usage{Input: i + 1, Output: 1, TotalTokens: i + 2, Cost: ai.UsageCost{Total: float64(i+1) / 8}}
		if _, err := s.AppendUsage(extension.UsageRecord{Kind: "memory", Note: note, Usage: v}); err != nil {
			t.Fatal(err)
		}
	}
	got := s.metrics.report(s, nil).Usage
	if got.Total != (usage{Input: 11, Output: 10, CacheRead: 4, CacheWrite: 5, Total: 30, Cost: 1.5}) ||
		got.Main.Total != 14 || got.Main.Cost != .5 || got.Summary.Total != 7 || got.Summary.Cost != .25 ||
		got.SessionMemory.Total != 2 || got.SessionMemory.Cost != .125 ||
		got.ProjectMemory.Total != 3 || got.ProjectMemory.Cost != .25 || got.Other.Total != 4 || got.Other.Cost != .375 {
		t.Fatalf("usage = %+v", got)
	}
}

func TestMemoryChargedWithoutWriteAcrossTurns(t *testing.T) {
	opts := fauxOptions(t)
	opts.strategy = "multi-tier"
	opts.metricsPath = filepath.Join(t.TempDir(), "metrics.json")
	s, err := newSession(t.Context(), opts, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Services().Close()
	defer s.Close()
	release := make(chan struct{})
	s.SetMemoryCompleter(memory.ExtractCompleterFunc(func(ctx context.Context, _, _ string) (string, error) {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-release:
		}
		_, err := s.AppendUsage(extension.UsageRecord{Kind: "memory", Note: "project-memory",
			Usage: ai.Usage{Input: 10, Output: 2, TotalTokens: 12, Cost: ai.UsageCost{Total: .25}}})
		return `{"skip":true}`, err
	}))
	input := strings.Repeat("{\"prompt\":\"What is 20+22?\"}\n", 2)
	err = runTurns(t.Context(), s, opts.timeout, strings.NewReader(input), io.Discard)
	close(release)
	if err := errors.Join(err, finishSession(s, opts.memoryWait)); err != nil {
		t.Fatal(err)
	}
	r := s.metrics.report(s, nil)
	if r.MemoryBusy != 1 || len(r.MemoryJobs) != 2 || r.MemoryJobs[1].Turn != 1 ||
		r.MemoryJobs[1].Status != "skipped" || r.MemoryJobs[1].Reason != "nothing_to_save" ||
		r.Usage.ProjectMemory.Total != 12 || r.Usage.ProjectMemory.Cost != .25 {
		t.Fatalf("overlapping turns: %+v", r)
	}
}

func TestMemoryAgeAndRecoveryEvents(t *testing.T) {
	var m collector
	m.startTurn(3)
	m.onMaintenance(coding.ContextMaintenanceEvent{Kind: "session_memory", Status: "updated", Messages: 7, ToolCalls: 1})
	m.onMaintenance(coding.ContextMaintenanceEvent{Kind: "session_memory", Status: "failed", Messages: 8})
	m.onEvent(agent.CompactionStartEvent{Reason: "overflow"})
	m.onMaintenance(coding.ContextMaintenanceEvent{Kind: "session_memory_hit", Messages: 12, ToolCalls: 3})
	m.onEvent(agent.CompactionEndEvent{Reason: "overflow", HasResult: true, WillRetry: true})
	m.onEvent(agent.CompactionEndEvent{Reason: "overflow", ErrorMessage: "private"})
	m.onEvent(agent.CompactionStartEvent{Reason: "threshold"})
	m.onMaintenance(coding.ContextMaintenanceEvent{Kind: "session_memory", Status: "updated", Messages: 13, ToolCalls: 4})
	m.onMaintenance(coding.ContextMaintenanceEvent{Kind: "session_memory_hit", Messages: 14, ToolCalls: 4})
	m.onEvent(agent.CompactionEndEvent{Reason: "threshold", HasResult: true})
	m.onMaintenance(coding.ContextMaintenanceEvent{Kind: "breaker_open"})
	m.onEvent(agent.AutoRetryStartEvent{})
	m.onEvent(agent.SummarizationRetryAttemptStartEvent{Source: "compaction"})
	c := m.data.Compactions
	if len(c) != 3 || !c[0].WillRetry || c[0].Method != "session_memory" ||
		c[0].NotesAge == nil || *c[0].NotesAge != (memoryAge{5, 2}) ||
		c[1].Method != "none" || c[1].Status != "failed" || c[1].NotesAge != nil ||
		c[2].Method != "session_memory" || c[2].NotesAge != nil ||
		m.data.BreakerSkips != 1 || m.data.AutoRetries != 1 || m.data.SummaryRetries != 1 {
		t.Fatalf("recovery metrics: %+v", m.data)
	}
}
