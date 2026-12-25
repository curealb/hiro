package coding

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	icodingagent "github.com/Pi-in-Go/PiG/internal/codingagent"
	"github.com/Pi-in-Go/PiG/internal/codingagent/memory"
)

func TestPostTurnMemoryHooksUpdateSessionAndProjectMemoryInMultiTierMode(t *testing.T) {
	model := fakeModelWithProvider(&scriptedProvider{})
	model.Capabilities.ContextWindow = 20000
	model.Capabilities.MaxOutputTokens = 1024

	s, err := NewSession(newTestServicesSmallKeep(t), SessionOptions{Model: model, NoSession: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	seedSessionWithVerboseTools(t, s, 200)

	// In default "full-summary" mode, post-turn background hooks stay inactive.
	stopMsg := &agent.AssistantMessage{Role: agent.RoleAssistant, StopReason: ai.StopReasonStop}
	if s.TriggerPostTurnMemoryJobs(stopMsg) {
		t.Fatal("expected post-turn memory hooks to stay disabled in full-summary mode")
	}

	// Switch to multi-tier mode and lower init threshold so seeded transcript triggers immediately.
	s.SetCompactionStrategy(icodingagent.CompactionStrategyMultiTier)
	s.SetSessionMemoryConfig(memory.SessionMemoryConfig{
		InitTokens:              10,
		UpdateDeltaTokens:       10,
		MinToolCallsBetweenRuns: 1,
	})

	// Tool-use turn must NOT trigger post-turn memory jobs.
	toolUseMsg := &agent.AssistantMessage{Role: agent.RoleAssistant, StopReason: ai.StopReasonToolUse}
	if s.TriggerPostTurnMemoryJobs(toolUseMsg) {
		t.Fatal("expected tool_use turn not to trigger post-turn memory jobs")
	}

	s.SetMemoryCompleter(memory.ExtractCompleterFunc(func(_ context.Context, systemPrompt, _ string) (string, error) {
		if strings.Contains(systemPrompt, "rolling session-memory") {
			return "# Session Title\nMemory Hook Test\n\n# Current State\nWired post-turn memory hooks.\n", nil
		}
		return `{"memories":[{"filename":"hook_fact.md","name":"Hook Fact","type":"project","description":"Post-turn memory hooks run in multi-tier mode","body":"Verified in coding/session_memory_hooks.go."}]}`, nil
	}))

	if !s.TriggerPostTurnMemoryJobs(stopMsg) {
		t.Fatal("expected post-turn memory hooks to launch on natural StopReasonStop in multi-tier mode")
	}

	waitCtx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := s.WaitPostTurnMemoryJobs(waitCtx); err != nil {
		t.Fatalf("WaitPostTurnMemoryJobs: %v", err)
	}

	// Verify rolling SessionMemory was written.
	notes, ok, err := s.ReadSessionMemory()
	if err != nil || !ok || !strings.Contains(notes, "Wired post-turn memory hooks.") {
		t.Fatalf("expected rolling session memory written, got ok=%v err=%v notes=%q", ok, err, notes)
	}

	// Verify cross-session project memory was extracted and indexed.
	ep, ok, err := s.ProjectMemoryStore().ReadEntrypoint()
	if err != nil || !ok || !strings.Contains(ep.Content, "hook_fact.md") {
		t.Fatalf("expected project MEMORY.md updated with hook_fact.md, got ok=%v err=%v content=%q", ok, err, ep.Content)
	}
}
