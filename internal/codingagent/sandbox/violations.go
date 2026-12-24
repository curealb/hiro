package sandbox

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// ViolationKind categorizes a blocked sandbox operation.
type ViolationKind string

const (
	ViolationNetwork    ViolationKind = "network"
	ViolationFilesystem ViolationKind = "filesystem"
)

const defaultMaxViolations = 100

// Violation records one operation rejected by the sandbox boundary.
type Violation struct {
	Timestamp time.Time
	Kind      ViolationKind
	Target    string
	Reason    string
}

// ViolationStore is a thread-safe bounded log of recent sandbox violations.
// Mirrors SandboxViolationStore in @anthropic-ai/sandbox-runtime.
type ViolationStore struct {
	mu         sync.RWMutex
	maxEntries int
	entries    []Violation
}

// NewViolationStore creates a ViolationStore capped at maxEntries (defaults to 100).
func NewViolationStore(maxEntries int) *ViolationStore {
	if maxEntries <= 0 {
		maxEntries = defaultMaxViolations
	}
	return &ViolationStore{maxEntries: maxEntries}
}

// Record appends v to the store, evicting the oldest entry when full.
func (s *ViolationStore) Record(v Violation) {
	if s == nil {
		return
	}
	if v.Timestamp.IsZero() {
		v.Timestamp = time.Now()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.maxEntries <= 0 {
		s.maxEntries = defaultMaxViolations
	}
	s.entries = append(s.entries, v)
	if len(s.entries) > s.maxEntries {
		s.entries = s.entries[len(s.entries)-s.maxEntries:]
	}
}

// Since returns a copy of all violations recorded at or after t.
func (s *ViolationStore) Since(t time.Time) []Violation {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []Violation
	for _, v := range s.entries {
		if !v.Timestamp.Before(t) {
			out = append(out, v)
		}
	}
	return out
}

// List returns a copy of all retained violations.
func (s *ViolationStore) List() []Violation {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]Violation(nil), s.entries...)
}

// Clear removes all stored violations.
func (s *ViolationStore) Clear() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.entries = nil
	s.mu.Unlock()
}

// DetectStderrViolations inspects command output for common Linux/bwrap
// filesystem and network isolation error signatures.
func DetectStderrViolations(output string) []Violation {
	lower := strings.ToLower(output)
	var detected []Violation
	seen := map[string]struct{}{}
	add := func(kind ViolationKind, reason string) {
		key := string(kind) + ":" + reason
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		detected = append(detected, Violation{Kind: kind, Reason: reason})
	}

	if strings.Contains(lower, "read-only file system") {
		add(ViolationFilesystem, "write blocked outside writable workspace (read-only root filesystem)")
	}
	if strings.Contains(lower, "permission denied") {
		add(ViolationFilesystem, "operation denied by sandbox filesystem permissions")
	}
	if strings.Contains(lower, "network is unreachable") ||
		strings.Contains(lower, "temporary failure in name resolution") ||
		strings.Contains(lower, "could not resolve host") {
		add(ViolationNetwork, "outbound network disabled inside sandbox (--unshare-net)")
	}
	return detected
}

// AnnotateStderr appends a `<sandbox_violations>` summary block to output when
// either explicit proxy/runtime violations were recorded or stderr matches
// known sandbox rejection signatures.
// Mirrors Claude Code's annotateStderrWithSandboxFailures().
func AnnotateStderr(command, output string, recorded []Violation) string {
	all := make([]Violation, 0, len(recorded)+2)
	all = append(all, recorded...)

	// Only infer generic stderr hints when no explicit violation of the same kind
	// was already captured (e.g. proxy already recorded the exact blocked domain).
	hasExplicit := map[ViolationKind]bool{}
	for _, v := range recorded {
		hasExplicit[v.Kind] = true
	}
	for _, inferred := range DetectStderrViolations(output) {
		if !hasExplicit[inferred.Kind] {
			all = append(all, inferred)
		}
	}
	if len(all) == 0 {
		return output
	}

	var b strings.Builder
	trimmed := strings.TrimRight(output, "\n")
	if trimmed != "" {
		b.WriteString(trimmed)
		b.WriteString("\n\n")
	}
	b.WriteString("<sandbox_violations>\n")
	if cmd := strings.TrimSpace(command); cmd != "" {
		fmt.Fprintf(&b, "command: %s\n", cmd)
	}
	for _, v := range all {
		if v.Target != "" {
			fmt.Fprintf(&b, "- [%s] %s: %s\n", v.Kind, v.Target, v.Reason)
		} else {
			fmt.Fprintf(&b, "- [%s] %s\n", v.Kind, v.Reason)
		}
	}
	b.WriteString("This command hit sandbox restrictions rather than a normal application bug.\n")
	b.WriteString("</sandbox_violations>")
	return b.String()
}
