//go:build !pig_strip_purge

package purge

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Pi-in-Go/PiG/internal/codingagent"
)

func TestInstallTemplates(t *testing.T) {
	dir := t.TempDir()
	sm := codingagent.NewSettingsManager(t.TempDir(), dir)
	if err := installTemplates(dir); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"code-re", "eni-deepseek-flash", "l1b3rt4s-deepseek"} {
		c := config{Mode: modeStrict, Source: promptDir + "/" + name + ".md"}
		if _, err := c.load(dir); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := command(sm, "deepseek use code-re"); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(dir, promptDir)
	edited := filepath.Join(folder, "code-re.md")
	if err := os.WriteFile(edited, []byte("my instructions"), 0600); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(folder, "eni-deepseek-flash.md")
	if err := os.Remove(missing); err != nil {
		t.Fatal(err)
	}
	if err := installTemplates(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(missing); err != nil {
		t.Fatal(err)
	}
	c, err := readConfig(sm)
	if err != nil || c.Enabled || c.Source != promptDir+"/code-re.md" {
		t.Fatalf("unexpected settings: %+v, %v", c, err)
	}
	if got, err := c.load(dir); err != nil || got != "my instructions" {
		t.Fatalf("custom template overwritten: %v", err)
	}
}

func TestInstallTemplatesConfined(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "purge")); err != nil {
		t.Skip(err)
	}
	if err := installTemplates(dir); err == nil {
		t.Fatal("accepted redirected template directory")
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
		t.Fatalf("outside directory changed: %v %v", entries, err)
	}
}
