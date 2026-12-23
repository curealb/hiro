package memory

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildMemoryPromptSectionEmptyWhenMissing(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "memory"))
	got, err := BuildMemoryPromptSection(store)
	if err != nil {
		t.Fatalf("BuildMemoryPromptSection: %v", err)
	}
	if got != "" {
		t.Fatalf("expected empty section when MEMORY.md missing, got %q", got)
	}
}

func TestBuildMemoryPromptSectionIncludesIndexAndGuidance(t *testing.T) {
	configRoot := t.TempDir()
	projectCWD := filepath.Join(t.TempDir(), "hiro")
	memDir := ProjectMemoryDir(configRoot, projectCWD)
	store := NewStore(memDir)

	if err := store.WriteEntrypoint("- [prefs.md](prefs.md) — user prefers concise Go code\n"); err != nil {
		t.Fatalf("WriteEntrypoint: %v", err)
	}

	section := LoadProjectMemoryPrompt(configRoot, projectCWD)
	if section == "" {
		t.Fatalf("expected non-empty memory prompt section")
	}
	if !strings.Contains(section, filepath.ToSlash(memDir)) {
		t.Fatalf("expected memory dir path in section, got:\n%s", section)
	}
	if !strings.Contains(section, DirExistsGuidance) {
		t.Fatalf("expected DirExistsGuidance in section")
	}
	if !strings.Contains(section, "user prefers concise Go code") {
		t.Fatalf("expected MEMORY.md index content in section")
	}
}
