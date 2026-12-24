// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/internal/codingagent"
)

// The all-entry log survives context replacement. Only it attributes cost:
// CompactionEndEvent and EntryAppendedEvent can repeat the very same usage.
type usage struct {
	Input      int     `json:"input"`
	Output     int     `json:"output"`
	CacheRead  int     `json:"cache_read"`
	CacheWrite int     `json:"cache_write"`
	Total      int     `json:"total_tokens"`
	Cost       float64 `json:"cost_usd"`
}

func (u *usage) add(v *ai.Usage) {
	if v == nil {
		return
	}
	u.Input += v.Input
	u.Output += v.Output
	u.CacheRead += v.CacheRead
	u.CacheWrite += v.CacheWrite
	u.Total += v.Input + v.Output + v.CacheRead + v.CacheWrite
	u.Cost += v.Cost.Total
}

type usageBreakdown struct {
	Total         usage `json:"total"`
	Main          usage `json:"main"`
	Summary       usage `json:"summary"`
	SessionMemory usage `json:"session_memory"`
	ProjectMemory usage `json:"project_memory"`
	Subagent      usage `json:"subagent"`
	Other         usage `json:"other"`
}

func totalUsage(total codingagent.SessionTokenStats) usage {
	return usage{
		Input: total.Input, Output: total.Output, CacheRead: total.CacheRead,
		CacheWrite: total.CacheWrite, Total: total.Total, Cost: total.Cost,
	}
}

func attributeUsage(total codingagent.SessionTokenStats, entries []coding.SessionEntry) usageBreakdown {
	b := usageBreakdown{Total: totalUsage(total)}
	for _, entry := range entries {
		switch e := entry.(type) {
		case codingagent.MessageEntry:
			if a := e.Message.Assistant; a != nil {
				b.Main.add(a.Usage)
			} else if t := e.Message.ToolResult; t != nil {
				b.Other.add(t.Usage)
			}
		case codingagent.CompactionEntry:
			b.Summary.add(e.Usage)
		case codingagent.BranchSummaryEntry:
			b.Other.add(e.Usage)
		case codingagent.UsageEntry:
			switch {
			case e.Kind == "subagent":
				b.Subagent.add(&e.Usage)
			case e.Kind == "memory" && e.Note == "session-memory":
				b.SessionMemory.add(&e.Usage)
			case e.Kind == "memory" && e.Note == "project-memory":
				b.ProjectMemory.add(&e.Usage)
			default:
				b.Other.add(&e.Usage)
			}
		}
	}
	return b
}

type taskReport struct {
	sessionInfo
	Mechanisms     *mechanismMetrics  `json:"mechanisms,omitempty"`
	Status         string             `json:"status"`
	Turns          []turnMetric       `json:"turns"`
	ToolCalls      int                `json:"tool_calls"`
	ToolResults    int                `json:"tool_results"`
	ToolErrors     int                `json:"tool_errors"`
	AutoRetries    int                `json:"auto_retries"`
	SummaryRetries int                `json:"summary_retries"`
	BreakerSkips   int                `json:"breaker_skips"`
	Compactions    []compactionMetric `json:"compactions"`
	MemoryJobs     []memoryJob        `json:"memory_jobs"`
	MemoryBusy     int                `json:"memory_busy_skips"`
	MemoryWaitMS   int64              `json:"memory_wait_ms"`
	MemoryWait     string             `json:"memory_wait_status"`
	Usage          usageBreakdown     `json:"usage"`
}

type turnMetric struct {
	Turn       int    `json:"turn"`
	Status     string `json:"status"`
	DurationMS int64  `json:"duration_ms"`
}

type memoryJob struct {
	turnMetric
	Kind         string `json:"kind"`
	Reason       string `json:"reason,omitempty"`
	BytesWritten int    `json:"bytes_written,omitempty"`
	FilesWritten int    `json:"files_written,omitempty"`
}

type memoryAge struct {
	Messages  int `json:"messages"`
	ToolCalls int `json:"tool_calls"`
}

type compactionMetric struct {
	turnMetric
	Method      string     `json:"method"`
	Reason      string     `json:"reason"`
	WillRetry   bool       `json:"will_retry,omitempty"`
	Before      int        `json:"tokens_before,omitempty"`
	After       int        `json:"estimated_tokens_after,omitempty"`
	Cleared     int        `json:"cleared_tool_results,omitempty"`
	TokensSaved int        `json:"estimated_tokens_saved,omitempty"`
	NotesAge    *memoryAge `json:"since_memory_trigger,omitempty"`
}

