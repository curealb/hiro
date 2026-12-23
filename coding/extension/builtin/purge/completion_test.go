//go:build !pig_strip_purge

package purge

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Pi-in-Go/PiG/coding/extension"
	"github.com/Pi-in-Go/PiG/coding/extension/factoryload"
	"github.com/Pi-in-Go/PiG/internal/codingagent"
)

func TestPurgeArgumentCompletions(t *testing.T) {
	cwd, dir := t.TempDir(), t.TempDir()
	sm := codingagent.NewSettingsManager(cwd, dir)
	ext, err := factoryload.LoadExtensionFromFactory(Factory(sm), cwd, extension.CreateEventBus(), extension.CreateExtensionRuntime(), "builtin:purge")
	if err != nil {
		t.Fatal(err)
	}
	complete := ext.Commands["purge"].GetArgumentCompletions
	if complete == nil {
		t.Fatal("/purge has no argument completions")
	}
	check := func(prefix string, want ...string) {
		t.Helper()
		items, err := complete(prefix)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, item := range items {
			got = append(got, item.Value)
		}
		if !slices.Equal(got, want) {
			t.Errorf("complete(%q) = %q, want %q", prefix, got, want)
		}
	}
	check("", "deepseek ", "help", "status")
	check(" d", "deepseek ")
	check("h", "help")
	check("st", "status")
	check("deepseek ", "deepseek list", "deepseek use ", "deepseek source ", "deepseek on", "deepseek off")
	check("deepseek o", "deepseek on", "deepseek off")
	check("deepseek u", "deepseek use ")
	check("deepseek s", "deepseek source ")
	check("deepseek on")
	check("deepseek list ")
	check("gemini ")
	check("deepseek use ")
	folder := filepath.Join(dir, promptDir)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"code-re.md", "中文 示例.md", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(folder, name), []byte("body"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	check("deepseek use ", "deepseek use code-re", "deepseek use 中文 示例")
	check("deepseek use co", "deepseek use code-re")
	check("deepseek use 中文 ", "deepseek use 中文 示例")
	check("deepseek use ../")
	check("deepseek source pur", "deepseek source purge/")
	check("deepseek source purge/deepseek/中文 ", "deepseek source purge/deepseek/中文 示例.md")
	check("deepseek source nowhere/")
	check("deepseek source "+filepath.Join(folder, "no"), "deepseek source "+filepath.Join(folder, "notes.txt"))
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	check("deepseek source ~/purge/deepseek/co", "deepseek source ~/purge/deepseek/code-re.md")
	if err := os.Remove(filepath.Join(folder, "code-re.md")); err != nil {
		t.Fatal(err)
	}
	check("deepseek use co")
	if _, err := os.Stat(filepath.Join(dir, "settings.json")); !os.IsNotExist(err) {
		t.Fatalf("completion changed settings: %v", err)
	}
}
