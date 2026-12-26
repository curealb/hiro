package memory

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
)

const (
	// DefaultSessionMemoryInitTokens matches Claude Code's minimum context size
	// before creating the first rolling session-memory snapshot.
	DefaultSessionMemoryInitTokens = 10_000
	// DefaultSessionMemoryUpdateDeltaTokens matches Claude Code's token growth
	// threshold between rolling session-memory updates.
	DefaultSessionMemoryUpdateDeltaTokens = 5_000
	// DefaultSessionMemoryToolCallsBetweenUpdates matches Claude Code's tool-call
	// threshold between mid-task rolling updates.
	DefaultSessionMemoryToolCallsBetweenUpdates = 3
)

// SessionMemoryConfig controls when SessionMemoryUpdater triggers an update.
// Mirrors Claude Code's SessionMemoryConfig in src/services/SessionMemory/sessionMemoryUtils.ts.
type SessionMemoryConfig struct {
	InitTokens              int
	UpdateDeltaTokens       int
	MinToolCallsBetweenRuns int
}

// DefaultSessionMemoryConfig returns Claude Code's default trigger thresholds.
func DefaultSessionMemoryConfig() SessionMemoryConfig {
	return SessionMemoryConfig{
		InitTokens:              DefaultSessionMemoryInitTokens,
		UpdateDeltaTokens:       DefaultSessionMemoryUpdateDeltaTokens,
		MinToolCallsBetweenRuns: DefaultSessionMemoryToolCallsBetweenUpdates,
	}
}

// SessionMemoryUpdateResult reports the outcome of one rolling update attempt.
type SessionMemoryUpdateResult struct {
	Skipped    bool
	SkipReason string
	Bytes      int
}

// SessionMemoryUpdater maintains a session's rolling markdown notes using
// token/tool-call thresholds, an incremental message cursor, and single-flight
// mutual exclusion.
// Mirrors Claude Code's src/services/SessionMemory/sessionMemory.ts.
type SessionMemoryUpdater struct {
	Store  *SessionMemoryStore
	Config SessionMemoryConfig

	mu             sync.Mutex
	running        bool
	initialized    bool
	lastTokenCount int
	lastProcessed  int
}

// NewSessionMemoryUpdater constructs an updater backed by store and cfg.
// Zero-valued config fields fall back to DefaultSessionMemoryConfig().
func NewSessionMemoryUpdater(store *SessionMemoryStore, cfg SessionMemoryConfig) *SessionMemoryUpdater {
	defaults := DefaultSessionMemoryConfig()
	if cfg.InitTokens <= 0 {
		cfg.InitTokens = defaults.InitTokens
	}
	if cfg.UpdateDeltaTokens <= 0 {
		cfg.UpdateDeltaTokens = defaults.UpdateDeltaTokens
	}
	if cfg.MinToolCallsBetweenRuns <= 0 {
		cfg.MinToolCallsBetweenRuns = defaults.MinToolCallsBetweenRuns
	}
	return &SessionMemoryUpdater{
		Store:  store,
		Config: cfg,
	}
}

// Reset clears the cursor and threshold state (e.g., on /new or session switch).
func (u *SessionMemoryUpdater) Reset() {
	if u == nil {
		return
	}
	u.mu.Lock()
	u.initialized = false
	u.lastTokenCount = 0
	u.lastProcessed = 0
	u.mu.Unlock()
}

