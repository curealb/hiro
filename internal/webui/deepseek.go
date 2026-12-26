package webui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/coding/extension"
)

// A replacement extension with the same command name must never receive a
// settings action. Builds without the native extension have no prompt tab.
func nativePurge(s *coding.Session) (extension.ResolvedCommand, bool) {
	runner := s.ExtensionRunner()
	if runner == nil {
		return extension.ResolvedCommand{}, false
	}
	cmd, ok := runner.Command("purge")
	return cmd, ok && cmd.SourceInfo.Path == "builtin:purge" && cmd.GetArgumentCompletions != nil
}

type promptOptions struct {
	Enabled   bool     `json:"enabled"`
	Source    string   `json:"source"`
	Selected  string   `json:"selected"`
	Templates []string `json:"templates"`
	Directory string   `json:"directory"`
}

func (a *app) deepSeekOptions(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	s := a.session
	a.mu.Unlock()
	cmd, native := nativePurge(s)
	// The settings getter is compiled out under pig_strip_purge.
	sm := s.SettingsManager()
	settings, available := any(sm).(interface{ GlobalPurgeSettings() json.RawMessage })
	if !native || !available {
		writeJSON(w, nil)
		return
	}

	var saved struct {
		DeepSeek struct {
			Enabled bool   `json:"enabled"`
			Source  string `json:"source"`
		} `json:"deepseek"`
	}
	if raw := settings.GlobalPurgeSettings(); len(raw) != 0 && json.Unmarshal(raw, &saved) != nil {
		http.Error(w, "无法读取 DeepSeek 提示词配置", http.StatusBadRequest)
		return
	}
	// Completion lists file names only. Never read prompt bodies for the UI.
	items, err := cmd.GetArgumentCompletions("deepseek use ")
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	options := promptOptions{
		Enabled: saved.DeepSeek.Enabled, Source: saved.DeepSeek.Source,
		Directory: filepath.Join(sm.AgentDir(), "purge", "deepseek"), Templates: []string{},
	}
	current := options.Source
	if !filepath.IsAbs(current) {
		current = filepath.Join(sm.AgentDir(), current)
	}
	for _, item := range items {
		options.Templates = append(options.Templates, item.Label)
		if current == filepath.Join(options.Directory, item.Label+".md") {
			options.Selected = item.Label
		}
	}
	writeJSON(w, options)
}

func changeDeepSeek(ctx context.Context, s *coding.Session, key, value string) error {
	if _, ok := nativePurge(s); !ok {
		return errors.New("未加载内置的 DeepSeek 提示词扩展")
	}
	var args string
	switch {
	case key == "deepSeekEnabled" && value == "true":
		args = "deepseek on"
	case key == "deepSeekEnabled" && value == "false":
		args = "deepseek off"
	case key == "deepSeekTemplate" && strings.TrimSpace(value) != "":
		args = "deepseek use " + value
	default:
		return errors.New("无效的 DeepSeek 提示词设置")
	}
	// The native command enforces the catalog, validates Markdown and persists
	// through the same global writer as the terminal. Never send a model turn.
	if !s.ExtensionRunner().ExecuteCommand(ctx, "purge", args) {
		return errors.New("未找到内置提示词指令")
	}
	return s.SettingsManager().Flush()
}
