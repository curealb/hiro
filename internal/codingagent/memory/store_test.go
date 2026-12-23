package memory

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTruncateEntrypointWithinLimits(t *testing.T) {
	raw := "- [prefs.md](prefs.md) — user prefers Go\n- [arch.md](arch.md) — layered compaction\n"
	got := TruncateEntrypointContent(raw)
	if got.WasLineTruncated || got.WasByteTruncated {
		t.Fatalf("expected no truncation, got line=%v byte=%v", got.WasLineTruncated, got.WasByteTruncated)
	}
	if got.LineCount != 2 || got.Content != strings.TrimSpace(raw) {
		t.Fatalf("unexpected result: %+v", got)
	}
}

func TestTruncateEntrypointLineCap(t *testing.T) {
	var lines []string
	for i := 1; i <= 250; i++ {
		lines = append(lines, fmt.Sprintf("- item %d", i))
	}
	got := TruncateEntrypointContent(strings.Join(lines, "\n"))
	if !got.WasLineTruncated || got.WasByteTruncated {
		t.Fatalf("expected line-only truncation, got line=%v byte=%v", got.WasLineTruncated, got.WasByteTruncated)
	}
	if !strings.Contains(got.Content, "- item 200") || strings.Contains(got.Content, "- item 201") {
		t.Fatalf("expected cutoff right at line 200")
	}
	if !strings.Contains(got.Content, "250 lines (limit: 200)") {
		t.Fatalf("expected line-cap warning, got tail: %q", got.Content[len(got.Content)-160:])
	}
}

func TestTruncateEntrypointByteCap(t *testing.T) {
	// 50 lines * 600 bytes = 30,000 bytes (> 25,000) while under 200 lines.
	var lines []string
	for i := 1; i <= 50; i++ {
		lines = append(lines, fmt.Sprintf("L%02d:%s", i, strings.Repeat("a", 596)))
	}
	got := TruncateEntrypointContent(strings.Join(lines, "\n"))
	if got.WasLineTruncated || !got.WasByteTruncated {
		t.Fatalf("expected byte-only truncation, got line=%v byte=%v", got.WasLineTruncated, got.WasByteTruncated)
	}
	if !strings.Contains(got.Content, "index entries are too long") {
		t.Fatalf("expected byte-cap warning, got tail: %q", got.Content[len(got.Content)-180:])
	}
	// Verify cut landed cleanly on a newline boundary (no half-truncated line before warning).
	body, _, ok := strings.Cut(got.Content, "\n\n> WARNING:")
	if !ok {
		t.Fatalf("missing warning separator")
	}
	bodyLines := strings.Split(body, "\n")
	last := bodyLines[len(bodyLines)-1]
	if len(last) != 600 {
		t.Fatalf("expected clean newline cut (line len 600), got len %d", len(last))
	}
}

func TestStoreReadWriteAndScanTopicFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "memory")
	store := NewStore(dir)

	// Missing MEMORY.md returns ok=false without error.
	if _, ok, err := store.ReadEntrypoint(); err != nil || ok {
		t.Fatalf("expected missing entrypoint (ok=false, err=nil), got ok=%v err=%v", ok, err)
	}

	if err := store.WriteEntrypoint("# Memory\n- [user_role.md](user_role.md) — Go developer\n"); err != nil {
		t.Fatalf("WriteEntrypoint: %v", err)
	}
	ep, ok, err := store.ReadEntrypoint()
	if err != nil || !ok || !strings.Contains(ep.Content, "user_role.md") {
		t.Fatalf("ReadEntrypoint failed: ok=%v err=%v content=%q", ok, err, ep.Content)
	}

	olderPath, err := store.WriteTopic("user_role.md", "---\nname: user role\ndescription: Go backend developer\ntype: user\n---\n\nWorks in Go.\n")
	if err != nil {
		t.Fatalf("WriteTopic older: %v", err)
	}
	newerPath, err := store.WriteTopic("feedback_style.md", "---\nname: style\ndescription: Keep answers concise\ntype: feedback\n---\n\nNo fluff.\n")
	if err != nil {
		t.Fatalf("WriteTopic newer: %v", err)
	}

	// Set deterministic mtimes so newest-first ordering is guaranteed.
	t1 := time.Now().Add(-2 * time.Minute)
	t2 := time.Now().Add(-1 * time.Minute)
	if err := os.Chtimes(olderPath, t1, t1); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(newerPath, t2, t2); err != nil {
		t.Fatal(err)
	}

	headers, err := store.ScanTopicFiles()
	if err != nil {
		t.Fatalf("ScanTopicFiles: %v", err)
	}
	if len(headers) != 2 {
		t.Fatalf("expected 2 topic files (excluding MEMORY.md), got %d", len(headers))
	}
	if headers[0].Filename != "feedback_style.md" || headers[0].Type != MemoryTypeFeedback || headers[0].Description != "Keep answers concise" {
		t.Fatalf("unexpected first header: %+v", headers[0])
	}
	if headers[1].Filename != "user_role.md" || headers[1].Type != MemoryTypeUser {
		t.Fatalf("unexpected second header: %+v", headers[1])
	}

	manifest := FormatMemoryManifest(headers)
	if !strings.Contains(manifest, "- feedback_style.md [feedback]: Keep answers concise") {
		t.Fatalf("unexpected manifest: %q", manifest)
	}

	// Path traversal must be rejected.
	if _, err := store.WriteTopic("../escape.md", "bad"); err == nil {
		t.Fatalf("expected path traversal to be rejected")
	}
	if _, err := store.WriteTopic("notes.txt", "bad"); err == nil {
		t.Fatalf("expected non-.md extension to be rejected")
	}
}

func TestProjectMemoryDirDeterministicAndDistinct(t *testing.T) {
	d1 := ProjectMemoryDir("/home/u/.hiro", "/home/u/code/hiro")
	d2 := ProjectMemoryDir("/home/u/.hiro", "/home/u/code/hiro/")
	d3 := ProjectMemoryDir("/home/u/.hiro", "/home/u/other/hiro")
	if d1 != d2 {
		t.Fatalf("expected normalized paths to produce same dir: %q vs %q", d1, d2)
	}
	if d1 == d3 {
		t.Fatalf("expected distinct projects with same basename to produce different dirs: %q", d1)
	}
	if !strings.HasSuffix(d1, string(filepath.Separator)+"memory") {
		t.Fatalf("expected path ending in /memory, got %q", d1)
	}
}
