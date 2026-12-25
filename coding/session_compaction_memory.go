package coding

import (
	"context"

	"github.com/Pi-in-Go/PiG/agent"
	icodingagent "github.com/Pi-in-Go/PiG/internal/codingagent"
	"github.com/Pi-in-Go/PiG/internal/codingagent/compaction"
	"github.com/Pi-in-Go/PiG/internal/codingagent/memory"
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
	return s.SessionMemoryStore().Write(content)
}

// ReadSessionMemory loads the active session's rolling notes if present.
func (s *Session) ReadSessionMemory() (string, bool, error) {
	return s.SessionMemoryStore().Read()
}

// trySessionMemoryCompaction implements Tier-2 compaction (Claude Code's
// sessionMemoryCompact): when non-empty rolling session notes already exist,
// persist them directly as a CompactionEntry and skip the synchronous LLM
// summarization call.
func (s *Session) trySessionMemoryCompaction(
	ctx context.Context,
	prep *compaction.CompactionPreparation,
	reason string,
	willRetry bool,
) (bool, error) {
	if prep == nil || s.CompactionStrategy() != icodingagent.CompactionStrategyMultiTier {
		return false, nil
	}
	raw, ok, err := s.ReadSessionMemory()
	if err != nil || !ok || memory.IsSessionMemoryEmpty(raw) {
		return false, nil
	}

	summary := memory.TruncateSessionMemory(raw, memory.MaxSessionMemoryBytes)
	readFiles, modifiedFiles := compaction.ComputeFileLists(prep.FileOps)
	summary += compaction.FormatFileOperations(readFiles, modifiedFiles)

	in := s.inner.Load()
	details := compaction.CompactionDetails{
		ReadFiles:     readFiles,
		ModifiedFiles: modifiedFiles,
	}
	entryID, err := in.AppendCompactionEntry(icodingagent.CompactionEntry{
		Summary:          summary,
		FirstKeptEntryID: prep.FirstKeptEntryID,
		TokensBefore:     prep.TokensBefore,
		Details:          details,
	})
	if err != nil {
		return false, err
	}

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
		FirstKeptEntryID:     prep.FirstKeptEntryID,
		TokensBefore:         prep.TokensBefore,
		EstimatedTokensAfter: estimatedTokensAfter,
		Details:              details,
		WillRetry:            willRetry,
	})
	return true, nil
}
