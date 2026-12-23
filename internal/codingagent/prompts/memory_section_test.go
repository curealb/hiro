package prompts

import (
	"strings"
	"testing"
)

func TestBuildSystemPromptSectionsMemorySection(t *testing.T) {
	withoutMem := BuildDefaultPrompt(Options{Cwd: "/tmp/proj"})
	if strings.Contains(withoutMem, "<memory>") {
		t.Fatalf("expected no <memory> section when MemoryPrompt is empty")
	}

	withMem := BuildDefaultPrompt(Options{
		Cwd:          "/tmp/proj",
		MemoryPrompt: "## MEMORY.md\n- [prefs.md](prefs.md) — Go style",
	})
	if !strings.Contains(withMem, "<memory>\n## MEMORY.md\n- [prefs.md](prefs.md) — Go style\n</memory>") {
		t.Fatalf("expected <memory> section in rendered system prompt, got:\n%s", withMem)
	}
}
