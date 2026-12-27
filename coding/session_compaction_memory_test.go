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

func TestSessionMemoryIncompleteUpdateKeepsPreviousBoundary(t *testing.T) {
	s, err := NewSession(newTestServicesSmallKeep(t), SessionOptions{Model: fakeModel(), NoSession: true})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.SetSessionMemoryConfig(memory.SessionMemoryConfig{InitTokens: 1})
	appendUser(t, s, "first request")
	appendAsst(t, s, "first reply")
	if err := s.UpdateSessionMemory("first snapshot"); err != nil {
		t.Fatal(err)
	}
	first := appendUser(t, s, "next request")
	appendAsst(t, s, "next reply")
	completer := sessionStreamCompleter{session: s, note: "session-memory",
		streamFn: func(context.Context, *ai.Model, ai.TranscriptContext, ai.StreamOptions) (*ai.AssistantMessageEventStream, error) {
			st := ai.NewAssistantMessageEventStream()
			st.End(sessionTestMessage("fake", "partial snapshot", ai.StopReasonLength, ""))
			return st, nil
		},
	}
	if _, err := s.UpdateSessionMemoryAuto(t.Context(), completer); err == nil {
		t.Fatal("truncated session memory was accepted")
	}
	in, updater := s.ensureSessionMemoryUpdater()
	p := in.BuildSessionProjectionView()
	raw, end := updater.CoveredNotes(t.Context(), p)
	if raw != "first snapshot" || end >= len(p.Entries) || p.Entries[end].SourceEntry.Base().ID != first {
		t.Fatalf("notes = %q, first uncovered index = %d", raw, end)
	}
}

func TestSessionMemoryCancelledWaitAndDelayedWrite(t *testing.T) {
	s, err := NewSession(newTestServicesSmallKeep(t), SessionOptions{Model: fakeModel(), NoSession: true})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.SetSessionMemoryConfig(memory.SessionMemoryConfig{InitTokens: 1})
	appendUser(t, s, "start")
	appendAsst(t, s, "reply")
	in, updater := s.ensureSessionMemoryUpdater()
	p := in.BuildSessionProjectionView()
	result, err := s.UpdateSessionMemoryAuto(t.Context(), memory.ExtractCompleterFunc(func(ctx context.Context, _, _ string) (string, error) {
		// Waiting for this exact extraction must respect the caller's deadline.
		wait, cancel := context.WithTimeout(ctx, time.Millisecond)
		defer cancel()
		if notes, end := updater.CoveredNotes(wait, p); notes != "" || end != 0 || wait.Err() == nil {
			t.Fatal("wait did not honor cancellation")
		}
		if err := s.SessionMemoryStore().Write("newer manual edit"); err != nil {
			return "", err
		}
		return "late model result", nil
	}))
	if err != nil || !result.Skipped || result.SkipReason != "notes_changed" {
		t.Fatalf("update = %+v, err = %v", result, err)
	}
	if notes, _, err := s.ReadSessionMemory(); err != nil || notes != "newer manual edit" {
		t.Fatalf("manual edit overwritten: %q, %v", notes, err)
	}
}

