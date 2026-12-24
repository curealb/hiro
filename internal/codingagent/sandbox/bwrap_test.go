package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestIsExcludedCommand(t *testing.T) {
	excluded := []string{"docker", "git push", "npm run deploy"}

	cases := []struct {
		cmd  string
		want bool
	}{
		{"docker", true},
		{"docker ps -a", true},
		{"  git push origin main", true},
		{"dockerize -wait tcp://db:5432", false},
		{"git status", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := IsExcludedCommand(tc.cmd, excluded); got != tc.want {
			t.Errorf("IsExcludedCommand(%q) = %v, want %v", tc.cmd, got, tc.want)
		}
	}
}

func TestBuildBwrapArgsLayoutAndMasks(t *testing.T) {
	root := t.TempDir()
	ws := filepath.Join(root, "workspace")
	extraWrite := filepath.Join(root, "cache")
	secretDir := filepath.Join(root, "fake-ssh")
	missingDir := filepath.Join(root, "does-not-exist")
	for _, d := range []string{ws, extraWrite, secretDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	cfg := Config{
		Enabled:         true,
		WorkspaceDir:    ws,
		AllowWritePaths: []string{extraWrite, missingDir},
		DenyReadPaths:   []string{secretDir, missingDir, root}, // root is ancestor of ws -> must be skipped
		AllowNetwork:    false,
		ShellPath:       "/bin/bash",
	}

	args, err := BuildBwrapArgs(cfg, "echo 'hi'", map[string]string{
		"HTTPS_PROXY": "http://127.0.0.1:8888",
		"HTTP_PROXY":  "http://127.0.0.1:8888",
	})
	if err != nil {
		t.Fatalf("BuildBwrapArgs failed: %v", err)
	}

	// Verify core isolation flags.
	for _, flag := range []string{"--die-with-parent", "--new-session", "--unshare-pid", "--unshare-net"} {
		if !slices.Contains(args, flag) {
			t.Fatalf("missing flag %q in args: %v", flag, args)
		}
	}

	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--ro-bind / /") {
		t.Fatalf("expected --ro-bind / /, got: %s", joined)
	}
	if !strings.Contains(joined, "--bind "+ws+" "+ws) {
		t.Fatalf("expected workspace bind mount, got: %s", joined)
	}
	if !strings.Contains(joined, "--bind "+extraWrite+" "+extraWrite) {
		t.Fatalf("expected extraWrite bind mount, got: %s", joined)
	}
	if !strings.Contains(joined, "--tmpfs "+secretDir) {
		t.Fatalf("expected secretDir tmpfs mask, got: %s", joined)
	}
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "--tmpfs" && args[i+1] == root {
			t.Fatalf("must not mask ancestor of workspace, got: %s", joined)
		}
	}
	if strings.Contains(joined, missingDir) {
		t.Fatalf("must skip nonexistent paths, got: %s", joined)
	}
	if !strings.Contains(joined, "--setenv HTTPS_PROXY http://127.0.0.1:8888 --setenv HTTP_PROXY http://127.0.0.1:8888") {
		t.Fatalf("expected sorted --setenv flags, got: %s", joined)
	}
}

func TestWrapShellCommandHandlesDisabledExcludedAndQuoting(t *testing.T) {
	ws := t.TempDir()

	// Disabled -> pass through unchanged.
	cfg := DefaultConfig(ws)
	cfg.Enabled = false
	out, sandboxed, err := WrapShellCommand(cfg, "echo hi", nil)
	if err != nil || sandboxed || out != "echo hi" {
		t.Fatalf("disabled config: got (%q, %v, %v)", out, sandboxed, err)
	}

	// Excluded command -> pass through unchanged.
	cfg.Enabled = true
	cfg.ExcludedCommands = []string{"git push"}
	out, sandboxed, err = WrapShellCommand(cfg, "git push origin main", nil)
	if err != nil || sandboxed || out != "git push origin main" {
		t.Fatalf("excluded command: got (%q, %v, %v)", out, sandboxed, err)
	}

	// Normal command with single quotes -> wrapped and properly POSIX-quoted.
	out, sandboxed, err = WrapShellCommand(cfg, "echo 'hello world'", nil)
	if err != nil || !sandboxed {
		t.Fatalf("expected sandboxed command, got (%q, %v, %v)", out, sandboxed, err)
	}
	if !strings.HasPrefix(out, "'bwrap' ") || !strings.Contains(out, `'echo '\''hello world'\'''`) {
		t.Fatalf("unexpected quoted command:\n%s", out)
	}
}
