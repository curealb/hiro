// SPDX-License-Identifier: MIT

package coding

import (
	"context"
	"errors"
	"time"
)

// ContextMaintenanceEvent describes work outside the ordinary agent event
// stream. It contains no conversation, tool, memory or provider error text.
type ContextMaintenanceEvent struct {
	// Kind is micro, session_memory_hit, llm_summary, breaker_open,
	// memory_busy, session_memory or project_memory.
	Kind     string
	Reason   string
	Duration time.Duration

	// Micro-compaction reports one batch of committed context edits.
	Cleared     int
	TokensSaved int

	// Background updates report updated, skipped, failed or cancelled.
	Status       string
	BytesWritten int
	FilesWritten int

	// All-entry counters at memory job scheduling or session-memory reuse.
	// Both background outcomes refer to the same scheduling point.
	UserMessages int
	Messages     int
	ToolCalls    int
}

func (s *Session) observeMaintenance(event ContextMaintenanceEvent) {
	if s.onContextMaintenance != nil {
		s.onContextMaintenance(event)
	}
}

func (s *Session) memoryCheckpoint(kind string) ContextMaintenanceEvent {
	e := ContextMaintenanceEvent{Kind: kind}
	if s.onContextMaintenance != nil {
		stats := s.inner.Load().Accounting()
		e.UserMessages, e.Messages, e.ToolCalls = stats.UserMessages, stats.TotalMessages, stats.ToolCalls
	}
	return e
}

func (s *Session) observeMemoryUpdate(e ContextMaintenanceEvent, start time.Time, skipped bool, reason string, err error) {
	if s.onContextMaintenance == nil {
		return
	}
	e.Duration = time.Since(start)
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		e.Status = "cancelled"
	case err != nil:
		e.Status = "failed"
	case skipped:
		e.Status, e.Reason = "skipped", reason
	default:
		e.Status = "updated"
	}
	s.onContextMaintenance(e)
}

// ReplayAutoCompaction evaluates a previously observed decision on an idle
// session. It runs the normal automatic path without continuing the agent.
func (s *Session) ReplayAutoCompaction(ctx context.Context, reason string, willRetry bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.IsIdle() || (reason != "threshold" && reason != "overflow") {
		return errors.New("expected an idle session and a threshold or overflow trigger")
	}
	_, err := s.runAutoCompaction(ctx, reason, willRetry)
	return err
}
