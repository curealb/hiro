package editguard

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestLiveHistoryPreflight(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "demo")
	cache := NewFileStateCache(dir)
	h := NewLiveHistory(dir)
	defer h.Close()
	write := func(path, text string) error { return os.WriteFile(path, []byte(text), 0600) }
	if err := h.Apply(cache, path, "first", true, write); err != nil {
		t.Fatal(err)
	}
	id := h.Checkpoints()[0].ID
	if err := h.Apply(cache, path, "second", true, func(string, string) error { return os.ErrPermission }); err == nil || len(h.Checkpoints()) != 1 {
		t.Fatal("failed edit retained")
	}
	if err := write(path, "user"); err != nil {
		t.Fatal(err)
	}
	if _, err := cache.RecordRead(path); err != nil {
		t.Fatal(err)
	}
	if err := h.Apply(cache, path, "third", true, write); err != nil {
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
