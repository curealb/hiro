// SPDX-License-Identifier: MIT

package coding

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	icodingagent "github.com/Pi-in-Go/PiG/internal/codingagent"
	"github.com/Pi-in-Go/PiG/internal/codingagent/memory"
)

func TestContextObserverMemoryOrder(t *testing.T) {
	var events []ContextMaintenanceEvent
	s, err := NewSession(newTestServicesSmallKeep(t), SessionOptions{
		Model: fakeModelWithProvider(&scriptedProvider{}), NoSession: true,
		OnContextMaintenance: func(e ContextMaintenanceEvent) { events = append(events, e) },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	stop := seedSessionWithVerboseTools(t, s, 200)
	if s.TriggerPostTurnMemoryJobs(stop) || len(events) != 0 {
		t.Fatal("observation must leave summary hooks disabled")
	}
	s.SetCompactionStrategy(icodingagent.CompactionStrategyMultiTier)
	s.SetSessionMemoryConfig(memory.SessionMemoryConfig{InitTokens: 1})
	started, release := make(chan struct{}), make(chan struct{})
	s.SetMemoryCompleter(memory.ExtractCompleterFunc(func(ctx context.Context, system, _ string) (string, error) {
		if strings.Contains(system, "rolling session-memory") {
			close(started)
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-release:
				return "", errors.New("provider failed")
			}
		}
		return `{"skip":true}`, nil
	}))
	if !s.TriggerPostTurnMemoryJobs(stop) {
		t.Fatal("missing background job")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("session memory did not start")
	}
	if s.TriggerPostTurnMemoryJobs(stop) {
		t.Fatal("duplicate background job")
	}
	close(release)
	if err := s.WaitPostTurnMemoryJobs(ctx); err != nil {
		t.Fatal(err)
	}
	if len(events) != 3 || events[0].Kind != "memory_busy" ||
		events[1].Kind != "session_memory" || events[1].Status != "failed" ||
		events[2].Kind != "project_memory" || events[2].Status != "skipped" || events[2].Reason != "nothing_to_save" {
		t.Fatalf("memory observations = %+v", events)
	}
}

func TestContextObserverCompactionPaths(t *testing.T) {
	for _, path := range []string{"session_memory_hit", "llm_summary"} {
		t.Run(path, func(t *testing.T) {
			var events []ContextMaintenanceEvent
			model := fakeModelWithProvider(&scriptedProvider{responses: []scriptedResponse{summaryResponse("summary")}})
			model.Capabilities.ContextWindow = 20000
			model.Capabilities.MaxOutputTokens = 1024
			s, err := NewSession(newTestServicesSmallKeep(t), SessionOptions{
				Model: model, NoSession: true,
				OnContextMaintenance: func(e ContextMaintenanceEvent) { events = append(events, e) },
			})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			s.SetCompactionStrategy(icodingagent.CompactionStrategyMultiTier)
			seedSessionWithVerboseTools(t, s, 6000)
			if path == "session_memory_hit" {
				if err := s.UpdateSessionMemory("# Current State\nReady"); err != nil {
					t.Fatal(err)
				}
			}
			if ok, err := s.runAutoCompaction(t.Context(), "threshold", false); err != nil || !ok {
				t.Fatalf("compacted = %v, err = %v", ok, err)
			}
			if len(events) != 2 || events[0].Kind != "micro" || events[0].Cleared != 2 ||
				events[0].TokensSaved <= 0 || events[1].Kind != path {
				t.Fatalf("compaction observations = %+v", events)
			}
		})
	}
}
