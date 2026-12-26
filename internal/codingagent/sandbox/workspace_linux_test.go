package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceIsolation(t *testing.T) {
	if _, err := os.Stat(WorkspaceBwrap); os.IsNotExist(err) {
		t.Skip("requires bubblewrap")
	}
	dir := t.TempDir()
	project := filepath.Join(dir, "project with spaces")
	if err := os.MkdirAll(filepath.Join(project, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(dir, "outside")
	if err := os.WriteFile(outside, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(project, "link")); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command(WorkspaceBwrap, "--unshare-all", "--ro-bind", "/", "/", "--", "/bin/true").Run(); err != nil {
		t.Skipf("requires user namespaces: %v", err)
	}
	w, err := OpenWorkspace(t.Context(), project, filepath.Join(dir, "agent"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	run := func(script string) string {
		t.Helper()
		l, err := w.Prepare(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		cmd := exec.CommandContext(t.Context(), WorkspaceBwrap, append(l.Args, script)...)
		cmd.Dir, cmd.ExtraFiles, cmd.Env = "/", l.Files, []string{"TEST_SECRET=private"}
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v: %s", script, err, output)
		}
		return string(output)
	}
	netns, err := os.Readlink("/proc/self/ns/net")
	if err != nil {
		t.Fatal(err)
	}
	if got := run("readlink /proc/self/ns/net"); strings.TrimSpace(got) == netns {
		t.Fatal("network namespace is shared")
	}
	run(`set -e
test -z "$TEST_SECRET"
test ! -e link
test ! -e /etc/shadow
test ! -e /run/docker.sock
if touch .git/blocked; then exit 10; fi
if touch /usr/blocked; then exit 11; fi
printf test > /tmp/race3.log
printf demo > scratch.go`)
	if output := run("cat /tmp/race3.log && rm -f scratch.go /tmp/race3.log"); output != "test" {
		t.Fatalf("private temp did not persist: %s", output)
	}
	if err := os.Link(outside, filepath.Join(project, "shared")); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Prepare(t.Context()); err == nil {
		t.Fatal("allowed writable external hard link")
	}
	w.Close()
	if _, err := os.Stat(w.tmp.Name()); !os.IsNotExist(err) {
		t.Fatalf("private scratch not removed: %v", err)
	}
}

func TestWorkspaceRejectsBroadRoots(t *testing.T) {
	dir := t.TempDir()
	for _, path := range []string{"/", "/tmp", "/usr", dir, filepath.Join(dir, "agent")} {
		if w, err := OpenWorkspace(t.Context(), path, filepath.Join(dir, "agent")); err == nil {
			w.Close()
			t.Errorf("accepted %q", path)
		}
	}
}
