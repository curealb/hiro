package coding

import (
	"context"
	"path/filepath"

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

func (s *Session) ensureMemoryExtractor() *memory.Extractor {
	s.compactMu.Lock()
	defer s.compactMu.Unlock()
	if s.memoryExtractor == nil {
		s.memoryExtractor = memory.NewExtractor(s.ProjectMemoryStore())
	}
	return s.memoryExtractor
}

// ExtractProjectMemories runs one incremental cross-session memory extraction
// pass over the current branch projection using completer.
func (s *Session) ExtractProjectMemories(ctx context.Context, completer memory.ExtractCompleter) (memory.ExtractResult, error) {
	in := s.inner.Load()
	if in == nil {
		return memory.ExtractResult{Skipped: true, SkipReason: "no_session"}, nil
	}
	proj := in.BuildSessionProjection()
	return s.ensureMemoryExtractor().Extract(ctx, proj.Messages, completer)
}
