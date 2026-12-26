package sandbox

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestWorkspaceFile(t *testing.T) {
	const original = "outside file"
	dir := t.TempDir()
	workspace := filepath.Join(dir, "repo")
	other := filepath.Join(dir, "secret")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	path := filepath.Join(workspace, "sub", "dir", "file")
	ops, err := NewWorkspaceFile(root, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := ops.Mkdir(filepath.Dir(path)); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"first version", "short"} {
		if err := ops.WriteFile(path, text); err != nil {
			t.Fatal(err)
		}
		if !WorkspaceFile(root, path) {
			t.Fatal("regular file rejected")
		}
		if err := ops.Access(path); err != nil {
			t.Fatal(err)
		}
		if got, err := ops.ReadFile(path); err != nil || string(got) != text {
			t.Fatalf("ReadFile = %q, %v", got, err)
		}
	}

	for _, target := range []string{"", "relative", workspace, other, filepath.Dir(path), workspace + "/sub/../other"} {
		if WorkspaceFile(root, target) {
			t.Errorf("accepted %q", target)
		}
	}
	for _, name := range []string{".git", ".agents", ".codex", ".hiro"} {
		if WorkspaceFile(root, filepath.Join(workspace, "missing", name, "config")) {
			t.Errorf("accepted protected %s", name)
		}
	}
	unapproved := filepath.Join(workspace, "different")
	if ops.Mkdir(unapproved) == nil || ops.WriteFile(unapproved, "changed") == nil || ops.Access(unapproved) == nil {
		t.Fatal("accepted a changed tool path")
	}
	if _, err := ops.ReadFile(unapproved); err == nil {
		t.Fatal("accepted a changed read path")
	}

	// The path was safe at approval. Every operation must check again.
	for name, replace := range map[string]func() error{
		"outside": func() error { return os.Symlink(other, path) },
		"hard":    func() error { return os.Link(other, path) },
		"fifo":    func() error { return unix.Mkfifo(path, 0600) },
	} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := replace(); err != nil {
			t.Fatal(err)
		}
		if WorkspaceFile(root, path) || ops.WriteFile(path, "changed") == nil || ops.Access(path) == nil {
			t.Errorf("accepted %s replacement", name)
		}
		if _, err := ops.ReadFile(path); err == nil {
			t.Errorf("read %s replacement", name)
		}
	}
	if got, err := os.ReadFile(other); err != nil || string(got) != original {
		t.Fatalf("outside file = %q, %v", got, err)
	}

	if err := root.Rename("sub", ".git"); err != nil {
		t.Fatal(err)
	}
	if err := root.Symlink(".git", "sub"); err != nil {
		t.Fatal(err)
	}
	if ops.Mkdir(filepath.Dir(path)) == nil || WorkspaceFile(root, filepath.Join(workspace, "sub", "new")) {
		t.Fatal("followed parent symlink to protected directory")
	}
}

func TestWorkspaceGuardedFile(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	path := filepath.Join(sub, "file")
	if err := os.MkdirAll(sub, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	ops, err := NewWorkspaceFile(root, path)
	if err != nil {
		t.Fatal(err)
	}
	f, err := ops.OpenGuarded(path, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("initial"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := ops.OpenGuarded(path, true); !os.IsExist(err) {
		t.Fatal("ignored exclusive create", err)
	}
	parent, err := OpenRewindParent(root, path)
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	if err := os.Link(path, filepath.Join(dir, "hardlink")); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRewindTarget(root, parent, path); err == nil {
		t.Fatal("accepted hardlink")
	}
	if err := os.Remove(filepath.Join(dir, "hardlink")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(sub, filepath.Join(dir, ".git")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(".git", sub); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenRewindParent(root, path); err == nil {
		t.Fatal("accepted protected parent link")
	}
	if _, err := ReadRewindTarget(root, parent, path); err == nil {
		t.Fatal("mutated a moved directory")
	}
	if _, err := ops.OpenGuarded(path, false); err == nil {
		t.Fatal("followed protected parent link")
	}
}
