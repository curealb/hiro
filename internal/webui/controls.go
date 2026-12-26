package webui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/internal/codingagent/permissions"
)

var permissionModes = map[string]permissions.Mode{
	"readonly":  permissions.ModePlan,
	"ask":       permissions.ModeDefault,
	"workspace": permissions.ModeDefault, // browserUI.Prompt checks the edit path.
	"full":      permissions.ModeBypassPermissions,
}

func (a *app) setControl(s *coding.Session, key, value string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	switch key {
	case "mode":
		if value != "standard" && value != "plan" {
			return errors.New("未知会话模式")
		}
		a.Mode = value
	case "permission":
		if _, ok := permissionModes[value]; !ok || a.Mode == "plan" {
			return errors.New("当前模式下不支持该权限设置")
		}
		a.Permission = value
	}
	mode := permissionModes[a.Permission]
	if a.Mode == "plan" {
		mode = permissions.ModePlan
	}
	s.PermissionApprover().Engine.SetMode(mode)
	return nil
}

// This is an approval shortcut, not a filesystem sandbox. Require a local
// name, concrete directories and a regular, unaliased destination. Ambiguous
// paths go through the normal approval dialog.
func workspaceFile(cwd, path string) bool {
	rel, err := filepath.Rel(cwd, path)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return false
	}
	current := cwd
	for part := range strings.SplitSeq(rel, string(filepath.Separator)) {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if errors.Is(err, os.ErrNotExist) {
			return true
		}
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return false
		}
		if current == path {
			return info.Mode().IsRegular() && singleLink(path, info)
		}
		if !info.IsDir() {
			return false
		}
	}
	return false
}
