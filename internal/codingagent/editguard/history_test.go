package editguard

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFileHistoryTrackAndRewindRestoresAndDeletes(t *testing.T) {
	root := t.TempDir()
	ws := filepath.Join(root, "ws")
	backups := filepath.Join(root, "backups")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}

	existing := filepath.Join(ws, "main.go")
	created := filepath.Join(ws, "extra.go")
	if err := os.WriteFile(existing, []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}

	hist := NewFileHistory(backups, ws, 10)

	// Checkpoint 1: edit existing file twice (first pre-edit state "v1" must be preserved).
	if _, err := hist.TrackBeforeEdit("turn-1", "main.go"); err != nil {
		t.Fatalf("TrackBeforeEdit turn-1 first: %v", err)
	}
	if err := os.WriteFile(existing, []byte("v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := hist.TrackBeforeEdit("turn-1", "main.go"); err != nil {
		t.Fatalf("TrackBeforeEdit turn-1 second: %v", err)
	}
	if err := os.WriteFile(existing, []byte("v2b"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Checkpoint 2: edit existing file to v3 and create a brand-new file extra.go.
	if _, err := hist.TrackBeforeEdit("turn-2", "main.go"); err != nil {
		t.Fatalf("TrackBeforeEdit turn-2 main.go: %v", err)
	}
	if err := os.WriteFile(existing, []byte("v3"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := hist.TrackBeforeEdit("turn-2", "extra.go"); err != nil {
		t.Fatalf("TrackBeforeEdit turn-2 extra.go: %v", err)
	}
	if err := os.WriteFile(created, []byte("new file"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Rewind to turn-2 -> main.go returns to "v2b", extra.go is removed.
	restored, err := hist.Rewind("turn-2")
	if err != nil {
		t.Fatalf("Rewind turn-2: %v", err)
	}
	if len(restored) != 2 {
		t.Fatalf("expected 2 files affected, got %v", restored)
	}
	got, _ := os.ReadFile(existing)
	if string(got) != "v2b" {
		t.Fatalf("main.go after turn-2 rewind = %q, want v2b", string(got))
	}
	if _, err := os.Stat(created); !os.IsNotExist(err) {
		t.Fatalf("extra.go should have been removed on rewind, stat err=%v", err)
	}

	// Rewind to turn-1 -> main.go returns to original "v1".
	if _, err := hist.Rewind("turn-1"); err != nil {
		t.Fatalf("Rewind turn-1: %v", err)
	}
	got, _ = os.ReadFile(existing)
	if string(got) != "v1" {
		t.Fatalf("main.go after turn-1 rewind = %q, want v1", string(got))
	}
	if len(hist.Checkpoints()) != 0 {
		t.Fatalf("expected 0 remaining checkpoints, got %d", len(hist.Checkpoints()))
	}
}
