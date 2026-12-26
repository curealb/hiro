package webui

import (
	"context"
	"crypto/rand"
	"slices"

	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/coding/extension"
	"github.com/Pi-in-Go/PiG/internal/codingagent/permissions"
)

// Terminal-only extension methods keep their normal headless behavior.
type browserUI struct {
	extension.UIContext
	app     *app
	session *coding.Session
}

type dialog struct {
	CallID  string   `json:"callId,omitempty"`
	ID      string   `json:"id"`
	Kind    string   `json:"kind"`
	Title   string   `json:"title"`
	Message string   `json:"message,omitempty"`
	Options []string `json:"options,omitempty"`
	Prefill string   `json:"prefill,omitempty"`
	reply   chan answer
}

type answer struct {
	ID        string `json:"id"`
	Confirmed bool   `json:"confirmed"`
	Cancelled bool   `json:"cancelled"`
	Value     string `json:"value"`
}

// Multiple parallel calls may ask at once. Only the visible, oldest request
// can be answered, exactly once, including across tab refreshes.
func (a *app) respond(r answer) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if d := a.loginPrompt; d != nil && d.ID == r.ID {
		a.loginPrompt = nil
		d.reply <- r
		return true
	}
	if len(a.pending) == 0 || a.pending[0].ID != r.ID {
		return false
	}
	d := a.pending[0]
	if d.Kind == "select" && !r.Cancelled && !slices.Contains(d.Options, r.Value) {
		return false
	}
	a.pending = slices.Delete(a.pending, 0, 1)
	d.reply <- r
	a.signal()
	return true
}

func (a *app) cancelDialogs() {
	for _, d := range a.pending {
		d.reply <- answer{Cancelled: true}
	}
	if len(a.pending) > 0 {
		a.pending = nil
		a.signal()
	}
}

func (ui *browserUI) ask(ctx context.Context, d dialog, opts extension.ExtensionUIDialogOptions) (answer, error) {
	a := ui.app
	if opts.Timeout != nil && *opts.Timeout != 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, extension.NodeTimerDelay(*opts.Timeout))
		defer cancel()
	}
	d.ID, d.reply = rand.Text(), make(chan answer, 1)
	a.mu.Lock()
	if ctx.Err() != nil || a.ctx.Err() != nil || a.session != ui.session {
		a.mu.Unlock()
		return answer{}, context.Canceled
	}
	a.pending = append(a.pending, &d)
	a.signal()
	a.mu.Unlock()
	extension.CallInitiated(ctx)
	select {
	case r := <-d.reply:
		if !r.Cancelled && ctx.Err() == nil && a.ctx.Err() == nil {
			return r, nil
		}
	case <-ctx.Done():
	case <-a.ctx.Done():
	}
	a.mu.Lock()
	if i := slices.Index(a.pending, &d); i >= 0 {
		a.pending = slices.Delete(a.pending, i, i+1)
		a.signal()
	}
	a.mu.Unlock()
	return answer{}, context.Canceled
}

func (ui *browserUI) Prompt(ctx context.Context, req permissions.Request, decision permissions.Decision) (permissions.PromptResult, error) {
	if req.BuiltinEditPath != "" && decision.Source == "default" {
		a := ui.app
		a.mu.Lock()
		allowed := ui.session == a.session && a.Mode == "standard" && a.Permission == "workspace"
		cwd := a.CWD
		a.mu.Unlock()
		if allowed && workspaceFile(cwd, req.BuiltinEditPath) {
			return permissions.PromptResult{Choice: permissions.ChoiceAllowOnce}, nil
		}
	}
	r, err := ui.ask(ctx, dialog{Kind: "permission", CallID: req.ToolCallID, Title: req.ToolName, Message: req.Subject}, extension.ExtensionUIDialogOptions{})
	choice := permissions.ChoiceDeny
	if err == nil && r.Confirmed {
		choice = permissions.ChoiceAllowOnce
	}
	return permissions.PromptResult{Choice: choice}, err
}

func (ui *browserUI) ReportsDialogInitiation() bool { return true }

func (ui *browserUI) Confirm(ctx context.Context, title, message string, opts extension.ExtensionUIDialogOptions) (bool, error) {
	r, err := ui.ask(ctx, dialog{Kind: "confirm", Title: title, Message: message}, opts)
	return r.Confirmed, err
}

func (ui *browserUI) Input(ctx context.Context, title, placeholder string, opts extension.ExtensionUIDialogOptions) (string, error) {
	r, err := ui.ask(ctx, dialog{Kind: "input", Title: title, Message: placeholder}, opts)
	return r.Value, err
}

func (ui *browserUI) Select(ctx context.Context, title string, options []string, opts extension.ExtensionUIDialogOptions) (string, error) {
	r, err := ui.ask(ctx, dialog{Kind: "select", Title: title, Options: slices.Clone(options)}, opts)
	return r.Value, err
}

func (ui *browserUI) Editor(ctx context.Context, title, prefill string) (string, error) {
	r, err := ui.ask(ctx, dialog{Kind: "editor", Title: title, Prefill: prefill}, extension.ExtensionUIDialogOptions{})
	return r.Value, err
}

func (ui *browserUI) Notify(text, kind string) {
	a := ui.app
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.session != ui.session {
		return
	}
	if kind == "error" {
		a.Error = text
	} else {
		a.Notice, a.NoticeKind = text, kind
	}
	a.signal()
}
