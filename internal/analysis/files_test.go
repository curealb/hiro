package analysis

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestAnalysisWorkspace(t *testing.T) {
	limits := ResultConfig{MaxArtifactMiB: 1, SessionStorageMiB: 2}
	open := func(t *testing.T, samples, agentDir string) *Workspace {
		t.Helper()
		w, err := OpenWorkspace(samples, agentDir, limits)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := w.Close(); err != nil {
				t.Error(err)
			}
		})
		return w
	}
	link := func(t *testing.T, target, name string) {
		t.Helper()
		if err := os.Symlink(target, name); err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("symlink unavailable: %v", err)
			}
			t.Fatal(err)
		}
	}

	t.Run("read only samples and scoped listings", func(t *testing.T) {
		samples := t.TempDir()
		if err := os.Mkdir(filepath.Join(samples, "nested"), 0700); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(samples, "nested", "trace.log")
		if err := os.WriteFile(file, []byte("sample"), 0600); err != nil {
			t.Fatal(err)
		}
		w := open(t, samples, t.TempDir())
		f, err := OpenRegular(w.Samples, "nested/trace.log")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if data, err := io.ReadAll(f); err != nil || string(data) != "sample" {
			t.Fatalf("read = %q, %v", data, err)
		}
		if _, err := f.WriteString("modified"); err == nil {
			t.Fatal("sample descriptor was writable")
		}
		for _, path := range []string{file, "nested", "../outside", "nested/../nested/trace.log", "./nested/trace.log", `nested\trace.log`, "C:/file"} {
			if invalid, err := OpenRegular(w.Samples, path); err == nil {
				invalid.Close()
				t.Errorf("opened %q", path)
			}
		}
		for _, tc := range []struct{ dir, query, want string }{
			{"", "", "\"nested/\"\n"},
			{"nested", "", "\"nested/trace.log\"\n"},
			{".", ".log", "\"nested/trace.log\"\n"},
			{".", ".*", "(no entries)"},
		} {
			if got, err := w.List(t.Context(), tc.dir, tc.query); err != nil || got != tc.want {
				t.Errorf("list %q %q = %q, %v", tc.dir, tc.query, got, err)
			}
		}
		for _, dir := range []string{"..", samples, "nested/trace.log"} {
			if _, err := w.List(t.Context(), dir, ""); err == nil {
				t.Errorf("listed %q", dir)
			}
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := w.List(ctx, ".", "trace"); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled list: %v", err)
		}
	})

	t.Run("links cannot expose files or redirect reports", func(t *testing.T) {
		samples, outside, agentDir := t.TempDir(), t.TempDir(), t.TempDir()
		secret := filepath.Join(outside, "secret.txt")
		if err := os.WriteFile(secret, []byte("private"), 0600); err != nil {
			t.Fatal(err)
		}
		link(t, secret, filepath.Join(samples, "direct"))
		link(t, outside, filepath.Join(samples, "indirect"))
		link(t, ".", filepath.Join(samples, "self"))
		w := open(t, samples, agentDir)
		for _, path := range []string{"direct", "indirect/secret.txt"} {
			if f, err := OpenRegular(w.Samples, path); err == nil {
				f.Close()
				t.Errorf("opened link %q", path)
			}
		}
		for _, dir := range []string{"indirect", "self"} {
			if _, err := w.List(t.Context(), dir, ""); err == nil {
				t.Errorf("listed link %q", dir)
			}
		}
		for _, query := range []string{"", "secret"} {
			if got, err := w.List(t.Context(), ".", query); err != nil || got != "(no entries)" {
				t.Errorf("links leaked via list: %q, %v", got, err)
			}
		}
		link(t, secret, filepath.Join(w.Reports.Name(), "shadow.txt"))
		if _, err := w.Save("shadow.txt", "replace"); err == nil {
			t.Fatal("followed report link")
		}
		if data, err := os.ReadFile(secret); err != nil || string(data) != "private" {
			t.Fatalf("outside file = %q, %v", data, err)
		}
		other := t.TempDir()
		link(t, outside, filepath.Join(other, "analysis"))
		if bad, err := OpenWorkspace(samples, other, limits); err == nil {
			bad.Close()
			t.Fatal("followed linked report parent")
		}
	})

	t.Run("private report paths and session scoped IDs", func(t *testing.T) {
		samples, agentDir := t.TempDir(), t.TempDir()
		w, other := open(t, samples, agentDir), open(t, samples, agentDir)
		root, err := filepath.EvalSymlinks(agentDir)
		if err != nil {
			t.Fatal(err)
		}
		dir := w.Reports.Name()
		if filepath.Dir(dir) != filepath.Join(root, "analysis") || dir == other.Reports.Name() {
			t.Fatalf("unexpected report directories %q %q", dir, other.Reports.Name())
		}
		id, err := w.Save("review.md", "original")
		if err != nil {
			t.Fatal(err)
		}
		for file, want := range map[string]os.FileMode{dir: 0700, filepath.Join(dir, "review.md"): 0600} {
			info, err := os.Stat(file)
			if err != nil {
				t.Fatal(err)
			}
			if runtime.GOOS != "windows" && info.Mode().Perm() != want {
				t.Errorf("mode %q = %o, want %o", file, info.Mode().Perm(), want)
			}
		}
		for _, name := range []string{"review.md", "../result.txt", filepath.Join(samples, "report.md"), "nested/x.md", `..\x.md`, "file:stream.md", "run.sh"} {
			if _, err := w.Save(name, "replacement"); err == nil {
				t.Errorf("unexpected write %q", name)
			}
		}
		if _, err := other.Save("review.md", "other"); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{id, "review.md", "../review.md", filepath.Join(dir, "review.md")} {
			if f, err := other.Artifact(key); err == nil {
				f.Close()
				t.Errorf("accepted invalid ID %q", key)
			}
		}
		f, err := w.Artifact(id)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if data, err := io.ReadAll(f); err != nil || string(data) != "original" {
			t.Fatalf("report = %q, %v", data, err)
		}
		if entries, err := os.ReadDir(samples); err != nil || len(entries) != 0 {
			t.Fatalf("sample directory changed: %v, %v", entries, err)
		}
	})

	t.Run("file and session byte limits", func(t *testing.T) {
		w := open(t, t.TempDir(), t.TempDir())
		mib := strings.Repeat("x", 1<<20)
		for _, invalid := range []string{"", mib + "!"} {
			if _, err := w.Save("", invalid); err == nil {
				t.Fatalf("saved %d bytes", len(invalid))
			}
		}
		for range 2 {
			id, err := w.Save("", mib)
			if err != nil {
				t.Fatal(err)
			}
			f, err := w.Artifact(id)
			if err != nil {
				t.Fatal(err)
			}
			f.Close()
		}
		if _, err := w.Save("overflow.txt", "x"); err == nil {
			t.Fatal("exceeded session byte limit")
		}
		if entries, err := os.ReadDir(w.Reports.Name()); err != nil || len(entries) != 2 {
			t.Fatalf("unexpected reports: %v, %v", entries, err)
		}
	})

	t.Run("sample tree cannot contain outputs", func(t *testing.T) {
		samples := t.TempDir()
		agentDir := filepath.Join(samples, "agent")
		if err := os.Mkdir(agentDir, 0700); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{"", samples, agentDir} {
			if bad, err := OpenWorkspace(path, agentDir, limits); err == nil {
				bad.Close()
				t.Fatalf("accepted sample root %q", path)
			}
		}
		if _, err := os.Stat(filepath.Join(agentDir, "analysis")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("created report directory in sample tree: %v", err)
		}
	})
}

func TestAnalysisCleanup(t *testing.T) {
	for _, save := range []bool{true, false} {
		w, err := OpenWorkspace(t.TempDir(), t.TempDir(), DefaultConfig().Results)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Save("", "temporary excerpt"); err != nil {
			t.Fatal(err)
		}
		if save {
			if _, err := w.Save("final.md", "report"); err != nil {
				t.Fatal(err)
			}
		}
		dir := w.Reports.Name()
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		entries, err := os.ReadDir(dir)
		if !save {
			if !os.IsNotExist(err) {
				t.Fatalf("empty session retained %s", dir)
			}
		} else if err != nil || len(entries) != 1 || entries[0].Name() != "final.md" {
			t.Fatalf("wanted only the saved report, got %v, %v", entries, err)
		}
	}
}
