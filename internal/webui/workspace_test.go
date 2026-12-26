package webui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceExplorerPaths(t *testing.T) {
	base := filepath.Join(t.TempDir(), "a b")
	if err := os.Mkdir(base, 0700); err != nil {
		t.Fatal(err)
	}
	got, err := workspacePath("\"" + base + "\"")
	if err != nil || got != base {
		t.Fatalf("quoted path: %q %v", got, err)
	}
	if filepath.Separator != '/' {
		return
	}
	t.Setenv("WSL_DISTRO_NAME", "Ubuntu")
	for _, host := range []string{"wsl.localhost", "wsl$"} {
		path := "\\\\" + host + "\\ubuntu" + strings.ReplaceAll(base, "/", "\\")
		if got, err := workspacePath("\"" + path + "\""); err != nil || got != base {
			t.Fatalf("WSL %s: %q %v", host, got, err)
		}
		if _, err := workspacePath(strings.Replace(path, "ubuntu", "Debian", 1)); err == nil {
			t.Fatal("resolved path from a different distribution")
		}
	}
}

func TestWorkspaceBookmarksAcrossRestarts(t *testing.T) {
	dir := t.TempDir()
	first, next := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	a := app{agentDir: dir}
	a.CWD = first
	items := []workspace{{Path: first, Name: "one"}, {Path: next, Name: "two"}}
	if err := a.saveWebData("workspaces.json", items); err != nil {
		t.Fatal(err)
	}
	restarted := app{agentDir: dir}
	restarted.CWD = next
	got := restarted.loadWorkspaces()
	if len(got) != 2 || got[0] != items[1] || got[1] != items[0] {
		t.Fatalf("wrong launch workspace or duplicate bookmark: %#v", got)
	}
	// Stale bookmarks remain removable and cannot silently create folders.
	if _, err := workspacePath(next); err == nil {
		t.Fatal("accepted a missing folder")
	}
	if err := os.Mkdir(next, 0700); err != nil {
		t.Fatal(err)
	}
	if path, err := workspacePath(next); err != nil || path != next {
		t.Fatalf("workspacePath: %q %v", path, err)
	}
	if _, err := workspacePath(filepath.Join(dir, "web", "workspaces.json")); err == nil {
		t.Fatal("accepted a file as a directory")
	}
}
