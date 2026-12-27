package compaction

import (
	"strings"
	"testing"
	"time"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
)

func makeAssistantMsg(ts time.Time) agent.AgentMessage {
	return agent.AgentMessage{
		Assistant: &agent.AssistantMessage{
			Role:      agent.RoleAssistant,
			Content:   []ai.AssistantContentBlock{ai.TextContent{Text: "checking files"}},
			Timestamp: ts.UnixMilli(),
		},
	}
}

func makeToolResultMsg(id, toolName, text string) agent.AgentMessage {
	return agent.AgentMessage{
		ToolResult: &agent.ToolResultMessage{
			Role:       agent.RoleToolResult,
			ToolCallID: id,
			ToolName:   toolName,
			Content:    []ai.ToolResultMessageContent{ai.TextContent{Text: text}},
		},
	}
}

func toolResultText(t *testing.T, msg agent.AgentMessage) string {
	t.Helper()
	if msg.ToolResult == nil || len(msg.ToolResult.Content) == 0 {
		t.Fatalf("expected non-empty tool result message")
	}
	tc, ok := msg.ToolResult.Content[0].(ai.TextContent)
	if !ok {
		t.Fatalf("expected ai.TextContent, got %T", msg.ToolResult.Content[0])
	}
	return tc.Text
}

func TestMicroCompactDisabled(t *testing.T) {
	now := time.Now()
	msgs := []agent.AgentMessage{
		makeAssistantMsg(now.Add(-time.Hour)),
		makeToolResultMsg("c1", "read", strings.Repeat("a", 4000)),
		makeToolResultMsg("c2", "bash", strings.Repeat("b", 4000)),
	}

	cfg := DefaultMicroCompactionConfig()
	if cfg.Enabled || cfg.GapThreshold != time.Hour || cfg.KeepRecent != 5 {
		t.Fatalf("unexpected time-based defaults: %+v", cfg)
	}
	cfg.KeepRecent = 1

	res := MicroCompactMessages(msgs, now, cfg)
	if res.Triggered {
		t.Fatalf("expected Triggered=false when disabled")
	}
	if res.ClearedCount != 0 || res.TokensSaved != 0 {
		t.Fatalf("expected zero changes, got cleared=%d saved=%d", res.ClearedCount, res.TokensSaved)
	}
	if toolResultText(t, res.Messages[1]) != strings.Repeat("a", 4000) {
		t.Fatalf("expected original content preserved")
	}
}

func TestMicroCompactGapNotReached(t *testing.T) {
	now := time.Now()
	msgs := []agent.AgentMessage{
		makeAssistantMsg(now.Add(-59 * time.Minute)),
		makeToolResultMsg("c1", "read", strings.Repeat("a", 4000)),
		makeToolResultMsg("c2", "read", strings.Repeat("b", 4000)),
	}

	cfg := DefaultMicroCompactionConfig()
	cfg.Enabled = true
	cfg.KeepRecent = 1

	res := MicroCompactMessages(msgs, now, cfg)
	if res.Triggered {
		t.Fatalf("expected Triggered=false when gap < threshold")
	}
	msgs[0] = makeAssistantMsg(now.Add(-2 * time.Hour))
	msgs = append(msgs, makeAssistantMsg(time.UnixMilli(0)))
	if MicroCompactMessages(msgs, now, cfg).Triggered {
		t.Fatal("an invalid last timestamp must not fall back to an older assistant")
	}
}

