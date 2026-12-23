package memory

import (
	"fmt"
	"path/filepath"
	"strings"
)

// DirExistsGuidance mirrors Claude Code's DIR_EXISTS_GUIDANCE in src/memdir/memdir.ts
// so the model does not spend turns checking or creating the memory directory.
const DirExistsGuidance = "This directory already exists — write to it directly with the write tool (do not run mkdir or check for its existence)."

// BuildMemoryPromptSection formats the project's MEMORY.md index and usage instructions
// for injection into the system prompt. Returns ("", nil) when MEMORY.md does not exist
// or is empty, so sessions without project memory pay zero prompt overhead.
func BuildMemoryPromptSection(store *Store) (string, error) {
	if store == nil {
		return "", nil
	}
	ep, ok, err := store.ReadEntrypoint()
	if err != nil || !ok || strings.TrimSpace(ep.Content) == "" {
		return "", err
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Persistent auto-memory directory for this project: `%s`\n", filepath.ToSlash(store.Dir))
	b.WriteString(DirExistsGuidance)
	b.WriteString("\n\n")
	b.WriteString("How to use project memory:\n")
	b.WriteString("- `MEMORY.md` below is a concise index (limit: 200 lines / 25 KB). Keep each entry to one line pointing to a topic `.md` file.\n")
	b.WriteString("- Read topic files on demand with the `read` tool when a task touches that area.\n")
	b.WriteString("- Save durable user preferences, recurring feedback, or key project facts into topic files and update `MEMORY.md`.\n\n")
	b.WriteString("## MEMORY.md\n\n")
	b.WriteString(ep.Content)
	return b.String(), nil
}

// LoadProjectMemoryPrompt resolves the per-project memory directory under configRoot
// and returns the formatted <memory> prompt body, or "" when no MEMORY.md exists.
func LoadProjectMemoryPrompt(configRoot, projectCWD string) string {
	if strings.TrimSpace(configRoot) == "" || strings.TrimSpace(projectCWD) == "" {
		return ""
	}
	store := NewStore(ProjectMemoryDir(configRoot, projectCWD))
	section, err := BuildMemoryPromptSection(store)
	if err != nil {
		return ""
	}
	return section
}
