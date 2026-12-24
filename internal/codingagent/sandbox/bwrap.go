package sandbox

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// BuildBwrapArgs builds the bubblewrap (bwrap) argument vector that runs
// command inside an isolated Linux namespace with:
//   - read-only root filesystem (--ro-bind / /)
//   - isolated /tmp (--tmpfs /tmp), /dev, /proc, PID/UTS/IPC namespaces
//   - optional network namespace isolation (--unshare-net when !AllowNetwork)
//   - read-write bind mounts for WorkspaceDir and existing AllowWritePaths
//   - empty tmpfs masks over existing DenyReadPaths (e.g. ~/.ssh, ~/.aws)
func BuildBwrapArgs(cfg Config, command string, envOverrides map[string]string) ([]string, error) {
	ws := ExpandPath(cfg.WorkspaceDir, "")
	if ws == "" {
		return nil, errors.New("sandbox: workspace directory is required")
	}
	if strings.TrimSpace(command) == "" {
		return nil, errors.New("sandbox: command is required")
	}

	shellPath := strings.TrimSpace(cfg.ShellPath)
	if shellPath == "" {
		shellPath = "/bin/bash"
	}

	args := []string{
		"--die-with-parent",
		"--new-session",
		"--ro-bind", "/", "/",
		"--dev", "/dev",
		"--proc", "/proc",
		"--tmpfs", "/tmp",
		"--unshare-pid",
		"--unshare-uts",
		"--unshare-ipc",
	}
	if !cfg.AllowNetwork {
		args = append(args, "--unshare-net")
	}

	// Mount workspace and any additional existing writable paths read-write.
	seenWrite := map[string]struct{}{}
	addWritable := func(p string) {
		if p == "" {
			return
		}
		if _, dup := seenWrite[p]; dup {
			return
		}
		seenWrite[p] = struct{}{}
		args = append(args, "--bind", p, p)
	}
	addWritable(ws)
	for _, raw := range cfg.AllowWritePaths {
		expanded := ExpandPath(raw, ws)
		if expanded == "" || !pathExists(expanded) {
			continue
		}
		addWritable(expanded)
	}

	// Mask sensitive credential directories with empty tmpfs mounts.
	// Skip paths that do not exist or would mask the workspace itself.
	seenDeny := map[string]struct{}{}
	for _, raw := range cfg.DenyReadPaths {
		expanded := ExpandPath(raw, ws)
		if expanded == "" {
			continue
		}
		if _, dup := seenDeny[expanded]; dup {
			continue
		}
		if isSameOrAncestor(expanded, ws) {
			continue
		}
		info, err := os.Stat(expanded)
		if err != nil || !info.IsDir() {
			continue
		}
		seenDeny[expanded] = struct{}{}
		args = append(args, "--tmpfs", expanded)
	}

	args = append(args, "--chdir", ws)

	if len(envOverrides) > 0 {
		keys := make([]string, 0, len(envOverrides))
		for k := range envOverrides {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			args = append(args, "--setenv", k, envOverrides[k])
		}
	}

	args = append(args, "--", shellPath, "-c", command)
	return args, nil
}

// WrapShellCommand wraps command into a single shell command line invoking
// bwrap. Returns (originalCommand, false, nil) when sandboxing is disabled or
// the command matches cfg.ExcludedCommands.
func WrapShellCommand(cfg Config, command string, envOverrides map[string]string) (wrapped string, sandboxed bool, err error) {
	if !cfg.Enabled || IsExcludedCommand(command, cfg.ExcludedCommands) {
		return command, false, nil
	}
	args, err := BuildBwrapArgs(cfg, command, envOverrides)
	if err != nil {
		return "", false, err
	}
	bwrapPath := strings.TrimSpace(cfg.BwrapPath)
	if bwrapPath == "" {
		bwrapPath = "bwrap"
	}
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, ShellQuote(bwrapPath))
	for _, a := range args {
		parts = append(parts, ShellQuote(a))
	}
	return strings.Join(parts, " "), true, nil
}

// ShellQuote safely single-quotes s for POSIX shells.
func ShellQuote(s string) string {
	if s == "" {
		return "''"
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func pathExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func isSameOrAncestor(candidate, target string) bool {
	c := filepath.Clean(candidate)
	t := filepath.Clean(target)
	if c == t {
		return true
	}
	sep := string(filepath.Separator)
	if !strings.HasSuffix(c, sep) {
		c += sep
	}
	return strings.HasPrefix(t, c)
}
