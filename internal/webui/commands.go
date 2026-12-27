package webui

import (
	"net/http"
	"slices"
	"strings"
	"unicode"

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
