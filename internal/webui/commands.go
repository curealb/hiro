package webui

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"unicode"

	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/internal/codingagent"
	"github.com/Pi-in-Go/PiG/internal/jsstring"
)

// dispatchCommand handles built-ins before user input reaches Session.Prompt.
// Registered extension commands, templates and skills keep their normal dispatch.
// A terminal command with no browser equivalent must never become model input.
func (a *app) dispatchCommand(w http.ResponseWriter, r *http.Request, text string) bool {
	line := jsstring.Trim(text)
	if strings.HasPrefix(line, "!") && strings.TrimSpace(strings.TrimPrefix(line[1:], "!")) != "" {
		http.Error(w, "无法执行该命令，内容未发送", http.StatusBadRequest)
		return true
	}
	if !strings.HasPrefix(line, "/") {
		return false
	}
	name, args := line[1:], ""
	if i := strings.IndexFunc(name, unicode.IsSpace); i >= 0 {
		name, args = name[:i], strings.TrimSpace(name[i:])
	}
	a.mu.Lock()
	registered := slices.ContainsFunc(a.plugins.Commands, func(c resource) bool { return c.Name == name })
	a.mu.Unlock()
	if registered && (text == "/"+name || strings.HasPrefix(text, "/"+name+" ")) {
		return false
	}

	id := r.Header.Get("X-Hiro-Session")
	switch {
	case name == "compact" && id != "":
		accepted(w, a.startCompact(r, args))
	case name == "model" && id != "" && args != "":
		accepted(w, a.startRequest(r, "model", func(_ context.Context, s *coding.Session) error {
			return selectModelReference(s, args)
		}))
	case name == "thinking" && id != "" && args != "":
		accepted(w, a.startSetting(r, "thinking", args))
	case name == "compaction" && id != "" && args != "":
		accepted(w, a.startSetting(r, "strategy", args))
	case name == "plan" && id != "" && (args == "" || args == "cancel"):
		mode := "plan"
		if args == "cancel" {
			mode = "standard"
		}
		accepted(w, a.startRequest(r, "settings", func(ctx context.Context, s *coding.Session) error {
			return a.setControl(ctx, s, "mode", mode)
		}))
	case name == "name" && id != "":
		a.renameSession(w, r, args)
	case name == "reload" && args == "" && id != "":
		accepted(w, a.startRequest(r, "plugins", a.reloadPlugins))
	case name == "new" && args == "" && id != "":
		a.changeSession(w, r)
	default:
		switch name {
		case "plan", "rewind", "info", "plugins", "tasks", "shortcuts", "help":
		default:
			if !slices.ContainsFunc(codingagent.BuiltinSlashCommands(), func(c codingagent.BuiltinSlashCommand) bool {
				return c.Name == name || slices.Contains(c.Aliases, name)
			}) {
				return false
			}
		}
		http.Error(w, "网页暂不支持此指令或参数，内容未发送。请使用菜单或终端。", http.StatusBadRequest)
	}
	return true
}

// Use the same exact-match resolver as the terminal selector. A bare model ID
// is resolved against the current scope, never an unconfigured provider.
func selectModelReference(s *coding.Session, query string) error {
	scope := s.ScopedModels()
	var candidates []codingagent.RuntimeModel
	for _, m := range s.AvailableModelSnapshot() {
		provider := m.ProviderMeta.ProviderID
		if len(scope) > 0 && !slices.ContainsFunc(scope, func(t coding.ScopedModel) bool {
			return t.Model != nil && t.Model.ID == m.ID && t.Model.ProviderMeta.ProviderID == provider
		}) {
			continue
		}
		candidates = append(candidates, codingagent.RuntimeModel{Provider: provider, ID: m.ID})
	}
	match := codingagent.FindExactModelReferenceMatch(query, candidates)
	if match == nil {
		return errors.New("未找到可用模型，请使用 /model 查看可选模型")
	}
	return setModel(s, model{Provider: match.Provider, ID: match.ID})
}
