package webui

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Pi-in-Go/PiG/internal/codingagent/sandbox"
	"github.com/Pi-in-Go/PiG/internal/testenv"
)

func TestWorkspaceEditPaths(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("workspace sandbox is Linux-only")
	}
	dir := t.TempDir()
	root := filepath.Join(dir, "repo")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(dir, "secret")
	if err := os.WriteFile(outside, []byte("not in project"), 0600); err != nil {
		t.Fatal(err)
	}
	dirRoot, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer dirRoot.Close()
	if !sandbox.WorkspaceFile(dirRoot, filepath.Join(root, "new", "file.go")) {
		t.Fatal("rejected a new subdirectory")
	}
	for _, path := range []string{"", root, "relative", outside, filepath.Join(dir, "repo2", "file")} {
		if sandbox.WorkspaceFile(dirRoot, path) {
			t.Errorf("accepted %q", path)
		}
	}
	for _, target := range []string{outside, filepath.Join(dir, "missing"), dir} {
		t.Run(filepath.Base(target), func(t *testing.T) {
			link := filepath.Join(root, "link")
			if target == dir {
				testenv.RequireDirectoryLink(t, target, link)
			} else {
				testenv.Symlink(t, target, link)
			}
			defer os.Remove(link)
			if sandbox.WorkspaceFile(dirRoot, link) || sandbox.WorkspaceFile(dirRoot, filepath.Join(link, "new")) {
				t.Fatal("auto-approved symlink")
			}
		})
	}
	if err := os.Link(outside, filepath.Join(root, "hard")); err == nil && sandbox.WorkspaceFile(dirRoot, filepath.Join(root, "hard")) {
		t.Fatal("auto-approved hard link")
	}
}
