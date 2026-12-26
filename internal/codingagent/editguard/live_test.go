package editguard

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func openForHistory(path string, create bool) (*os.File, error) {
	flags := os.O_RDWR
	if create {
		flags |= os.O_CREATE | os.O_EXCL
	}
	return os.OpenFile(path, flags, 0600)
}

func TestLiveHistoryPreflight(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "demo")
	cache := NewFileStateCache(dir)
	h := NewLiveHistory(dir)
	defer h.Close()
	write := func(path, text string) error { return os.WriteFile(path, []byte(text), 0600) }
	if err := h.Apply(t.Context(), cache, path, "first", true, nil, openForHistory); err != nil {
		t.Fatal(err)
	}
	id := h.Checkpoints()[0].ID
	if err := h.Apply(t.Context(), cache, path, "second", true, nil, func(string, bool) (*os.File, error) { return nil, os.ErrPermission }); err == nil || len(h.Checkpoints()) != 1 {
		t.Fatal("failed edit retained")
	}
	if err := write(path, "user"); err != nil {
		t.Fatal(err)
	}
	if _, err := cache.RecordRead(path); err != nil {
		t.Fatal(err)
	}
	if err := h.Apply(t.Context(), cache, path, "third", true, nil, openForHistory); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Rewind(id); !errors.Is(err, ErrFileModifiedExternally) {
		t.Fatal("cannot rewind through a user edit", err)
	}
	cp := h.Checkpoints()[1]
	if err := write(cp.Files[path].BackupFile, "modified backup"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Rewind(cp.ID); err == nil {
		t.Fatal("accepted modified backup")
	}
	if raw, _ := os.ReadFile(path); string(raw) != "third" {
		t.Fatalf("unexpected edit %s", raw)
	}
}

func TestLiveCommitChecksFinalDescriptor(t *testing.T) {
	for _, test := range []string{"changed", "replaced", "appeared", "cancelled", "different edit base"} {
		t.Run(test, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "file")
			h := NewLiveHistory(dir)
			defer h.Close()
			cache := NewFileStateCache(dir)
			put := func(name, text string) {
				if err := os.WriteFile(name, []byte(text), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if test != "appeared" {
				put(path, "old")
				cache.Observe(path, []byte("old"))
			}
			want := "old"
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			calls := 0
			open := func(name string, create bool) (*os.File, error) {
				calls++
				if calls == 2 || create {
					switch test {
					case "changed", "appeared":
						want = "external"
						put(path, want)
					case "replaced":
						put(path+".tmp", "old")
						if err := os.Rename(path+".tmp", path); err != nil {
							t.Fatal(err)
						}
					case "cancelled":
						cancel()
					}
				}
				return openForHistory(name, create)
			}
			err := h.Apply(ctx, cache, path, "new", test != "different edit base", []byte("stale"), open)
			if err == nil || len(h.Checkpoints()) != 0 {
				t.Fatal("accepted conflicting mutation", err)
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != want {
				t.Fatal(string(data), err)
			}
		})
	}
}

func TestLiveRewindPinsWorkspace(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "repo")
	sub := filepath.Join(root, "sub")
	path := filepath.Join(sub, "file")
	if err := os.MkdirAll(sub, 0700); err != nil {
		t.Fatal(err)
	}
	h := NewLiveHistory(root)
	defer h.Close()
	cache := NewFileStateCache(root)
	if err := h.Apply(t.Context(), cache, path, "created", true, nil, openForHistory); err != nil {
		t.Fatal(err)
	}
	if err := h.Apply(t.Context(), cache, path, "changed", true, nil, openForHistory); err != nil {
		t.Fatal(err)
	}
	points := h.Checkpoints()
	if err := os.Rename(root, root+"-saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sub, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Rewind(points[1].ID); err == nil {
		t.Fatal("accepted replacement workspace")
	}
	for _, p := range []string{path, filepath.Join(root+"-saved", "sub", "file")} {
		if data, err := os.ReadFile(p); err != nil || string(data) != "changed" {
			t.Fatal(p, string(data), err)
		}
	}
	if err := os.Rename(root, root+"-other"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(root+"-saved", root); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Rewind(points[1].ID); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "created" {
		t.Fatal(string(data), err)
	}
	if err := cache.ValidateBeforeEdit(path, false); err != nil {
		t.Fatal("rewind left stale cache", err)
	}
	if _, err := h.Rewind(points[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := cache.Get(path); ok {
		t.Fatal("rewind left deleted file cached")
	}
}
