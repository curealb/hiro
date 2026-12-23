package memory

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const (
	// MaxSessionMemoryBytes caps session memory size when injected as a compaction
	// summary (~12,000 tokens, matching Claude Code's MAX_TOTAL_SESSION_MEMORY_TOKENS).
	MaxSessionMemoryBytes = 48_000
)

// DefaultSessionMemoryTemplate is the structured markdown skeleton for per-session notes.
// Mirrors Claude Code's DEFAULT_SESSION_MEMORY_TEMPLATE in src/services/SessionMemory/prompts.ts.
const DefaultSessionMemoryTemplate = `# Session Title
_A short 5-10 word descriptive title for the session._

# Current State
_What is actively being worked on right now? Pending tasks and immediate next steps._

# Task specification
_What did the user ask to build? Key design decisions and constraints._

# Files and Functions
_Important files, what they contain, and why they matter._

# Errors & Corrections
_Errors encountered, how they were fixed, and approaches to avoid._

# Key results
_Exact answers, tables, or outputs requested by the user._

# Worklog
_Terse step-by-step log of what was attempted and done._
`

// SessionMemoryPath returns the markdown file path for a session's rolling notes:
// <agentDir>/session-memory/<sessionID>.md.
func SessionMemoryPath(agentDir, sessionID string) string {
	safeID := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			return r
		default:
			return '_'
		}
	}, strings.TrimSpace(sessionID))
	if safeID == "" {
		safeID = "default"
	}
	return filepath.Join(agentDir, "session-memory", safeID+".md")
}

// IsSessionMemoryEmpty reports whether content has no meaningful user/session notes
// (empty string, or only markdown headings `# ...` and italic template prompts `_..._`).
// Mirrors Claude Code's isSessionMemoryEmpty in src/services/SessionMemory/prompts.ts.
func IsSessionMemoryEmpty(content string) bool {
	for _, rawLine := range strings.Split(content, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#") {
			continue
		}
		if len(line) >= 2 && strings.HasPrefix(line, "_") && strings.HasSuffix(line, "_") {
			continue
		}
		return false
	}
	return true
}

// TruncateSessionMemory caps session memory to maxBytes on a clean newline boundary.
func TruncateSessionMemory(content string, maxBytes int) string {
	trimmed := strings.TrimSpace(content)
	if maxBytes <= 0 || len(trimmed) <= maxBytes {
		return trimmed
	}
	cutAt := strings.LastIndexByte(trimmed[:maxBytes], '\n')
	if cutAt > 0 {
		trimmed = trimmed[:cutAt]
	} else {
		trimmed = trimmed[:maxBytes]
	}
	return trimmed + "\n\n[Session memory truncated for compaction budget]"
}

// SessionMemoryStore reads and writes a single session's rolling markdown notes.
type SessionMemoryStore struct {
	Path string
}

// NewSessionMemoryStore creates a store backed by path.
func NewSessionMemoryStore(path string) *SessionMemoryStore {
	return &SessionMemoryStore{Path: path}
}

// Read returns the session memory content and true if the file exists.
func (s *SessionMemoryStore) Read() (string, bool, error) {
	if s == nil || strings.TrimSpace(s.Path) == "" {
		return "", false, nil
	}
	raw, err := os.ReadFile(s.Path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", false, nil
		}
		return "", false, err
	}
	return string(raw), true, nil
}

// Write atomically persists session memory notes.
func (s *SessionMemoryStore) Write(content string) error {
	if s == nil || strings.TrimSpace(s.Path) == "" {
		return errors.New("memory: empty session memory path")
	}
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o755); err != nil {
		return err
	}
	return writeFileAtomic(s.Path, []byte(content))
}
