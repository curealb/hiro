package coding

import (
	"encoding/json"
	"time"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	icodingagent "github.com/Pi-in-Go/PiG/internal/codingagent"
	"github.com/Pi-in-Go/PiG/internal/codingagent/compaction"
)

// tryThresholdMicroCompaction runs forced micro-compaction for a threshold
// compaction trigger and reports whether the projected context is now below
// the compaction threshold (meaning LLM summarization can be skipped).
func (s *Session) tryThresholdMicroCompaction(model *ai.Model, settings compaction.CompactionSettings) (bool, error) {
	res, err := s.tryMicroCompaction(time.Now(), true)
	if err != nil || !res.Triggered {
		return false, err
	}
	if model == nil || model.Capabilities.ContextWindow <= 0 {
		return false, nil
	}
	proj := s.inner.Load().BuildSessionProjection()
	tokens := compaction.EstimateProjectedContextTokens(proj, s.currentBranch()).Tokens
	return !compaction.ShouldCompact(tokens, model.Capabilities.ContextWindow, settings), nil
}

// tryMicroCompaction runs zero-LLM-cost micro-compaction when the session's
// compaction strategy is "multi-tier". Cleared tool results are recorded as
// non-destructive context_edit entries on the active branch so original JSONL
// history stays intact while projected model context shrinks immediately.
func (s *Session) tryMicroCompaction(now time.Time, force bool) (compaction.MicroCompactionResult, error) {
	if s.CompactionStrategy() != icodingagent.CompactionStrategyMultiTier {
		return compaction.MicroCompactionResult{}, nil
	}
	in := s.inner.Load()
	if in == nil {
		return compaction.MicroCompactionResult{}, nil
	}

	projection := in.BuildSessionProjection()
	cfg := compaction.DefaultMicroCompactionConfig()
	cfg.Force = force

	res := compaction.MicroCompactMessages(projection.Messages, now, cfg)
	if !res.Triggered || len(res.ClearedToolCallIDs) == 0 {
		return res, nil
	}

	clearedSet := make(map[string]struct{}, len(res.ClearedToolCallIDs))
	for _, id := range res.ClearedToolCallIDs {
		clearedSet[id] = struct{}{}
	}

	encodedContent, err := json.Marshal(compaction.ClearedToolResultMessage)
	if err != nil {
		return res, err
	}
	replacement := &icodingagent.ContextEditReplacement{
		Content: json.RawMessage(encodedContent),
	}
	applied := 0
	for _, entry := range projection.Entries {
		targetID := entry.SourceEntry.Base().ID
		if targetID == "" {
			continue
		}
		matched := false
		for _, msg := range entry.Messages {
			if msg.ToolResult != nil {
				if _, ok := clearedSet[msg.ToolResult.ToolCallID]; ok {
					matched = true
					break
				}
			}
		}
		if !matched {
			continue
		}
		editID, err := in.AppendContextEdit(targetID, replacement)
		if err != nil {
			return res, err
		}
		applied++
		if saved, ok := in.GetEntry(editID); ok {
			s.emitOrderedEvent(agent.EntryAppendedEvent{Entry: saved.Raw()})
		}
	}

	if applied == 0 {
		res.Triggered = false
		return res, nil
	}
	s.refreshContext()
	if s.onContextMaintenance != nil {
		reason := "gap"
		if force {
			reason = "threshold"
		}
		s.observeMaintenance(ContextMaintenanceEvent{
			Kind: "micro", Reason: reason, Duration: time.Since(now),
			Cleared: applied, TokensSaved: res.TokensSaved,
		})
	}
	return res, nil
}