func TestSessionMemoryCompactionRetainsUncoveredTurns(t *testing.T) {
	provider := &scriptedProvider{responses: []scriptedResponse{summaryResponse("unexpected fallback")}}
	model := fakeModelWithProvider(provider)
	model.Capabilities.ContextWindow = 24000
	s, err := NewSession(newTestServicesSmallKeep(t), SessionOptions{Model: model, NoSession: true})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.SetCompactionStrategy(icodingagent.CompactionStrategyMultiTier)
	s.SetSessionMemoryConfig(memory.SessionMemoryConfig{InitTokens: 1, UpdateDeltaTokens: 20})
	for range 5 {
		appendUser(t, s, strings.Repeat("covered ", 50))
		appendAsst(t, s, "completed")
	}
	save := func(notes, want string) {
		t.Helper()
		result, err := s.UpdateSessionMemoryAuto(t.Context(), memory.ExtractCompleterFunc(func(_ context.Context, _, prompt string) (string, error) {
			if !strings.Contains(prompt, want) {
				t.Errorf("missing %q in update prompt", want)
			}
			return "# Current State\n" + notes, nil
		}))
		if err != nil || result.Skipped {
			t.Fatalf("session memory update = %+v, err = %v", result, err)
		}
	}
	save("first snapshot", "covered")
	var events []agent.CompactionEndEvent
	defer s.Subscribe(func(ev agent.AgentEvent) {
		if event, ok := ev.(agent.CompactionEndEvent); ok {
			events = append(events, event)
		}
	})()
	compact := func(wantID string) {
		t.Helper()
		if ok, err := s.runAutoCompaction(t.Context(), "threshold", false); !ok || err != nil {
			t.Fatalf("compaction = %v, %v", ok, err)
		}
		if len(provider.requests) != 0 || len(events) == 0 || events[len(events)-1].FirstKeptEntryID != wantID {
			t.Fatalf("summary calls = %d, events = %+v, want kept entry %q", len(provider.requests), events, wantID)
		}
		entries := s.Inner().BuildSessionProjection().Entries
		if len(entries) < 2 || entries[1].SourceEntry.Base().ID != wantID {
			t.Fatalf("first uncovered message %q absent from replay", wantID)
		}
	}
	// The first compaction retains the last covered assistant. The second
	// must protect both intervening turns even with a one-token recent budget.
	first := s.Inner().GetLeafID()
	compact(*first)
	gap := appendUser(t, s, "unsummarized shipping rule")
	appendAsst(t, s, "shipping reference")
	appendUser(t, s, "unsummarized tax rule")
	appendAsst(t, s, strings.Repeat("tax reference ", 16))
	compact(gap)
	// The new projection is shorter than the original cursor. Refresh from
	// the start of the uncovered tail, then allow that tail to be compacted.
	save("updated shipping and tax", "unsummarized shipping rule")
	next := appendUser(t, s, "next change")
	appendAsst(t, s, "done")
	compact(next)
}

func TestSessionMemoryCompactionRejectsUnsafeCoverage(t *testing.T) {
	for _, reason := range []string{"edited", "other branch", "over budget", "external write"} {
		t.Run(reason, func(t *testing.T) {
			provider := &scriptedProvider{wrap: true, responses: []scriptedResponse{summaryResponse("rebuilt history")}}
			model := fakeModelWithProvider(provider)
			model.Capabilities.ContextWindow = 20000
			model.Capabilities.MaxOutputTokens = 1024
			s, err := NewSession(newTestServicesSmallKeep(t), SessionOptions{Model: model, NoSession: true})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			s.SetCompactionStrategy(icodingagent.CompactionStrategyMultiTier)
			s.SetSessionMemoryConfig(memory.SessionMemoryConfig{InitTokens: 1})
			root := appendUser(t, s, "common history")
			old := appendUser(t, s, "old detail")
			appendAsst(t, s, "old answer")
			if err := s.UpdateSessionMemory("# Current State\nold snapshot"); err != nil {
				t.Fatal(err)
			}
			switch reason {
			case "edited":
				_, err = s.Inner().AppendContextEdit(old, nil)
			case "other branch":
				err = s.Inner().SetLeafID(&root)
			case "over budget":
				appendUser(t, s, strings.Repeat("payload ", 2000))
			case "external write":
				err = s.SessionMemoryStore().Write("replacement notes")
			}
			if err != nil {
				t.Fatal(err)
			}
			appendUser(t, s, "new detail")
			appendAsst(t, s, "new answer")
			if ok, err := s.runAutoCompaction(t.Context(), "threshold", false); !ok || err != nil {
				t.Fatalf("compaction = %v, %v", ok, err)
			}
			if len(provider.requests) == 0 || !strings.Contains(strings.Join(provider.requests, ""), "new detail") {
				t.Fatal("expected a fresh summary of the uncovered input")
			}
			if reason == "edited" || reason == "other branch" {
				for _, req := range provider.requests {
					if strings.Contains(req, "old detail") {
						t.Fatal("removed message reached the summarizer")
					}
				}
			}
			res, err := s.UpdateSessionMemoryAuto(t.Context(), memory.ExtractCompleterFunc(func(_ context.Context, _, prompt string) (string, error) {
				if !strings.Contains(prompt, "rebuilt history") || strings.Contains(prompt, "old snapshot") || strings.Contains(prompt, "replacement notes") {
					t.Errorf("unexpected rebuild prompt: %s", prompt)
				}
				return "current notes", nil
			}))
			if err != nil || res.Skipped {
				t.Fatalf("update = %+v, %v", res, err)
			}
		})
	}
}