func TestMicroCompactClearsOldCompactableTools(t *testing.T) {
	now := time.Now()
	bigPayload := strings.Repeat("line of code\n", 400)
	msgs := []agent.AgentMessage{
		makeAssistantMsg(now.Add(-time.Hour)),
		makeToolResultMsg("c1", "read", bigPayload),
		makeToolResultMsg("c2", "custom_tool", bigPayload), // non-compactable
		makeToolResultMsg("c3", "bash", bigPayload),
		makeToolResultMsg("c4", "grep", bigPayload),
		makeToolResultMsg("c5", "edit", bigPayload),
	}

	cfg := DefaultMicroCompactionConfig()
	cfg.Enabled = true
	cfg.KeepRecent = 2

	res := MicroCompactMessages(msgs, now, cfg)
	if !res.Triggered {
		t.Fatalf("expected Triggered=true")
	}
	if res.ClearedCount != 2 || res.KeptCount != 2 {
		t.Fatalf("expected cleared=2 kept=2, got cleared=%d kept=%d", res.ClearedCount, res.KeptCount)
	}
	if len(res.ClearedToolCallIDs) != 2 || res.ClearedToolCallIDs[0] != "c1" || res.ClearedToolCallIDs[1] != "c3" {
		t.Fatalf("unexpected ClearedToolCallIDs: %v", res.ClearedToolCallIDs)
	}
	if res.TokensSaved <= 0 {
		t.Fatalf("expected positive TokensSaved, got %d", res.TokensSaved)
	}

	// Cleared: c1, c3
	if got := toolResultText(t, res.Messages[1]); got != ClearedToolResultMessage {
		t.Fatalf("expected c1 cleared, got %q", got)
	}
	if got := toolResultText(t, res.Messages[3]); got != ClearedToolResultMessage {
		t.Fatalf("expected c3 cleared, got %q", got)
	}
	// Preserved: c2 (non-compactable), c4, c5 (recent 2)
	if got := toolResultText(t, res.Messages[2]); got != bigPayload {
		t.Fatalf("expected non-compactable tool c2 preserved")
	}
	if got := toolResultText(t, res.Messages[4]); got != bigPayload {
		t.Fatalf("expected recent tool c4 preserved")
	}
	if got := toolResultText(t, res.Messages[5]); got != bigPayload {
		t.Fatalf("expected recent tool c5 preserved")
	}
	// Original slice and structs must remain untouched.
	if got := toolResultText(t, msgs[1]); got != bigPayload {
		t.Fatalf("input message was mutated")
	}
}

func TestMicroCompactIdempotent(t *testing.T) {
	now := time.Now()
	msgs := []agent.AgentMessage{
		makeAssistantMsg(now.Add(-time.Hour)),
		makeToolResultMsg("c1", "read", strings.Repeat("x", 2000)),
		makeToolResultMsg("c2", "bash", strings.Repeat("y", 2000)),
	}

	cfg := DefaultMicroCompactionConfig()
	cfg.Enabled = true
	cfg.KeepRecent = 1

	first := MicroCompactMessages(msgs, now, cfg)
	if !first.Triggered || first.ClearedCount != 1 {
		t.Fatalf("expected first pass to clear 1, got triggered=%v cleared=%d", first.Triggered, first.ClearedCount)
	}

	second := MicroCompactMessages(first.Messages, now, cfg)
	if second.Triggered || second.ClearedCount != 0 || second.TokensSaved != 0 {
		t.Fatalf("expected second pass to be no-op, got triggered=%v cleared=%d saved=%d",
			second.Triggered, second.ClearedCount, second.TokensSaved)
	}
}

func TestMicroCompactKeepRecentFloor(t *testing.T) {
	now := time.Now()
	msgs := []agent.AgentMessage{
		makeAssistantMsg(now.Add(-time.Hour)),
		makeToolResultMsg("c1", "read", strings.Repeat("x", 1000)),
	}

	cfg := DefaultMicroCompactionConfig()
	cfg.Enabled = true
	cfg.KeepRecent = 0 // must clamp to 1

	res := MicroCompactMessages(msgs, now, cfg)
	if res.Triggered || res.KeptCount != 1 {
		t.Fatalf("expected single tool result kept even when KeepRecent=0, got triggered=%v kept=%d",
			res.Triggered, res.KeptCount)
	}
}

func TestMicroCompactABComparison(t *testing.T) {
	now := time.Now()
	chunk := strings.Repeat("func example() { return 42 }\n", 300) // ~8.7 KB each
	msgs := []agent.AgentMessage{
		makeAssistantMsg(now.Add(-time.Hour)),
		makeToolResultMsg("c1", "read", chunk),
		makeToolResultMsg("c2", "bash", chunk),
		makeToolResultMsg("c3", "grep", chunk),
		makeToolResultMsg("c4", "read", chunk),
		makeToolResultMsg("c5", "edit", chunk),
	}

	baselineCfg := DefaultMicroCompactionConfig()
	baselineCfg.Enabled = false
	baseline := MicroCompactMessages(msgs, now, baselineCfg)
	baselineTokens := estimateMessagesTokens(baseline.Messages)

	microCfg := DefaultMicroCompactionConfig()
	microCfg.Enabled = true
	microCfg.KeepRecent = 2
	compacted := MicroCompactMessages(msgs, now, microCfg)
	compactedTokens := estimateMessagesTokens(compacted.Messages)

	t.Logf("A/B comparison: baseline(PiG)=%d tokens, microCompact=%d tokens, saved=%d tokens (cleared %d, kept %d)",
		baselineTokens, compactedTokens, compacted.TokensSaved, compacted.ClearedCount, compacted.KeptCount)

	if compactedTokens >= baselineTokens {
		t.Fatalf("expected microCompact tokens (%d) < baseline tokens (%d)", compactedTokens, baselineTokens)
	}
}