// Foreground compactions are serialized by Session. A background update can
// finish during another turn, so it carries its own scheduling counters.
type collector struct {
	mu           sync.Mutex
	data         taskReport
	turn         int
	start        time.Time
	pending      compactionMetric
	lastNotes    *memoryAge
	notesAtStart *memoryAge
}

func outcome(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	default:
		return "failed"
	}
}

func (m *collector) startTurn(turn int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.turn = turn
}

func (m *collector) endTurn(duration time.Duration, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data.Turns = append(m.data.Turns, turnMetric{m.turn, outcome(err), duration.Milliseconds()})
}

func (m *collector) recordWait(duration time.Duration, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data.MemoryWaitMS = duration.Milliseconds()
	m.data.MemoryWait = outcome(err)
}

func (m *collector) onEvent(event agent.AgentEvent) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch e := event.(type) {
	case agent.ToolExecutionEndEvent:
		if e.IsError {
			m.data.ToolErrors++
		}
	case agent.AutoRetryStartEvent:
		m.data.AutoRetries++
	case agent.SummarizationRetryAttemptStartEvent:
		m.data.SummaryRetries++
	case agent.CompactionStartEvent:
		m.start = time.Now()
		m.notesAtStart = m.lastNotes
		m.pending = compactionMetric{Method: "unknown"}
	case agent.CompactionEndEvent:
		// Overflow recovery can fail before a second compaction even starts.
		c := m.pending
		if m.start.IsZero() {
			c.Method = "none"
		} else {
			c.DurationMS = time.Since(m.start).Milliseconds()
		}
		c.Turn, c.Reason, c.WillRetry = m.turn, e.Reason, e.WillRetry
		c.Before, c.After = e.TokensBefore, e.EstimatedTokensAfter
		switch {
		case e.Aborted:
			c.Status = "cancelled"
		case e.HasResult:
			c.Status = "ok"
		default:
			c.Status = "failed"
		}
		m.data.Compactions = append(m.data.Compactions, c)
		m.start, m.pending = time.Time{}, compactionMetric{}
	}
}

func (m *collector) onMaintenance(e coding.ContextMaintenanceEvent) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch e.Kind {
	case "memory_busy":
		m.data.MemoryBusy++
	case "session_memory", "project_memory":
		m.data.MemoryJobs = append(m.data.MemoryJobs, memoryJob{
			turnMetric: turnMetric{e.UserMessages, e.Status, e.Duration.Milliseconds()},
			Kind:       e.Kind, Reason: e.Reason, BytesWritten: e.BytesWritten, FilesWritten: e.FilesWritten,
		})
		if e.Kind == "session_memory" && e.Status == "updated" {
			m.lastNotes = &memoryAge{e.Messages, e.ToolCalls}
		}
	case "micro":
		m.data.Compactions = append(m.data.Compactions, compactionMetric{
			turnMetric: turnMetric{m.turn, "ok", e.Duration.Milliseconds()},
			Method:     "micro", Reason: e.Reason, Cleared: e.Cleared, TokensSaved: e.TokensSaved,
		})
	case "breaker_open":
		m.data.BreakerSkips++
	case "llm_summary":
		m.pending.Method = "llm_summary"
	case "session_memory_hit":
		m.pending.Method = "session_memory"
		// If an update completed during the read, either version could
		// have been used. Omit the estimate instead of guessing.
		if last := m.lastNotes; last != nil && last == m.notesAtStart {
			m.pending.NotesAge = &memoryAge{e.Messages - last.Messages, e.ToolCalls - last.ToolCalls}
		}
	}
}

func (m *collector) report(s *trial, err error) taskReport {
	m.mu.Lock()
	r := m.data
	m.mu.Unlock()
	r.sessionInfo, r.Status = s.info(), outcome(err)
	if s.full != nil {
		r.Mechanisms = s.full.report(s)
	}
	stats := s.SessionManager().Accounting()
	r.ToolCalls, r.ToolResults = stats.ToolCalls, stats.ToolResults
	r.Usage = attributeUsage(stats.Tokens, s.Entries())
	if r.Turns == nil {
		r.Turns = []turnMetric{}
	}
	if r.MemoryJobs == nil {
		r.MemoryJobs = []memoryJob{}
	}
	if r.Compactions == nil {
		r.Compactions = []compactionMetric{}
	}
	return r
}