// ShouldUpdate reports whether rolling session memory should be refreshed given
// the current transcript and estimated context token count.
// Mirrors Claude Code's shouldExtractMemory() in sessionMemory.ts:
//   - First run requires currentTokens >= InitTokens.
//   - Subsequent runs require token growth >= UpdateDeltaTokens AND either:
//     (a) tool calls since last update >= MinToolCallsBetweenRuns, or
//     (b) the last assistant turn has no tool calls (natural turn boundary).
func (u *SessionMemoryUpdater) ShouldUpdate(messages []agent.AgentMessage, currentTokens int) bool {
	if u == nil || u.Store == nil || len(messages) == 0 {
		return false
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.shouldUpdateLocked(messages, currentTokens)
}

func (u *SessionMemoryUpdater) shouldUpdateLocked(messages []agent.AgentMessage, currentTokens int) bool {
	cursor := u.lastProcessed
	if cursor > len(messages) {
		cursor = 0
	}
	if cursor >= len(messages) {
		return false
	}

	if !u.initialized {
		return currentTokens >= u.Config.InitTokens
	}

	// Token growth check (also allow refresh if compaction shrank the window and
	// enough new content arrived, or standard growth >= UpdateDeltaTokens).
	tokenDelta := currentTokens - u.lastTokenCount
	if tokenDelta < u.Config.UpdateDeltaTokens {
		return false
	}

	toolCalls := countToolCallsInRange(messages[cursor:])
	if toolCalls >= u.Config.MinToolCallsBetweenRuns {
		return true
	}
	return !hasToolCallsInLastAssistant(messages)
}

// Update checks trigger thresholds and, when due, calls completer to produce
// refreshed rolling markdown notes and atomically writes them to Store.
func (u *SessionMemoryUpdater) Update(
	ctx context.Context,
	messages []agent.AgentMessage,
	currentTokens int,
	completer ExtractCompleter,
) (SessionMemoryUpdateResult, error) {
	if u == nil || u.Store == nil {
		return SessionMemoryUpdateResult{Skipped: true, SkipReason: "no_store"}, nil
	}
	if completer == nil {
		return SessionMemoryUpdateResult{Skipped: true, SkipReason: "no_completer"}, nil
	}

	u.mu.Lock()
	if u.running {
		u.mu.Unlock()
		return SessionMemoryUpdateResult{Skipped: true, SkipReason: "already_running"}, nil
	}
	if !u.shouldUpdateLocked(messages, currentTokens) {
		u.mu.Unlock()
		return SessionMemoryUpdateResult{Skipped: true, SkipReason: "threshold_not_met"}, nil
	}
	start := u.lastProcessed
	if start > len(messages) {
		start = 0
	}
	end := len(messages)
	u.running = true
	u.mu.Unlock()

	defer func() {
		u.mu.Lock()
		u.running = false
		u.mu.Unlock()
	}()

	existing, ok, err := u.Store.Read()
	if err != nil {
		return SessionMemoryUpdateResult{}, err
	}
	if !ok || strings.TrimSpace(existing) == "" {
		existing = DefaultSessionMemoryTemplate
	}

	systemPrompt, userPrompt := BuildSessionMemoryUpdatePrompt(existing, messages[start:end])
	raw, err := completer.CompleteExtraction(ctx, systemPrompt, userPrompt)
	if err != nil {
		return SessionMemoryUpdateResult{}, err
	}

	updated := strings.TrimSpace(raw)
	if updated == "" || IsSessionMemoryEmpty(updated) {
		return SessionMemoryUpdateResult{Skipped: true, SkipReason: "empty_response"}, nil
	}
	updated = TruncateSessionMemory(updated, MaxSessionMemoryBytes)

	if err := ctx.Err(); err != nil {
		return SessionMemoryUpdateResult{}, err
	}
	if err := u.Store.Write(updated + "\n"); err != nil {
		return SessionMemoryUpdateResult{}, err
	}

	u.mu.Lock()
	u.initialized = true
	u.lastTokenCount = currentTokens
	u.lastProcessed = end
	u.mu.Unlock()

	return SessionMemoryUpdateResult{Bytes: len(updated)}, nil
}

// BuildSessionMemoryUpdatePrompt builds the system and user prompts for
// incrementally updating rolling session-memory notes.
func BuildSessionMemoryUpdatePrompt(existingNotes string, delta []agent.AgentMessage) (string, string) {
	systemPrompt := strings.TrimSpace(`
You maintain rolling session-memory markdown notes for an ongoing coding session.
Update the provided markdown document using the new conversation messages while preserving
its exact top-level section headings (# Session Title, # Current State, # Task specification,
# Files and Functions, # Errors & Corrections, # Key results, # Worklog).
Keep notes concise, concrete, and accurate: cite exact file paths, symbol names, errors,
and current progress. Return ONLY the updated markdown document with no surrounding code fences.
`)

	var b strings.Builder
	b.WriteString("## Current Session Memory Notes\n\n")
	b.WriteString(strings.TrimSpace(existingNotes))
	b.WriteString("\n\n## New Conversation Messages\n\n")
	for _, msg := range delta {
		switch {
		case msg.User != nil:
			if text := extractUserText(msg.User); text != "" {
				fmt.Fprintf(&b, "[User]: %s\n", text)
			}
		case msg.Assistant != nil:
			if text := extractAssistantText(msg.Assistant); text != "" {
				fmt.Fprintf(&b, "[Assistant]: %s\n", text)
			}
		}
	}
	b.WriteString("\nProduce the complete updated session memory markdown document.\n")
	return systemPrompt, b.String()
}

func countToolCallsInRange(messages []agent.AgentMessage) int {
	total := 0
	for _, msg := range messages {
		if msg.Assistant == nil {
			continue
		}
		for _, block := range msg.Assistant.Content {
			if _, ok := block.(ai.ToolCall); ok {
				total++
			}
		}
	}
	return total
}

func hasToolCallsInLastAssistant(messages []agent.AgentMessage) bool {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Assistant == nil {
			continue
		}
		for _, block := range messages[i].Assistant.Content {
			if _, ok := block.(ai.ToolCall); ok {
				return true
			}
		}
		return false
	}
	return false
}

// FormatSessionMemorySummary returns a short diagnostic string for logs/tests.
func FormatSessionMemorySummary(res SessionMemoryUpdateResult) string {
	if res.Skipped {
		return fmt.Sprintf("skipped (%s)", res.SkipReason)
	}
	return fmt.Sprintf("updated (%d bytes)", res.Bytes)
}