func TestSessionMemoryCompactionSkipsLLMSummaryWhenNotesExist(t *testing.T) {
	provider := &scriptedProvider{
		responses: []scriptedResponse{summaryResponse("## Goal\nshould not be called")},
	}
	model := fakeModelWithProvider(provider)
	model.Capabilities.ContextWindow = 20000
	model.Capabilities.MaxOutputTokens = 1024

	s, err := NewSession(newTestServicesSmallKeep(t), SessionOptions{Model: model, NoSession: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	s.SetCompactionStrategy(icodingagent.CompactionStrategyMultiTier)
	seedSessionWithVerboseTools(t, s, 6000)

	notes := "# Session Title\nMulti-tier compaction in hiro\n\n# Current State\nImplementing Tier-2 sessionMemoryCompact.\n"
	if err := s.UpdateSessionMemory(notes); err != nil {
		t.Fatalf("UpdateSessionMemory: %v", err)
	}

	compacted, err := s.runAutoCompaction(t.Context(), "threshold", false)
	if err != nil {
		t.Fatalf("runAutoCompaction: %v", err)
	}
	if !compacted {
		t.Fatalf("expected sessionMemoryCompact to compact the session")
	}
	if len(provider.requests) != 0 {
		t.Fatalf("expected 0 LLM calls when SessionMemory is used, got %d", len(provider.requests))
	}

	proj := s.inner.Load().BuildSessionProjection()
	foundSummary := false
	for _, msg := range proj.Messages {
		if msg.Custom != nil {
			if text, _ := msg.Custom["summary"].(string); strings.Contains(text, "Implementing Tier-2 sessionMemoryCompact.") {
				foundSummary = true
				break
			}
		}
	}
	if !foundSummary {
		t.Fatalf("expected projected compaction summary to contain SessionMemory notes")
	}
}

func TestSessionMemoryCompactionFallsBackToLLMWhenTemplateOnly(t *testing.T) {
	provider := &scriptedProvider{
		responses: []scriptedResponse{summaryResponse("## Goal\nfallback LLM summary")},
	}
	model := fakeModelWithProvider(provider)
	model.Capabilities.ContextWindow = 20000
	model.Capabilities.MaxOutputTokens = 1024

	s, err := NewSession(newTestServicesSmallKeep(t), SessionOptions{Model: model, NoSession: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	s.SetCompactionStrategy(icodingagent.CompactionStrategyMultiTier)
	seedSessionWithVerboseTools(t, s, 6000)

	// Template-only notes must be treated as empty and fall back to Tier 3 LLM summary.
	if err := s.UpdateSessionMemory(memory.DefaultSessionMemoryTemplate); err != nil {
		t.Fatalf("UpdateSessionMemory: %v", err)
	}

	compacted, err := s.runAutoCompaction(t.Context(), "threshold", false)
	if err != nil || !compacted {
		t.Fatalf("expected fallback compaction to succeed, got compacted=%v err=%v", compacted, err)
	}
	if len(provider.requests) != 1 {
		t.Fatalf("expected 1 LLM call fallback when SessionMemory is template-only, got %d", len(provider.requests))
	}
}
