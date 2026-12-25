package coding

import (
	"testing"

	"github.com/Pi-in-Go/PiG/ai"
	icodingagent "github.com/Pi-in-Go/PiG/internal/codingagent"
)

func errorResponse(msg string) scriptedResponse {
	return func(_ []ai.Message) *ai.AssistantMessage {
		return &ai.AssistantMessage{
			StopReason:   ai.StopReasonError,
			ErrorMessage: msg,
		}
	}
}

func TestAutoCompactCircuitBreakerTripsAfterThreeFailures(t *testing.T) {
	provider := &scriptedProvider{
		responses: []scriptedResponse{errorResponse("prompt_too_long")},
		wrap:      true,
	}
	model := fakeModelWithProvider(provider)
	// ContextWindow=20000 => threshold=3616; even after microCompact (~4526 > 3616),
	// runAutoCompaction falls back to LLM summarization, which fails.
	model.Capabilities.ContextWindow = 20000
	model.Capabilities.MaxOutputTokens = 1024

	s, err := NewSession(newTestServicesSmallKeep(t), SessionOptions{Model: model, NoSession: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	s.SetCompactionStrategy(icodingagent.CompactionStrategyMultiTier)
	seedSessionWithVerboseTools(t, s, 6000)

	for attempt := 1; attempt <= 5; attempt++ {
		compacted, err := s.runAutoCompaction(t.Context(), "threshold", false)
		if err != nil {
			t.Fatalf("attempt %d returned unexpected error: %v", attempt, err)
		}
		if compacted {
			t.Fatalf("attempt %d should not succeed", attempt)
		}
	}

	if got := len(provider.requests); got != maxConsecutiveAutoCompactFailures {
		t.Fatalf("expected circuit breaker to stop after %d LLM calls, got %d", maxConsecutiveAutoCompactFailures, got)
	}
	if got := s.AutoCompactConsecutiveFailures(); got != maxConsecutiveAutoCompactFailures {
		t.Fatalf("expected AutoCompactConsecutiveFailures=%d, got %d", maxConsecutiveAutoCompactFailures, got)
	}
}

func TestAutoCompactCircuitBreakerDisabledInFullSummaryMode(t *testing.T) {
	provider := &scriptedProvider{
		responses: []scriptedResponse{errorResponse("prompt_too_long")},
		wrap:      true,
	}
	model := fakeModelWithProvider(provider)
	model.Capabilities.ContextWindow = 20000
	model.Capabilities.MaxOutputTokens = 1024

	s, err := NewSession(newTestServicesSmallKeep(t), SessionOptions{Model: model, NoSession: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	s.SetCompactionStrategy(icodingagent.CompactionStrategyFullSummary)
	seedSessionWithVerboseTools(t, s, 6000)

	for attempt := 1; attempt <= 4; attempt++ {
		if _, err := s.runAutoCompaction(t.Context(), "threshold", false); err != nil {
			t.Fatalf("attempt %d: %v", attempt, err)
		}
	}

	if got := len(provider.requests); got != 4 {
		t.Fatalf("full-summary mode should preserve original PiG behavior (no breaker), expected 4 calls, got %d", got)
	}
}

func TestAutoCompactCircuitBreakerResetsOnSuccessAndStrategySwitch(t *testing.T) {
	provider := &scriptedProvider{
		responses: []scriptedResponse{
			errorResponse("transient 1"),
			errorResponse("transient 2"),
			summaryResponse("## Goal\nrecovered"),
		},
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

	// 2 failures -> counter = 2 (not tripped yet)
	_, _ = s.runAutoCompaction(t.Context(), "threshold", false)
	_, _ = s.runAutoCompaction(t.Context(), "threshold", false)
	if got := s.AutoCompactConsecutiveFailures(); got != 2 {
		t.Fatalf("expected 2 failures, got %d", got)
	}

	// 3rd attempt succeeds -> counter resets to 0
	compacted, err := s.runAutoCompaction(t.Context(), "threshold", false)
	if err != nil || !compacted {
		t.Fatalf("expected 3rd attempt to succeed, got compacted=%v err=%v", compacted, err)
	}
	if got := s.AutoCompactConsecutiveFailures(); got != 0 {
		t.Fatalf("expected failure counter reset to 0 after success, got %d", got)
	}

	// Manually trip breaker, then switch strategy -> resets to 0
	s.autoCompactFailures.Store(maxConsecutiveAutoCompactFailures)
	if !s.autoCompactBreakerOpen() {
		t.Fatalf("expected breaker open at %d failures", maxConsecutiveAutoCompactFailures)
	}
	s.SetCompactionStrategy(icodingagent.CompactionStrategyMultiTier)
	if s.autoCompactBreakerOpen() || s.AutoCompactConsecutiveFailures() != 0 {
		t.Fatalf("expected breaker reset on strategy switch")
	}
}
