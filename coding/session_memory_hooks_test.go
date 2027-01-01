package coding

import (
	"context"
	"os"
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

	s, err := NewSession(newTestServicesSmallKeep(t), SessionOptions{Model: model})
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

func TestPostTurnMemoryHooksSkipEphemeralSession(t *testing.T) {
	provider := &scriptedProvider{responses: []scriptedResponse{
		summaryResponse("done"),
		summaryResponse("# Session Title\nPrivate notes"),
		summaryResponse(`{"memories":[{"filename":"private.md","body":"private"}]}`),
	}}
	model := fakeModelWithProvider(provider)
	model.Capabilities.ContextWindow = 128000
	s, err := NewSession(newTestServicesSmallKeep(t), SessionOptions{Model: model, NoSession: true})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.SetCompactionStrategy(icodingagent.CompactionStrategyMultiTier)
	s.SetSessionMemoryConfig(memory.SessionMemoryConfig{InitTokens: 1})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	messages, err := s.Send(ctx, "remember this preference")
	if err != nil || len(messages) == 0 {
		t.Fatalf("send: %v, %d messages", err, len(messages))
	}
	if last := messages[len(messages)-1].Assistant; last == nil || ai.ContentText(last.Content) != "done" {
		t.Fatal("missing ordinary assistant reply")
	}
	if err := s.WaitPostTurnMemoryJobs(ctx); err != nil {
		t.Fatal(err)
	}
	if got := provider.callCount(); got != 1 {
		t.Errorf("expected only the conversation request, got %d requests", got)
	}
	for _, path := range []string{s.SessionMemoryStore().Path, s.ProjectMemoryStore().Dir} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("unexpected memory path %q, stat error %v", path, err)
		}
	}
}

func TestMemoryOwnerReplacement(t *testing.T) {
	s, err := NewSession(newTestServicesSmallKeep(t), SessionOptions{Model: fakeModel(), NoSession: true})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.SetSessionMemoryConfig(memory.SessionMemoryConfig{InitTokens: 1})
	s.SetAutoMemoryHooks(true)
	old := s.SessionMemoryStore()
	first := s.Inner()
	stop := &agent.AssistantMessage{Role: agent.RoleAssistant, StopReason: ai.StopReasonStop}
	run := func(marker string) {
		t.Helper()
		appendUser(t, s, marker)
		appendAsst(t, s, "done")
		s.SetMemoryCompleter(memory.ExtractCompleterFunc(func(_ context.Context, system, prompt string) (string, error) {
			if !strings.Contains(prompt, marker) {
				t.Errorf("missing current marker %s in %s", marker, prompt)
			}
			if strings.Contains(system, "rolling session-memory") {
				if marker == "new-session" && strings.Contains(prompt, "previous-session") {
					t.Error("old notes leaked")
				}
				return "# Session Title\n" + marker, nil
			}
			return `{"memories":[{"filename":"` + marker + `.md","body":"saved"}]}`, nil
		}))
		if !s.TriggerPostTurnMemoryJobs(stop) {
			t.Fatal("no job")
		}
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		if err := s.WaitPostTurnMemoryJobs(ctx); err != nil {
			t.Fatal(err)
		}
		if notes, ok, err := s.ReadSessionMemory(); err != nil || !ok || !strings.Contains(notes, marker) {
			t.Fatalf("notes = %q, %v", notes, err)
		}
		if ep, ok, err := s.ProjectMemoryStore().ReadEntrypoint(); err != nil || !ok || !strings.Contains(ep.Content, marker+".md") {
			t.Fatalf("project index = %v, %v", ep, err)
		}
	}
	run("previous-session")
	before, _, _ := old.Read()
	if err := s.NewSession(""); err != nil {
		t.Fatal(err)
	}
	run("new-session")
	s.ReplaceInner(first)
	if after, _, err := s.ReadSessionMemory(); err != nil || before != after {
		t.Fatalf("old notes changed: %q, %v", after, err)
	}
}

