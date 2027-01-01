package coding

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	icodingagent "github.com/Pi-in-Go/PiG/internal/codingagent"
	"github.com/Pi-in-Go/PiG/internal/codingagent/compaction"
	"github.com/Pi-in-Go/PiG/internal/codingagent/memory"
)

// sessionStreamCompleter adapts the Session's active model and provider streamFn
// to memory.ExtractCompleter and records usage on the owning log.
type sessionStreamCompleter struct {
	session  *Session
	streamFn agent.StreamFn
	note     string
}

func (c sessionStreamCompleter) CompleteExtraction(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	if c.session == nil || c.session.agent == nil {
		return "", errors.New("memory: session has no active agent")
	}
	model := c.session.agent.Model()
	if model == nil {
		return "", errors.New("memory: session has no active model")
	}
	streamFn := c.streamFn
	if streamFn == nil {
		streamFn = cacheWarmingStreamFn(func() *Session { return c.session })
	}

	transcript := ai.NormalizeContext(ai.Context{
		SystemPrompt: systemPrompt,
		Messages: []ai.Message{
			ai.UserMessage{Content: ai.UserText(userPrompt)},
		},
	})
	stream, err := streamFn(ctx, model, transcript, ai.StreamOptions{
		CacheRetention: ai.CacheRetentionNone,
	})
	if err != nil {
		return "", err
	}
	final := stream.Result()
	if final == nil {
		return "", errors.New("memory: empty provider response")
	}
	if final.StopReason == ai.StopReasonError {
		return "", errors.New(strings.TrimSpace(final.ErrorMessage))
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if in := c.session.inner.Load(); final.Usage.TotalTokens > 0 && in != nil {
		// A session switch can cancel a producer waiting on a full event queue.
		if entry, err := in.AppendUsage("memory", final.Provider, final.Model, final.Usage, c.note); err == nil {
			if stored, ok := in.GetEntry(entry.ID); ok {
				c.session.enqueueEvent(&synchronousSessionEvent{AgentEvent: agent.EntryAppendedEvent{Entry: stored.Raw()}}, ctx.Done())
			}
		}
	}
	if c.note == "session-memory" && final.StopReason != ai.StopReasonStop {
		return "", errors.New("memory: incomplete session notes")
	}
	var out strings.Builder
	for _, block := range final.Content {
		if tc, ok := block.(ai.TextContent); ok {
			out.WriteString(tc.Text)
		}
	}
	return strings.TrimSpace(out.String()), nil
}

// SetAutoMemoryHooks explicitly enables or disables post-turn background memory
// jobs (rolling SessionMemory updates + incremental long-term memory extraction).
// By default only persistent multi-tier sessions run these jobs. An explicit
// choice also applies to ephemeral sessions and survives strategy changes.
func (s *Session) SetAutoMemoryHooks(enabled bool) {
	s.compactMu.Lock()
	s.autoMemoryHooks = &enabled
	s.compactMu.Unlock()
}

// SetMemoryCompleter overrides the LLM completer used by background memory jobs
// (useful in tests or to route background memory updates to a cheaper model).
func (s *Session) SetMemoryCompleter(completer memory.ExtractCompleter) {
	s.compactMu.Lock()
	s.memoryCompleter = completer
	s.compactMu.Unlock()
}

// SetSessionMemoryConfig configures trigger thresholds for rolling SessionMemory updates.
func (s *Session) SetSessionMemoryConfig(cfg memory.SessionMemoryConfig) {
	s.compactMu.Lock()
	s.sessionMemoryUpdater = memory.NewSessionMemoryUpdater(s.SessionMemoryStore(), cfg)
	s.compactMu.Unlock()
}

func (s *Session) ensureSessionMemoryUpdater() (*icodingagent.Session, *memory.SessionMemoryUpdater) {
	s.compactMu.Lock()
	defer s.compactMu.Unlock()
	if s.sessionMemoryUpdater == nil {
		s.sessionMemoryUpdater = memory.NewSessionMemoryUpdater(s.SessionMemoryStore(), memory.DefaultSessionMemoryConfig())
	}
	return s.inner.Load(), s.sessionMemoryUpdater
}

func (s *Session) resolveMemoryCompleter(note string) memory.ExtractCompleter {
	s.compactMu.Lock()
	custom := s.memoryCompleter
	s.compactMu.Unlock()
	if custom != nil {
		return custom
	}
	return sessionStreamCompleter{session: s, note: note}
}

// UpdateSessionMemoryAuto checks rolling SessionMemory thresholds on the current
// branch projection and updates <sessionID>.md when due.
func (s *Session) UpdateSessionMemoryAuto(ctx context.Context, completer memory.ExtractCompleter) (memory.SessionMemoryUpdateResult, error) {
	in, updater := s.ensureSessionMemoryUpdater()
	if in == nil {
		return memory.SessionMemoryUpdateResult{Skipped: true, SkipReason: "no_session"}, nil
	}
	if completer == nil {
		completer = s.resolveMemoryCompleter("session-memory")
	}
	branch := in.GetContextBranch()
	proj := icodingagent.ProjectSessionPath(branch)
	currentTokens := compaction.EstimateProjectedContextTokens(proj, branch).Tokens
	return updater.UpdateProjection(ctx, proj, currentTokens, completer)
}

// TriggerPostTurnMemoryJobs schedules non-blocking background SessionMemory
// updates and cross-session memory extraction after a natural assistant turn
// completes (StopReasonStop). Mirrors Claude Code's post-sampling / stop-hook
// background memory triggers.
func (s *Session) TriggerPostTurnMemoryJobs(message *agent.AssistantMessage) bool {
	if s == nil || message == nil || message.StopReason != ai.StopReasonStop {
		return false
	}
	s.compactMu.Lock()
	enabled := !s.noSession.Load() && s.compactionStrategy == icodingagent.CompactionStrategyMultiTier
	if s.autoMemoryHooks != nil {
		enabled = *s.autoMemoryHooks
	}
	if !enabled || s.memoryPauses != 0 || s.inner.Load() == nil {
		s.compactMu.Unlock()
		return false
	}
	if s.memoryBgDone != nil {
		s.compactMu.Unlock()
		s.observeMaintenance(s.memoryCheckpoint("memory_busy"))
		return false
	}
	bgCtx, cancel := context.WithCancel(context.Background())
	s.memoryBgCancel, s.memoryBgDone = cancel, make(chan struct{})
	s.compactMu.Unlock()

	checkpoint := s.memoryCheckpoint("session_memory")
	go func() {
		defer func() {
			cancel()
			s.compactMu.Lock()
			close(s.memoryBgDone)
			s.memoryBgDone, s.memoryBgCancel = nil, nil
			s.compactMu.Unlock()
		}()

		start := time.Now()
		notes, err := s.UpdateSessionMemoryAuto(bgCtx, s.resolveMemoryCompleter("session-memory"))
		session := checkpoint
		session.BytesWritten = notes.Bytes
		s.observeMemoryUpdate(session, start, notes.Skipped, notes.SkipReason, err)
		if bgCtx.Err() != nil {
			return
		}
		start = time.Now()
		project, err := s.ExtractProjectMemories(bgCtx, s.resolveMemoryCompleter("project-memory"))
		checkpoint.Kind = "project_memory"
		checkpoint.FilesWritten = len(project.WrittenFiles)
		s.observeMemoryUpdate(checkpoint, start, project.Skipped, project.SkipReason, err)
	}()
	return true
}

// WaitPostTurnMemoryJobs waits for any in-flight background memory jobs to
// finish or for ctx to be cancelled.
func (s *Session) WaitPostTurnMemoryJobs(ctx context.Context) error {
	s.compactMu.Lock()
	done := s.memoryBgDone
	s.compactMu.Unlock()
	if done == nil {
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Prevent admission before cancelling and joining the old log's work. Never
// hold the session or compaction lock while waiting for a provider.
func (s *Session) pauseMemoryJobs() {
	s.compactMu.Lock()
	s.memoryPauses++
	cancel, done := s.memoryBgCancel, s.memoryBgDone
	s.compactMu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

func (s *Session) resumeMemoryJobs() {
	s.compactMu.Lock()
	s.memoryPauses--
	s.compactMu.Unlock()
}

// Bind the log and both incremental cursors together, preserving only the
// user's thresholds. A new log can have the same ID or length as the old one.
func (s *Session) replaceMemoryOwner(in *icodingagent.Session) {
	s.compactMu.Lock()
	defer s.compactMu.Unlock()
	s.inner.Store(in)
	s.memoryExtractor = nil
	if old := s.sessionMemoryUpdater; old != nil {
		s.sessionMemoryUpdater = memory.NewSessionMemoryUpdater(s.SessionMemoryStore(), old.Config)
	}
}
