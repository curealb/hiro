package coding

import (
	"context"
	"math"
	"slices"

	"github.com/Pi-in-Go/PiG/agent"
	icodingagent "github.com/Pi-in-Go/PiG/internal/codingagent"
	"github.com/Pi-in-Go/PiG/internal/codingagent/compaction"
	"github.com/Pi-in-Go/PiG/internal/codingagent/memory"
	"github.com/Pi-in-Go/PiG/internal/compactiontypes"
)

// SessionMemoryStore returns the per-session rolling notes store for this session.
func (s *Session) SessionMemoryStore() *memory.SessionMemoryStore {
	in := s.inner.Load()
	if in == nil || s.services == nil {
		return nil
	}
	return memory.NewSessionMemoryStore(memory.SessionMemoryPath(s.services.AgentDir(), in.ID()))
}

// UpdateSessionMemory persists rolling session notes for the active session.
func (s *Session) UpdateSessionMemory(content string) error {
	in, updater := s.ensureSessionMemoryUpdater()
	if in == nil {
		return updater.Store.Write(content)
	}
	return updater.WriteSnapshot(in.BuildSessionProjectionView(), content)
}

// ReadSessionMemory loads the active session's rolling notes if present.
func (s *Session) ReadSessionMemory() (string, bool, error) {
	return s.SessionMemoryStore().Read()
}

// memoryCut keeps the entire unsummarized tail, expanding backward to Pi's
// normal recent-history cut. The new summary replaces the old checkpoint,
// and the current system message is replayed exactly once.
func memoryCut(proj icodingagent.SessionProjection, covered int, prep *compaction.CompactionPreparation, summary string, window int) (string, int) {
	entries := proj.Entries
	normal := slices.IndexFunc(entries, func(e icodingagent.ProjectedSessionEntry) bool {
		return e.SourceEntry.Base().ID == prep.FirstKeptEntryID
	})
	if normal < 0 || covered == 0 {
		return "", 0
	}
	keep := min(covered, normal)
	base := compaction.EstimateTokens(agent.AgentMessage{Custom: map[string]any{
		"role": agent.RoleCompactionSummary, "summary": summary,
	}})
	if system := icodingagent.CurrentSystemMessageView(proj.Messages); system != nil {
		base += compaction.EstimateTokens(agent.AgentMessage{System: system})
	}
	total := base
	dropped, retained := false, false
	for i, entry := range entries {
		if entry.SourceEntry.Base().Type == "compaction" {
			continue
		}
		for _, msg := range entry.Messages {
			if msg.System != nil {
				continue
			}
			if i < keep {
				dropped = true
				continue
			}
			if !retained && msg.ToolResult != nil {
				return "", 0
			}
			retained = true
			tokens := compaction.EstimateTokens(msg)
			total += tokens
			if i < covered {
				base += tokens
			}
		}
	}
	// Use the same provider calibration as summary planning. Character counts
	// alone can put a tool-heavy tail back over budget on the very next call.
	ratio := max(1, compactiontypes.TokenRatioOf(*prep))
	if !dropped || math.Ceil(float64(total)*ratio) >= float64(window-prep.Settings.ReserveTokens) {
		return "", 0
	}
	return entries[keep].SourceEntry.Base().ID, int(math.Ceil(float64(base) * ratio))
}

// trySessionMemoryCompaction reuses only notes whose coverage is known on
// this branch. Leave prep unchanged for the regular summarizer on a miss.
func (s *Session) trySessionMemoryCompaction(
	ctx context.Context,
	prep *compaction.CompactionPreparation,
	reason string,
	willRetry bool,
) (bool, error) {
	if prep == nil || s.CompactionStrategy() != icodingagent.CompactionStrategyMultiTier {
		return false, nil
	}
	in, updater := s.ensureSessionMemoryUpdater()
	proj := in.BuildSessionProjectionView()
	raw, covered := updater.CoveredNotes(ctx, proj)
	if covered == 0 {
		return false, nil
	}

	summary := memory.TruncateSessionMemory(raw, memory.MaxSessionMemoryBytes)
	readFiles, modifiedFiles := compaction.ComputeFileLists(prep.FileOps)
	summary += compaction.FormatFileOperations(readFiles, modifiedFiles)

	firstKeptID, baseline := memoryCut(proj, covered, prep, summary, s.contextWindow())
	if firstKeptID == "" || ctx.Err() != nil {
		return false, nil
	}
	details := compaction.CompactionDetails{
		ReadFiles:     readFiles,
		ModifiedFiles: modifiedFiles,
	}
	entryID, err := in.AppendCompactionEntry(icodingagent.CompactionEntry{
		Summary:          summary,
		FirstKeptEntryID: firstKeptID,
		TokensBefore:     prep.TokensBefore,
		Details:          details,
	})
	if err != nil {
		return false, err
	}

	updater.Rebase(raw, entryID, in.BuildSessionProjectionView(), baseline)
	s.observeMaintenance(s.memoryCheckpoint("session_memory_hit"))
	s.resetAutoCompactBreaker()
	s.refreshContext()
	estimatedTokensAfter := estimateMessagesTokens(s.agent.Messages())
	if entry, haveEntry := in.GetEntry(entryID); haveEntry {
		s.emitSessionCompact(ctx, entry, false, reason, willRetry)
	}
	s.emitCompactionEvent(agent.CompactionEndEvent{
		Reason:               reason,
		HasResult:            true,
		Summary:              summary,
		FirstKeptEntryID:     firstKeptID,
		TokensBefore:         prep.TokensBefore,
		EstimatedTokensAfter: estimatedTokensAfter,
		Details:              details,
		WillRetry:            willRetry,
	})
	return true, nil
}
