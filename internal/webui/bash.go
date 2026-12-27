package webui

import (
	"context"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/internal/codingagent/tools"
	"github.com/Pi-in-Go/PiG/internal/jsstring"
)

// Only the raw editor text can select user Bash. Never run an attachment,
// reference expansion, or plan reminder as part of the command.
func (a *app) dispatchBash(w http.ResponseWriter, r *http.Request, in promptInput) bool {
	line := jsstring.Trim(in.Message)
	if !strings.HasPrefix(line, "!") {
		return false
	}
	exclude := strings.HasPrefix(line, "!!")
	command := jsstring.Trim(strings.TrimPrefix(line[1:], "!"))
	if command == "" {
		return false
	}
	if len(in.Attachments)+len(in.References) != 0 || strings.ContainsRune(command, 0) {
		http.Error(w, "Bash 命令不能包含附件、引用或空字符", http.StatusBadRequest)
		return true
	}
	id := r.Header.Get("X-Hiro-Session")
	if id == "" {
		accepted(w, errBusy)
		return true
	}
	accepted(w, a.startRequest(r, "bash", func(ctx context.Context, s *coding.Session) error {
		a.mu.Lock()
		// A delayed submission must not inherit another tab's elevation
		// from approval or sandbox mode to unrestricted host execution.
		if (in.ShellPermission != "" && in.ShellPermission != a.Permission) ||
			(in.ShellPermission == "" && (a.Permission == "workspace" || a.Permission == "full")) {
			a.mu.Unlock()
			return errBusy
		}
		run := a.RunID
		row := &message{Role: agent.RoleBashExecution, Text: command, ExcludeFromContext: exclude}
		a.bash = row
		a.signal()
		a.mu.Unlock()
		result, err := s.ExecuteBoundBash(ctx, run, command, exclude, func(delta string) {
			a.mu.Lock()
			defer a.mu.Unlock()
			if a.bash != row || a.session != s {
				return
			}
			row.Output += delta
			if n := len(row.Output) - tools.DefaultMaxBytesUpstream; n > 0 {
				for !utf8.RuneStart(row.Output[n]) {
					n++
				}
				row.Output, row.Truncated = row.Output[n:], true
			}
			a.signal()
		})
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.bash != row || a.session != s {
			return err
		}
		a.bash = nil
		if err == nil {
			row.Output, row.ExitCode = result.Output, result.ExitCode
			row.Aborted, row.Truncated = result.Cancelled, result.Truncated
			a.history = append(a.history, *row)
			a.Modified = time.Now().UnixMilli()
		}
		a.signal()
		return err
	}))
	return true
}
