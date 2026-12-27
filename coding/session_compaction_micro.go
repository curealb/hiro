package coding

import (
	"encoding/json"
	"time"

	"github.com/Pi-in-Go/PiG/agent"
	icodingagent "github.com/Pi-in-Go/PiG/internal/codingagent"
	"github.com/Pi-in-Go/PiG/internal/codingagent/compaction"
)

// tryMicroCompaction runs zero-LLM-cost micro-compaction when the session's
// compaction strategy is "multi-tier". Cleared tool results are recorded as
// non-destructive context_edit entries on the active branch so original JSONL
// history stays intact while projected model context shrinks immediately.
func (s *Session) tryMicroCompaction(now time.Time) (compaction.MicroCompactionResult, error) {
	if !s.timeBasedMicroCompact || s.CompactionStrategy() != icodingagent.CompactionStrategyMultiTier || !s.AutoCompactionEnabled() {
		return compaction.MicroCompactionResult{}, nil
	}
	in := s.inner.Load()
	if in == nil {
		return compaction.MicroCompactionResult{}, nil
	}

	projection := in.BuildSessionProjectionView()
	cfg := compaction.DefaultMicroCompactionConfig()
	cfg.Enabled = true

	res := compaction.MicroCompactMessages(projection.Messages, now, cfg)
	if !res.Triggered || len(res.ClearedToolCallIDs) == 0 {
		return res, nil
	}

	// The view shares the message objects with its entries. Match the exact
	// replaced results, even if a provider reused a call ID in a later turn.
	clearedSet := make(map[*agent.ToolResultMessage]bool, res.ClearedCount)
	for i, msg := range projection.Messages {
		if msg.ToolResult != nil && msg.ToolResult != res.Messages[i].ToolResult {
			clearedSet[msg.ToolResult] = true
		}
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
			if clearedSet[msg.ToolResult] {
				matched = true
				break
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
		s.observeMaintenance(ContextMaintenanceEvent{
			Kind: "micro", Reason: "gap", Duration: time.Since(now),
			Cleared: applied, TokensSaved: res.TokensSaved,
		})
	}
	return res, nil
}
