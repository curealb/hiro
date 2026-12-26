package coding

import (
	"context"
	"path/filepath"

	icodingagent "github.com/Pi-in-Go/PiG/internal/codingagent"
	"github.com/Pi-in-Go/PiG/internal/codingagent/memory"
)

// ProjectMemoryStore returns the cross-session durable memory store for this
// session's project working directory (<configRoot>/projects/<slug>-<hash>/memory).
func (s *Session) ProjectMemoryStore() *memory.Store {
	if s.services == nil {
		return nil
	}
	configRoot := filepath.Dir(s.services.AgentDir())
	return memory.NewStore(memory.ProjectMemoryDir(configRoot, s.services.CWD()))
}

func (s *Session) ensureMemoryExtractor() (*icodingagent.Session, *memory.Extractor) {
	s.compactMu.Lock()
	defer s.compactMu.Unlock()
	if s.memoryExtractor == nil {
		s.memoryExtractor = memory.NewExtractor(s.ProjectMemoryStore())
	}
	return s.inner.Load(), s.memoryExtractor
}

// ExtractProjectMemories runs one incremental cross-session memory extraction
// pass over the current branch projection using completer.
func (s *Session) ExtractProjectMemories(ctx context.Context, completer memory.ExtractCompleter) (memory.ExtractResult, error) {
	in, extractor := s.ensureMemoryExtractor()
	if in == nil {
		return memory.ExtractResult{Skipped: true, SkipReason: "no_session"}, nil
	}
	proj := in.BuildSessionProjection()
	return extractor.Extract(ctx, proj.Messages, completer)
}
