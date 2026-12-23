package memory

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestIsSessionMemoryEmpty(t *testing.T) {
	if !IsSessionMemoryEmpty("") {
		t.Fatalf("expected empty string to be empty")
	}
	if !IsSessionMemoryEmpty(DefaultSessionMemoryTemplate) {
		t.Fatalf("expected untouched template to be empty")
	}
	populated := DefaultSessionMemoryTemplate + "\n- Implemented layered micro-compaction in coding/session.go\n"
	if IsSessionMemoryEmpty(populated) {
		t.Fatalf("expected populated session memory to be non-empty")
	}
}

func TestTruncateSessionMemory(t *testing.T) {
	content := strings.Repeat("line of session memory\n", 100)
	got := TruncateSessionMemory(content, 200)
	if !strings.Contains(got, "[Session memory truncated for compaction budget]") {
		t.Fatalf("expected truncation marker, got %q", got)
	}
	body, _, _ := strings.Cut(got, "\n\n[Session memory")
	if len(body) > 200 {
		t.Fatalf("expected truncated body <= 200 bytes, got %d", len(body))
	}
}

func TestSessionMemoryStoreReadWrite(t *testing.T) {
	path := SessionMemoryPath(t.TempDir(), "sess/123:abc")
	store := NewSessionMemoryStore(path)

	if _, ok, err := store.Read(); err != nil || ok {
		t.Fatalf("expected missing session memory, got ok=%v err=%v", ok, err)
	}

	note := "# Current State\nWorking on Step 2.3 sessionMemoryCompact.\n"
	if err := store.Write(note); err != nil {
		t.Fatalf("Write: %v", err)
	}
	got, ok, err := store.Read()
	if err != nil || !ok || got != note {
		t.Fatalf("Read mismatch: ok=%v err=%v got=%q", ok, err, got)
	}
	if filepath.Base(path) != "sess_123_abc.md" {
		t.Fatalf("expected sanitized filename, got %q", filepath.Base(path))
	}
}
