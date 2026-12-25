package coding

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/coding/extension"
	icodingagent "github.com/Pi-in-Go/PiG/internal/codingagent"
	"github.com/Pi-in-Go/PiG/internal/codingagent/memory"
)

// sessionStreamCompleter adapts the Session's active model and provider streamFn
// to memory.ExtractCompleter and records background memory token usage onto the
// parent session via AppendUsage.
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
	if final.Usage.TotalTokens > 0 && c.session.inner.Load() != nil {
		_, _ = c.session.AppendUsage(extension.UsageRecord{
			Kind:     "memory",
			Provider: final.Provider,
			Model:    final.Model,
			Usage:    final.Usage,
			Note:     c.note,
		})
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
// In "multi-tier" compaction mode these hooks are enabled by default.
func (s *Session) SetAutoMemoryHooks(enabled bool) {
	s.autoMemoryHooks.Store(enabled)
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

func (s *Session) ensureSessionMemoryUpdater() *memory.SessionMemoryUpdater {
	s.compactMu.Lock()
	defer s.compactMu.Unlock()
	if s.sessionMemoryUpdater == nil {
		s.sessionMemoryUpdater = memory.NewSessionMemoryUpdater(s.SessionMemoryStore(), memory.DefaultSessionMemoryConfig())
	}
	return s.sessionMemoryUpdater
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
	in := s.inner.Load()
	if in == nil {
		return memory.SessionMemoryUpdateResult{Skipped: true, SkipReason: "no_session"}, nil
	}
	if completer == nil {
		completer = s.resolveMemoryCompleter("session-memory")
	}
	proj := in.BuildSessionProjection()
	currentTokens := estimateMessagesTokens(proj.Messages)
	return s.ensureSessionMemoryUpdater().Update(ctx, proj.Messages, currentTokens, completer)
}

// TriggerPostTurnMemoryJobs schedules non-blocking background SessionMemory
// updates and cross-session memory extraction after a natural assistant turn
// completes (StopReasonStop). Mirrors Claude Code's post-sampling / stop-hook
// background memory triggers.
func (s *Session) TriggerPostTurnMemoryJobs(message *agent.AssistantMessage) bool {
	if s == nil || message == nil || message.StopReason != ai.StopReasonStop {
		return false
	}
	if !s.autoMemoryHooks.Load() && s.CompactionStrategy() != icodingagent.CompactionStrategyMultiTier {
		return false
	}
	if s.inner.Load() == nil {
		return false
	}
	// Single-flight guard: if a previous post-turn memory pass is still running,
	// skip spawning a duplicate goroutine.
	if !s.memoryBgRunning.CompareAndSwap(false, true) {
		s.observeMaintenance(s.memoryCheckpoint("memory_busy"))
		return false
	}

	s.compactMu.Lock()
	if s.memoryBgCtx == nil {
		s.memoryBgCtx, s.memoryBgCancel = context.WithCancel(context.Background())
	}
	bgCtx := s.memoryBgCtx
	s.compactMu.Unlock()

	if bgCtx.Err() != nil {
		s.memoryBgRunning.Store(false)
		return false
	}

	checkpoint := s.memoryCheckpoint("session_memory")
	s.memoryBgWG.Add(1)
	go func() {
		defer s.memoryBgWG.Done()
		defer s.memoryBgRunning.Store(false)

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
	done := make(chan struct{})
	go func() {
		s.memoryBgWG.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Session) cancelMemoryJobs() {
	s.compactMu.Lock()
	cancel := s.memoryBgCancel
	s.compactMu.Unlock()
	if cancel != nil {
		cancel()
	}
}
