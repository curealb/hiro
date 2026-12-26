package webui

import (
	"context"
	"errors"

	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/internal/codingagent/permissions"
)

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
