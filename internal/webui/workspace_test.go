package webui

import (
	"os"
	"path/filepath"
	"testing"
)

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
