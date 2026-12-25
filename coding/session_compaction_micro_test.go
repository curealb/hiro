package coding

import (
	"strings"
	"testing"
	"time"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	icodingagent "github.com/Pi-in-Go/PiG/internal/codingagent"
	"github.com/Pi-in-Go/PiG/internal/codingagent/compaction"
)

func seedSessionWithVerboseTools(t *testing.T, s *Session, payloadChars int) *agent.AssistantMessage {
	t.Helper()
	in := s.inner.Load()
	now := time.Now().UnixMilli()
	payload := strings.Repeat("x", payloadChars)

	if _, err := in.AppendMessage(agent.AgentMessage{
		User: &agent.UserMessage{Role: agent.RoleUser, Content: ai.UserText("inspect the repo"), Timestamp: now},
	}); err != nil {
		t.Fatal(err)
	}

	tools := []struct{ id, name string }{
		{"call_1", "read"},
		{"call_2", "bash"},
		{"call_3", "grep"},
		{"call_4", "read"},
		{"call_5", "edit"},
	}
	for _, tc := range tools {
		if _, err := in.AppendMessage(agent.AgentMessage{
			ToolResult: &agent.ToolResultMessage{
				Role:       agent.RoleToolResult,
				ToolCallID: tc.id,
				ToolName:   tc.name,
				Content:    []ai.ToolResultMessageContent{ai.TextContent{Text: payload}},
				Timestamp:  now,
			},
		}); err != nil {
			t.Fatal(err)
		}
	}

	asst := &agent.AssistantMessage{
		Role:       agent.RoleAssistant,
		Content:    []ai.AssistantContentBlock{ai.TextContent{Text: "done inspecting"}},
		StopReason: ai.StopReasonStop,
		Usage:      &ai.Usage{Input: 7500, Output: 100, TotalTokens: 7600},
		Timestamp:  now,
	}
	if _, err := in.AppendMessage(agent.AgentMessage{Assistant: asst}); err != nil {
		t.Fatal(err)
	}
	s.refreshContext()
	return asst
}

func summaryResponse(text string) scriptedResponse {
	return func(_ []ai.Message) *ai.AssistantMessage {
		return &ai.AssistantMessage{
			Content:    []ai.AssistantContentBlock{ai.TextContent{Text: text}},
			StopReason: ai.StopReasonStop,
			Usage:      ai.Usage{Input: 100, Output: 20, TotalTokens: 120},
		}
	}
}

func TestMultiTierCompactionABComparison(t *testing.T) {
	// Default ReserveTokens=16384; contextWindow=22500 => threshold = 6116 tokens.
	// 5 tool results * 6000 chars (~1500 tokens each) => ~7600 tokens (> 6116).
	// Inside runAutoCompaction:
	// - "full-summary" calls the LLM provider to generate a summary (llmCalls=1).
	// - "multi-tier" runs microCompact first, drops tokens to ~4526 (< 6116),
	//   and skips LLM summarization (llmCalls=0).
	runCase := func(strategy icodingagent.CompactionStrategy) (llmCalls int, projectedTokens int, clearedCount int) {
		provider := &scriptedProvider{
			responses: []scriptedResponse{summaryResponse("## Goal\nsummarized")},
		}
		model := fakeModelWithProvider(provider)
		model.Capabilities.ContextWindow = 22500
		model.Capabilities.MaxOutputTokens = 2048
		s, err := NewSession(newTestServicesSmallKeep(t), SessionOptions{Model: model, NoSession: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })

		s.SetCompactionStrategy(strategy)
		seedSessionWithVerboseTools(t, s, 6000)

		if _, err := s.runAutoCompaction(t.Context(), "threshold", false); err != nil {
			t.Fatalf("runAutoCompaction(%s): %v", strategy, err)
		}

		proj := s.inner.Load().BuildSessionProjection()
		projectedTokens = compaction.EstimateProjectedContextTokens(proj, s.currentBranch()).Tokens
		for _, m := range proj.Messages {
			if m.ToolResult != nil && len(m.ToolResult.Content) == 1 {
				if tc, ok := m.ToolResult.Content[0].(ai.TextContent); ok && tc.Text == compaction.ClearedToolResultMessage {
					clearedCount++
				}
			}
		}
		return len(provider.requests), projectedTokens, clearedCount
	}

	summaryCalls, summaryTokens, summaryCleared := runCase(icodingagent.CompactionStrategyFullSummary)
	multiTierCalls, multiTierTokens, multiTierCleared := runCase(icodingagent.CompactionStrategyMultiTier)

	t.Logf("A/B runAutoCompaction: full-summary(llmCalls=%d, tokens=%d, cleared=%d) vs multi-tier(llmCalls=%d, tokens=%d, cleared=%d)",
		summaryCalls, summaryTokens, summaryCleared, multiTierCalls, multiTierTokens, multiTierCleared)

	if summaryCalls != 1 {
		t.Fatalf("full-summary strategy should trigger 1 LLM compaction call, got %d", summaryCalls)
	}
	if multiTierCalls != 0 {
		t.Fatalf("multi-tier strategy should skip LLM compaction after microCompact, got %d calls", multiTierCalls)
	}
	if multiTierCleared != 2 {
		t.Fatalf("expected 2 oldest tool results cleared (keepRecent=3), got %d", multiTierCleared)
	}
	if multiTierTokens >= 6116 {
		t.Fatalf("expected multi-tier projected tokens (%d) < threshold (6116)", multiTierTokens)
	}
}

func TestMultiTierCompactionFallsBackToLLMSummary(t *testing.T) {
	// Default ReserveTokens=16384; contextWindow=20000 => threshold = 3616 tokens.
	// Even after clearing 2 of 5 tool results, ~4526 > 3616,
	// so runAutoCompaction must fall back to LLM summarization (llmCalls=1).
	provider := &scriptedProvider{
		responses: []scriptedResponse{summaryResponse("## Goal\nsummarized fallback")},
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

	compacted, err := s.runAutoCompaction(t.Context(), "threshold", false)
	if err != nil {
		t.Fatalf("runAutoCompaction: %v", err)
	}
	if !compacted || len(provider.requests) != 1 {
		t.Fatalf("expected fallback to LLM compaction (compacted=true, llmCalls=1), got compacted=%v llmCalls=%d",
			compacted, len(provider.requests))
	}
}
