package sandbox

import (
	"os"
	"path/filepath"
	"strings"
)

// Config defines the filesystem, network, and command-exemption boundaries for
// the local lightweight sandbox.
// Mirrors Claude Code's sandbox settings in src/utils/sandbox/sandbox-adapter.ts.
type Config struct {
	Enabled          bool
	WorkspaceDir     string
	AllowWritePaths  []string
	DenyReadPaths    []string
	AllowNetwork     bool
	AllowedDomains   []string
	ExcludedCommands []string
	BwrapPath        string
	ShellPath        string
}

// DefaultDenyReadPaths returns common host credential directories that should
// be hidden from sandboxed child processes by default.
func DefaultDenyReadPaths() []string {
	return []string{
		"~/.ssh",
		"~/.aws",
		"~/.gnupg",
		"~/.kube",
	}
}

// DefaultConfig returns a secure default sandbox configuration rooted at workspaceDir.
func DefaultConfig(workspaceDir string) Config {
	return Config{
		Enabled:       true,
		WorkspaceDir:  workspaceDir,
		DenyReadPaths: DefaultDenyReadPaths(),
		AllowNetwork:  false,
		BwrapPath:     "bwrap",
		ShellPath:     "/bin/bash",
	}
}

// ExpandPath expands leading "~" to the user's home directory and resolves
// relative paths against baseDir.
func ExpandPath(raw, baseDir string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		return ""
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if p == "~" {
				p = home
			} else {
				p = filepath.Join(home, p[2:])
			}
		}
	}
	if !filepath.IsAbs(p) && strings.TrimSpace(baseDir) != "" {
		p = filepath.Join(baseDir, p)
	}
	return filepath.Clean(p)
}

// IsExcludedCommand reports whether command matches any entry in excluded
// (exact match or prefix match on a whitespace boundary).
// Mirrors Claude Code's sandbox.excludedCommands matching.
func IsExcludedCommand(command string, excluded []string) bool {
	trimmed := strings.TrimSpace(command)
	if trimmed == "" || len(excluded) == 0 {
		return false
	}
	for _, rawRule := range excluded {
		rule := strings.TrimSpace(rawRule)
		if rule == "" {
			continue
		}
		if trimmed == rule {
			return true
		}
		if strings.HasPrefix(trimmed, rule) {
			next := trimmed[len(rule)]
			if next == ' ' || next == '\t' || next == '\n' {
				return true
			}
		}
	}
	return false
}
