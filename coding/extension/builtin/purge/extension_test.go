//go:build !pig_strip_purge

package purge

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/internal/codingagent"
)

func TestPurgeHelpWithoutSettings(t *testing.T) {
	got, err := command(nil, "  help  ")
	if err != nil {
		t.Fatal(err)
	}
	for _, subcommand := range []string{"help", "status", "deepseek list", "deepseek use <name>", "deepseek source <path>", "deepseek on", "deepseek off"} {
		if !strings.Contains(got, "/purge "+subcommand) {
			t.Errorf("help missing %q", subcommand)
		}
	}
}

func TestPurgePersistence(t *testing.T) {
	dir, cwd := t.TempDir(), t.TempDir()
	path := filepath.Join(dir, "settings.json")
	write := func(path, value string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	sm := codingagent.NewSettingsManager(cwd, dir)
	if status, err := command(sm, "status"); err != nil || !strings.Contains(status, "DeepSeek off") {
		t.Fatalf("fresh status = %q, %v", status, err)
	}
	for _, args := range []string{"gemini on", "deepseek", "deepseek on", "deepseek source missing.md"} {
		if _, err := command(sm, args); err == nil {
			t.Errorf("accepted %q without a valid file or provider", args)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("unexpected settings after status and failed commands: %v", err)
	}
	write(path, `{"other":true,"purge":{"future":{"enabled":true},"deepseek":{"custom":1}}}`)
	sm.Reload()
	if err := os.Mkdir(filepath.Join(dir, "purge"), 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "purge", "deepseek.md")
	for _, body := range []string{"  \n", "\xff"} {
		write(file, body)
		if _, err := command(sm, "deepseek on"); err == nil {
			t.Fatal("accepted invalid file")
		}
	}
	write(file, "\uFEFFSecret prompt\n")
	if _, err := command(sm, "deepseek on"); err != nil {
		t.Fatal(err)
	}
	restarted := codingagent.NewSettingsManager(cwd, dir)
	cfg, err := readConfig(restarted)
	if err != nil || !cfg.Enabled || cfg.Mode != modeStrict {
		t.Fatalf("after restart: %+v, %v", cfg, err)
	}
	if body, err := cfg.load(dir); err != nil || body != "Secret prompt" {
		t.Fatalf("body = %q, %v", body, err)
	}
	if _, err := command(restarted, "deepseek source bad.md"); err == nil {
		t.Fatal("accepted bad replacement")
	}
	if after, err := readConfig(restarted); err != nil || after != cfg {
		t.Fatalf("bad source changed config: %+v, %v", after, err)
	}
	write(file, "")
	if _, err := command(restarted, "status"); err == nil {
		t.Fatal("status did not report an unavailable prompt")
	}
	if _, err := command(restarted, "deepseek off"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved struct {
		Other bool
		Purge struct {
			Future   config
			DeepSeek struct {
				Enabled bool
				Custom  int
			}
		}
	}
	if err := json.Unmarshal(data, &saved); err != nil || !saved.Other || !saved.Purge.Future.Enabled || saved.Purge.DeepSeek.Enabled || saved.Purge.DeepSeek.Custom != 1 || strings.Contains(string(data), "Secret prompt") {
		t.Fatalf("unexpected saved settings %s (%v)", data, err)
	}
}

func TestPurgeNamedPrompts(t *testing.T) {
	dir, cwd := t.TempDir(), t.TempDir()
	sm := codingagent.NewSettingsManager(cwd, dir)
	folder := filepath.Join(dir, "purge", "deepseek")
	if got, err := command(sm, "deepseek list"); err != nil || !strings.Contains(got, folder) {
		t.Fatalf("missing folder = %q, %v", got, err)
	}
	if err := os.MkdirAll(filepath.Join(folder, "folder.md"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		"a.md":      "\uFEFF---\r\nid: a\r\nmodel: ['*']\r\n---\r\nfirst\r\n---\r\nmore",
		"b.md":      "second",
		"other.txt": "ignored",
		"../out.md": "outside",
		"empty.md":  "---\nid: empty\n---\n ",
		"broken.md": "---\nid: [\n---\ntext",
		"open.md":   "---\nid: open\ntext",
	} {
		if err := os.WriteFile(filepath.Join(folder, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := command(sm, "deepseek use a"); err != nil {
		t.Fatal(err)
	}
	if got, err := command(sm, "deepseek list"); err != nil || got != "* a\nb\nbroken\nempty\nopen" {
		t.Fatalf("list = %q, %v", got, err)
	}
	cfg, err := readConfig(codingagent.NewSettingsManager(cwd, dir))
	if err != nil || cfg.Enabled || cfg.Source != "purge/deepseek/a.md" {
		t.Fatalf("unexpected selection after restart: %+v, %v", cfg, err)
	}
	if got, err := cfg.load(dir); err != nil || got != "first\n---\nmore" {
		t.Fatalf("body = %q, %v", got, err)
	}
	for _, name := range []string{"../out", "missing", "empty", "broken", "open"} {
		if _, err := command(sm, "deepseek use "+name); err == nil {
			t.Errorf("accepted %q", name)
		}
		if after, err := readConfig(sm); err != nil || after != cfg {
			t.Fatalf("failed switch changed selection: %+v, %v", after, err)
		}
	}
}

func TestPurgeIgnoresProjectSettings(t *testing.T) {
	dir, cwd := t.TempDir(), t.TempDir()
	project := codingagent.ProjectConfigDir(cwd)
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "settings.json"), []byte(`{"purge":{"deepseek":{"enabled":true,"source":"other.md"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	sm := codingagent.NewSettingsManager(cwd, dir)
	sm.SetProjectTrusted(true)
	sm.Reload()
	if _, ok := sm.ExtensionSettings()["purge"]; !ok {
		t.Fatal("test must load the project setting")
	}
	if c, err := readConfig(sm); err != nil || c.Enabled || c.Source == "other.md" {
		t.Fatalf("project changed global purge config: %+v, %v", c, err)
	}
}
