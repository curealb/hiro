package editguard

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestFileStateCacheReadBeforeEditAndStaleDetection(t *testing.T) {
	dir := t.TempDir()
	cache := NewFileStateCache(dir)

	existing := filepath.Join(dir, "app.go")
	if err := os.WriteFile(existing, []byte("package main\n// v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Creating a brand-new file is allowed for write (allowCreate=true), denied for edit (allowCreate=false).
	if err := cache.ValidateBeforeEdit("new.go", true); err != nil {
		t.Fatalf("expected new file create allowed, got %v", err)
	}
	if err := cache.ValidateBeforeEdit("new.go", false); err == nil {
		t.Fatal("expected edit on nonexistent file to fail")
	}

	// 2. Modifying an existing file before reading fails with ErrNotReadBeforeEdit.
	if err := cache.ValidateBeforeEdit("app.go", true); !errors.Is(err, ErrNotReadBeforeEdit) {
		t.Fatalf("expected ErrNotReadBeforeEdit, got %v", err)
	}

	// 3. After RecordRead, editing passes.
	if _, err := cache.RecordRead("app.go"); err != nil {
		t.Fatalf("RecordRead: %v", err)
	}
	if err := cache.ValidateBeforeEdit("app.go", false); err != nil {
		t.Fatalf("expected validation to pass after read, got %v", err)
	}

	// 4. External modification on disk triggers ErrFileModifiedExternally.
	if err := os.WriteFile(existing, []byte("package main\n// v2 modified externally\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cache.ValidateBeforeEdit("app.go", false); !errors.Is(err, ErrFileModifiedExternally) {
		t.Fatalf("expected ErrFileModifiedExternally, got %v", err)
	}

	// 5. Re-reading refreshes the snapshot and allows editing again; RecordWrite keeps consecutive edits valid.
	if _, err := cache.RecordRead("app.go"); err != nil {
		t.Fatalf("RecordRead after external edit: %v", err)
	}
	if err := cache.ValidateBeforeEdit("app.go", false); err != nil {
		t.Fatalf("expected validation to pass after re-read, got %v", err)
	}
	if err := os.WriteFile(existing, []byte("package main\n// v3 by agent\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := cache.RecordWrite("app.go"); err != nil {
		t.Fatalf("RecordWrite: %v", err)
	}
	if err := cache.ValidateBeforeEdit("app.go", false); err != nil {
		t.Fatalf("expected consecutive edit after RecordWrite to pass, got %v", err)
	}
}
