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

// Each result has a marker beyond Pi's 2,000-character summary limit.
func seedLongReads(t *testing.T, s *Session, when time.Time) {
	t.Helper()
	appendUser(t, s, "review all six files")
	for _, id := range []string{"a", "b", "c", "d", "e", "f"} {
		appendStatsMessage(t, s, agent.AgentMessage{Assistant: &agent.AssistantMessage{
			Role: agent.RoleAssistant, Timestamp: when.UnixMilli(), StopReason: ai.StopReasonToolUse,
			Content: []ai.AssistantContentBlock{ai.ToolCall{ID: id, Name: "read", Arguments: ai.JsonObject{"path": id}}},
		}})
		appendStatsMessage(t, s, agent.AgentMessage{ToolResult: &agent.ToolResultMessage{
			Role: agent.RoleToolResult, ToolCallID: id, ToolName: "read", Timestamp: when.UnixMilli(),
			Content: []ai.ToolResultMessageContent{ai.TextContent{Text: strings.Repeat("x", 5000) + "end-of-" + id}},
		}})
	}
	appendStatsMessage(t, s, agent.AgentMessage{Assistant: &agent.AssistantMessage{
		Role: agent.RoleAssistant, Timestamp: when.UnixMilli(), StopReason: ai.StopReasonStop,
		Content: []ai.AssistantContentBlock{ai.TextContent{Text: "done"}},
	}})
	s.refreshContext()
}

func TestMultiTierCompactionABComparison(t *testing.T) {
	for _, strategy := range []icodingagent.CompactionStrategy{icodingagent.CompactionStrategyFullSummary, icodingagent.CompactionStrategyMultiTier} {
		t.Run(string(strategy), func(t *testing.T) {
			provider := &scriptedProvider{responses: []scriptedResponse{summaryResponse("summary")}}
			model := fakeModelWithProvider(provider)
			model.Capabilities.ContextWindow = 22500
			model.Capabilities.MaxOutputTokens = 2048
			s, err := NewSession(newTestServicesSmallKeep(t), SessionOptions{Model: model, NoSession: true, EnableTimeBasedMicroCompaction: true})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			s.SetCompactionStrategy(strategy)
			seedLongReads(t, s, time.Now())
			if ok, err := s.runAutoCompaction(t.Context(), "threshold", false); err != nil || !ok {
				t.Fatalf("compacted=%v err=%v", ok, err)
			}
			if len(provider.requests) != 1 {
				t.Fatalf("expected one summary, got %d", len(provider.requests))
			}
			request := provider.requests[0]
			if strings.Contains(request, compaction.ClearedToolResultMessage) || !strings.Contains(request, "[Tool result]") {
				t.Fatal("threshold compaction cleared tool results before summarization")
			}
			if got := strings.Contains(request, "end-of-a"); got != (strategy == icodingagent.CompactionStrategyMultiTier) {
				t.Fatalf("first tool result tail in summary request = %v", got)
			}
			for _, entry := range s.currentBranch() {
				if entry.Base().Type == "context_edit" {
					t.Fatal("threshold compaction wrote a context edit")
				}
			}
		})
	}
}

func TestTimeBasedMicroCompactionOnFirstRequest(t *testing.T) {
	for _, tc := range []struct {
		name    string
		enabled bool
		idle    time.Duration
		window  int
		clear   bool
	}{
		{"default", false, 2 * time.Hour, 128000, false},
		{"recent", true, 59 * time.Minute, 128000, false},
		{"expired", true, 2 * time.Hour, 128000, true},
		{"expired above threshold", true, 2 * time.Hour, 23500, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := &scriptedProvider{responses: []scriptedResponse{summaryResponse("answer")}}
			model := fakeModelWithProvider(provider)
			model.Capabilities.ContextWindow = tc.window
			var events []ContextMaintenanceEvent
			s, err := NewSession(newTestServicesSmallKeep(t), SessionOptions{
				Model: model, NoSession: true, EnableTimeBasedMicroCompaction: tc.enabled,
				OnContextMaintenance: func(e ContextMaintenanceEvent) { events = append(events, e) },
			})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			s.SetCompactionStrategy(icodingagent.CompactionStrategyMultiTier)
			s.SetAutoMemoryHooks(false)
			seedLongReads(t, s, time.Now().Add(-tc.idle))
			if tc.window == 23500 {
				if exceeds, err := s.exceedsCompactionThreshold(model, s.inner.Load().BuildSessionProjectionView()); err != nil || !exceeds {
					t.Fatalf("expected over-threshold seed, got exceeds=%v err=%v", exceeds, err)
				}
			}
			if _, err := s.Send(t.Context(), "continue"); err != nil {
				t.Fatal(err)
			}
			if len(provider.requests) != 1 {
				t.Fatalf("requests = %d", len(provider.requests))
			}
			request := provider.requests[0]
			if strings.Contains(request, "end-of-a") == tc.clear || !strings.Contains(request, "end-of-b") || strings.Contains(request, compaction.ClearedToolResultMessage) != tc.clear {
				t.Fatal("provider did not receive expected tool text after idle gap")
			}
			if tc.clear {
				if len(events) != 1 || events[0].Kind != "micro" || events[0].Reason != "gap" || events[0].Cleared != 1 || events[0].TokensSaved <= 0 {
					t.Fatalf("unexpected events: %+v", events)
				}
			} else if len(events) != 0 {
				t.Fatalf("unexpected maintenance: %+v", events)
			}
		})
	}
}

func TestMultiTierCompactionFallsBackToLLMSummary(t *testing.T) {
	// Default ReserveTokens=16384; contextWindow=20000 => threshold = 3616 tokens.
	// Without rolling notes, multi-tier must fall back to a model summary.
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
