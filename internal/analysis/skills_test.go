package analysis

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAnalysisSkills(t *testing.T) {
	t.Run("builtins travel without the repository", func(t *testing.T) {
		t.Chdir(t.TempDir())
		c := SkillCatalog{}
		cfg := DefaultConfig().Skills
		items, err := c.List(cfg.Sources)
		if err != nil || len(items) != len(cfg.Enabled) {
			t.Fatalf("builtins: %v, %v", items, err)
		}
		for _, item := range items {
			body, err := c.Load(cfg, item.ID)
			if err != nil || !strings.HasPrefix(body, "# ") || item.Description == "" {
				t.Errorf("%s: invalid body or metadata: %v", item.ID, err)
			}
		}
	})

	write := func(t *testing.T, root, name, content string) string {
		t.Helper()
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "SKILL.md")
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	const meta = "---\r\nname: other\r\ndescription: |\r\n  Sample skill\r\n---\r\n"
	t.Run("local loads are explicit and read fresh content", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
		t.Setenv("CODEX_HOME", "")
		c := SkillCatalog{AgentDir: t.TempDir(), ProjectDir: t.TempDir()}
		codex := filepath.Join(home, ".codex", "skills")
		write(t, codex, "review", meta+"\xff") // Body validation belongs to invocation.
		write(t, filepath.Join(home, ".agents", "skills"), "review", meta+"agents")
		write(t, filepath.Join(c.AgentDir, "skills"), "review", meta+"hiro")
		write(t, filepath.Join(c.ProjectDir, ".agents", "skills"), "review", meta+"project")
		sources := []string{"codex", "agents", "hiro", "project"}
		items, err := c.List(sources)
		if err != nil || len(items) != len(sources) {
			t.Fatalf("local list: %v, %v", items, err)
		}
		for i, source := range sources {
			if want := (SkillInfo{ID: source + ":review", Description: "Sample skill"}); items[i] != want {
				t.Errorf("entry = %+v, want %+v", items[i], want)
			}
		}
		cfg := SkillConfig{Sources: sources, Enabled: []string{"codex:review"}}
		if _, err := c.Load(cfg, "codex:review"); err == nil {
			t.Fatal("accepted invalid UTF-8 body")
		}
		const body = "Keep $ARGUMENTS and !`command` literal."
		write(t, codex, "review", meta+body)
		if got, err := c.Load(cfg, "codex:review"); err != nil || got != body {
			t.Fatalf("fresh load: %q, %v", got, err)
		}
		if _, err := c.Load(cfg, "project:review"); err == nil {
			t.Fatal("accepted disabled ID from a selected source")
		}
		cfg.Sources = []string{"project"}
		if _, err := c.Load(cfg, "codex:review"); err == nil {
			t.Fatal("accepted ID from a disabled source")
		}
	})

	t.Run("untrusted names headers and sizes", func(t *testing.T) {
		c := SkillCatalog{}
		home := t.TempDir()
		t.Setenv("CODEX_HOME", home)
		root := filepath.Join(home, "skills")
		write(t, root, "ok", meta+"local")
		write(t, root, "missing", "---\nname: missing\n---\nBody")
		write(t, root, "huge", meta+strings.Repeat("b", maxSkillBytes))
		write(t, root, "long-header", "---\ndescription: test\nextra: "+strings.Repeat("x", maxSkillHeader)+"\n---\nBody")
		write(t, home, "outside", meta+"outside")
		cfg := SkillConfig{Sources: []string{"codex"}}
		items, err := c.List(cfg.Sources)
		if err != nil || !slices.Equal(items, []SkillInfo{{ID: "codex:ok", Description: "Sample skill"}}) {
			t.Fatalf("filtered list: %+v, %v", items, err)
		}
		for _, name := range []string{"../outside", `..\outside`, "ok/../ok", "ok:alias", "missing", "huge", "long-header"} {
			id := "codex:" + name
			cfg.Enabled = []string{id}
			if _, err := c.Load(cfg, id); err == nil {
				t.Errorf("accepted %q", id)
			}
		}
		if _, err := c.List([]string{home}); err == nil {
			t.Fatal("accepted an arbitrary source path")
		}
	})

	t.Run("symlinked entries are inaccessible", func(t *testing.T) {
		c := SkillCatalog{ProjectDir: t.TempDir()}
		root := filepath.Join(c.ProjectDir, ".agents", "skills")
		file := write(t, root, "ok", meta+"body")
		if err := os.Mkdir(filepath.Join(root, "file-link"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("ok", filepath.Join(root, "dir-link")); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		if err := os.Symlink(filepath.Join("..", "ok", filepath.Base(file)), filepath.Join(root, "file-link", "SKILL.md")); err != nil {
			t.Fatal(err)
		}
		cfg := SkillConfig{Sources: []string{"project"}, Enabled: []string{"project:dir-link", "project:file-link"}}
		if got, err := c.List(cfg.Sources); err != nil || len(got) != 1 || got[0].ID != "project:ok" {
			t.Fatalf("symlink list: %+v, %v", got, err)
		}
		for _, id := range cfg.Enabled {
			if _, err := c.Load(cfg, id); err == nil {
				t.Errorf("followed link %q", id)
			}
		}
	})
}
