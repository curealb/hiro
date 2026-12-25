package coding

import (
	"strings"
	"testing"

	icodingagent "github.com/Pi-in-Go/PiG/internal/codingagent"
	"github.com/Pi-in-Go/PiG/internal/codingagent/memory"
)

func TestSessionMemoryCompactionSkipsLLMSummaryWhenNotesExist(t *testing.T) {
	provider := &scriptedProvider{
		responses: []scriptedResponse{summaryResponse("## Goal\nshould not be called")},
	}
	model := fakeModelWithProvider(provider)
	// ContextWindow=20000 => threshold=3616; microCompact alone leaves ~4526 > 3616,
	// so Tier 2 (sessionMemoryCompact) runs and should satisfy compaction with 0 LLM calls.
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