func TestMemoryReplacementDrainsCancelledPass(t *testing.T) {
	for _, block := range []string{"session", "project"} {
		t.Run(block, func(t *testing.T) {
			s, err := NewSession(newTestServicesSmallKeep(t), SessionOptions{Model: fakeModel(), NoSession: true})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			s.SetAutoMemoryHooks(true)
			s.SetSessionMemoryConfig(memory.SessionMemoryConfig{InitTokens: 1})
			appendUser(t, s, "data")
			appendAsst(t, s, "done")
			old := s.SessionMemoryStore()
			started := make(chan struct{})
			done := make(chan struct{})
			s.SetMemoryCompleter(memory.ExtractCompleterFunc(func(ctx context.Context, system, _ string) (string, error) {
				session := strings.Contains(system, "rolling session-memory")
				if session && block == "project" {
					return "", nil
				}
				close(started)
				defer close(done)
				select {
				case <-ctx.Done():
				case <-time.After(3 * time.Second):
					t.Error("old pass not cancelled")
				}
				if session {
					return "# Session Title\nlate notes", nil
				}
				return `{"memories":[{"filename":"late.md","body":"late topic"}]}`, nil
			}))
			stop := &agent.AssistantMessage{Role: agent.RoleAssistant, StopReason: ai.StopReasonStop}
			if !s.TriggerPostTurnMemoryJobs(stop) {
				t.Fatal("no job")
			}
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("job did not start")
			}
			if err := s.NewSession(""); err != nil {
				t.Fatal(err)
			}
			select {
			case <-done:
			default:
				t.Fatal("old job still running")
			}
			if _, ok, err := old.Read(); err != nil || ok {
				t.Fatalf("old notes were changed: %v", err)
			}
			if _, ok, err := s.ReadSessionMemory(); err != nil || ok {
				t.Fatalf("new notes were changed: %v", err)
			}
			if _, ok, err := s.ProjectMemoryStore().ReadEntrypoint(); err != nil || ok {
				t.Fatalf("project memory was changed: %v", err)
			}
		})
	}
}

func TestAutoMemoryHooksOverride(t *testing.T) {
	s, err := NewSession(newTestServicesSmallKeep(t), SessionOptions{Model: fakeModel()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	appendUser(t, s, "remember this")
	appendAsst(t, s, "done")
	s.SetSessionMemoryConfig(memory.SessionMemoryConfig{InitTokens: 1})
	var calls int
	s.SetMemoryCompleter(memory.ExtractCompleterFunc(func(_ context.Context, system, _ string) (string, error) {
		calls++
		if strings.Contains(system, "rolling session-memory") {
			return "# Session Title\nEnabled", nil
		}
		return `{"skip":true}`, nil
	}))
	stop := &agent.AssistantMessage{Role: agent.RoleAssistant, StopReason: ai.StopReasonStop}
	s.SetAutoMemoryHooks(false)
	s.SetCompactionStrategy(icodingagent.CompactionStrategyMultiTier)
	if s.TriggerPostTurnMemoryJobs(stop) {
		t.Fatal("multi-tier overrode explicit disable")
	}
	if _, ok, err := s.ReadSessionMemory(); ok || err != nil || calls != 0 {
		t.Fatalf("disabled hooks made %d calls, notes exist %v, err %v", calls, ok, err)
	}
	s.SetAutoMemoryHooks(true)
	s.SetCompactionStrategy(icodingagent.CompactionStrategyFullSummary)
	if !s.TriggerPostTurnMemoryJobs(stop) {
		t.Fatal("explicit enable ignored")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := s.WaitPostTurnMemoryJobs(ctx); err != nil {
		t.Fatal(err)
	}
	if notes, ok, err := s.ReadSessionMemory(); !ok || err != nil || calls != 2 || !strings.Contains(notes, "Enabled") {
		t.Fatalf("expected both hooks, got %d calls and %q, err %v", calls, notes, err)
	}
	s.SetAutoMemoryHooks(false)
	if s.TriggerPostTurnMemoryJobs(stop) {
		t.Fatal("explicit disable ignored after enabling")
	}
}
