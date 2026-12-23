package compaction

import (
	"time"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
)

// ClearedToolResultMessage replaces old tool result contents during micro-compaction.
// Mirrors Claude Code's TIME_BASED_MC_CLEARED_MESSAGE in services/compact/microCompact.ts.
const ClearedToolResultMessage = "[Old tool result content cleared]"

// compactableTools lists built-in tools whose verbose outputs are safe to clear
// once they are no longer among the most recent tool results.
var compactableTools = map[string]struct{}{
	"read":       {},
	"bash":       {},
	"powershell": {},
	"grep":       {},
	"find":       {},
	"ls":         {},
	"edit":       {},
	"write":      {},
}

// MicroCompactionConfig controls zero-LLM-cost micro-compaction of old tool results.
type MicroCompactionConfig struct {
	// Enabled toggles micro-compaction (false preserves original PiG single-tier behavior).
	Enabled bool
	// GapThreshold is the idle time since the last assistant message before
	// assuming the provider prompt cache is cold and clearing old tool results.
	GapThreshold time.Duration
	// KeepRecent is the number of most recent compactable tool results to keep intact.
	// Values < 1 are clamped to 1 so the model always keeps its latest working context.
	KeepRecent int
	// Force bypasses GapThreshold (used when context is already approaching the window limit).
	Force bool
}

// DefaultMicroCompactionConfig returns sensible defaults for micro-compaction.
func DefaultMicroCompactionConfig() MicroCompactionConfig {
	return MicroCompactionConfig{
		Enabled:      true,
		GapThreshold: 5 * time.Minute,
		KeepRecent:   3,
	}
}

// MicroCompactionResult reports the output and savings of MicroCompactMessages.
type MicroCompactionResult struct {
	Messages           []agent.AgentMessage
	Triggered          bool
	ClearedToolCallIDs []string
	ClearedCount       int
	KeptCount          int
	TokensSaved        int
}

// IsCompactableTool reports whether toolName's result can be cleared by micro-compaction.
func IsCompactableTool(toolName string) bool {
	_, ok := compactableTools[toolName]
	return ok
}

// MicroCompactMessages clears old compactable tool result contents without an LLM call.
// It is a pure function: input messages and their ToolResult pointers are never mutated.
func MicroCompactMessages(
	messages []agent.AgentMessage,
	now time.Time,
	cfg MicroCompactionConfig,
) MicroCompactionResult {
	if !cfg.Enabled || len(messages) == 0 {
		return MicroCompactionResult{Messages: messages}
	}
	if !cfg.Force && !shouldTriggerByGap(messages, now, cfg.GapThreshold) {
		return MicroCompactionResult{Messages: messages}
	}

	var compactableIndices []int
	for i, msg := range messages {
		if msg.ToolResult != nil && IsCompactableTool(msg.ToolResult.ToolName) {
			compactableIndices = append(compactableIndices, i)
		}
	}

	keepRecent := max(1, cfg.KeepRecent)
	if len(compactableIndices) <= keepRecent {
		return MicroCompactionResult{
			Messages:  messages,
			KeptCount: len(compactableIndices),
		}
	}

	clearCount := len(compactableIndices) - keepRecent
	clearIndices := make(map[int]struct{}, clearCount)
	for _, idx := range compactableIndices[:clearCount] {
		if !isAlreadyCleared(messages[idx].ToolResult) {
			clearIndices[idx] = struct{}{}
		}
	}
	if len(clearIndices) == 0 {
		return MicroCompactionResult{
			Messages:  messages,
			KeptCount: keepRecent,
		}
	}

	out := make([]agent.AgentMessage, len(messages))
	copy(out, messages)

	clearedIDs := make([]string, 0, len(clearIndices))
	tokensSaved := 0
	for _, idx := range compactableIndices[:clearCount] {
		if _, ok := clearIndices[idx]; !ok {
			continue
		}
		orig := messages[idx]
		beforeTokens := EstimateTokens(orig)

		clonedTR := *orig.ToolResult
		clonedTR.Content = []ai.ToolResultMessageContent{
			ai.TextContent{Text: ClearedToolResultMessage},
		}
		replaced := agent.AgentMessage{ToolResult: &clonedTR}
		afterTokens := EstimateTokens(replaced)

		if delta := beforeTokens - afterTokens; delta > 0 {
			tokensSaved += delta
		}
		out[idx] = replaced
		clearedIDs = append(clearedIDs, clonedTR.ToolCallID)
	}

	return MicroCompactionResult{
		Messages:           out,
		Triggered:          true,
		ClearedToolCallIDs: clearedIDs,
		ClearedCount:       len(clearedIDs),
		KeptCount:          keepRecent,
		TokensSaved:        tokensSaved,
	}
}

func shouldTriggerByGap(messages []agent.AgentMessage, now time.Time, threshold time.Duration) bool {
	if threshold <= 0 {
		return true
	}
	for i := len(messages) - 1; i >= 0; i-- {
		asst := messages[i].Assistant
		if asst == nil || asst.Timestamp <= 0 {
			continue
		}
		gap := now.Sub(time.UnixMilli(asst.Timestamp))
		return gap >= threshold
	}
	return false
}

func isAlreadyCleared(tr *agent.ToolResultMessage) bool {
	if tr == nil || len(tr.Content) != 1 {
		return false
	}
	tc, ok := tr.Content[0].(ai.TextContent)
	return ok && tc.Text == ClearedToolResultMessage
}
