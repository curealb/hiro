package webui

import (
	"context"
	"errors"

	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/internal/codingagent/permissions"
)

type sessionOwner struct{ cwd, path, id string }
type sessionControls struct {
	permission string
	plan       bool
}

// Dispose cancels a plan and notifies the UI. Capture the user's mode before
// that happens. Never retain a sandbox, an approver or a pending decision.
func (a *app) rememberControls() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.SessionID == "" || a.session.Path() == "" {
		return
	}
	key := sessionOwner{a.CWD, a.session.Path(), a.SessionID}
	if a.Permission == "ask" && a.Mode == "standard" {
		delete(a.controls, key)
		return
	}
	if a.controls == nil {
		a.controls = make(map[sessionOwner]sessionControls)
	}
	a.controls[key] = sessionControls{a.Permission, a.Mode == "plan"}
}

// The agent normally drains follow-ups inside its tool loop. Reclaim only
// unclaimed inputs so a new policy can be bound between idle runs. Preserve
// image tracking and the original identity used by withdrawal/message_start.
func (a *app) nextPermission(id, transcript, run, value string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if id != a.SessionID || transcript != a.TranscriptID || run != a.RunID ||
		a.Busy != "prompt" || a.stopping || a.runCtx == nil || a.runCtx.Err() != nil || a.Mode == "plan" {
		return errBusy
	}
	if value == a.Permission {
		value = ""
	}
	a.PendingPermission = value
	if value == "" {
		a.releaseFollowUps()
	} else {
		// Pull from the tail so a concurrent drain cannot take a later
		// message before an earlier one.
		for i := len(a.queued) - 1; i >= 0; i-- {
			q := &a.queued[i]
			if q.Mode == "followUp" && !q.Paused && !q.held {
				q.held = a.session.Agent().WithdrawQueuedUser(q.user)
			}
		}
	}
	a.signal()
	return nil
}

var permissionModes = map[string]permissions.Mode{
	"readonly":  permissions.ModePlan,
	"ask":       permissions.ModeDefault,
	"workspace": permissions.ModeDefault,
	"full":      permissions.ModeBypassPermissions,
}

func (a *app) setControl(ctx context.Context, s *coding.Session, key, value string) error {
	a.mu.Lock()
	mode, permission := a.Mode, a.Permission
	a.mu.Unlock()
	switch key {
	case "mode":
		if value != "standard" && value != "plan" {
			return errors.New("未知会话模式")
		}
		return s.SetCodingPlan(value == "plan")
	case "permission":
		if _, ok := permissionModes[value]; !ok || mode == "plan" {
			return errors.New("当前模式下不支持该权限设置")
		}
		permission = value
	}
	policy := permissionModes[permission]
	// startOperation serializes settings with prompts and session changes.
	// Keep the previous policy and label until the real sandbox probe passes.
	if err := s.SetBoundPermissions(ctx, policy, permission == "workspace", s.PermissionApprover().Prompter); err != nil {
		return err
	}
	a.mu.Lock()
	a.Mode, a.Permission = mode, permission
	a.mu.Unlock()
	return nil
}

func (u teamUI) PlanModeChanged(active bool) {
	a := u.ui.app
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.session != u.ui.session {
		return
	}
	a.Mode = "standard"
	if active {
		a.Mode = "plan"
	}
	a.signal()
}
