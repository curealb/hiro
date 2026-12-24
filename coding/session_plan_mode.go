package coding

import (
	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/internal/codingagent/permissions"
	"github.com/Pi-in-Go/PiG/internal/codingagent/planmode"
	"github.com/Pi-in-Go/PiG/internal/codingagent/tools"
)

// EnablePlanMode initializes the Session's Plan Mode controller and returns it
// along with the built-in enter_plan_mode and exit_plan_mode tools.
// If permissions have not been enabled yet, a default permissions.Engine is
// automatically installed on BeforeToolCallHook so ModePlan hard-blocks edits.
func (s *Session) EnablePlanMode(approver planmode.PlanApprover) (*planmode.Controller, []agent.AgentTool) {
	permApprover := s.PermissionApprover()
	if permApprover == nil {
		permApprover = s.EnablePermissions(permissions.Policy{Mode: permissions.ModeDefault}, nil)
	}

	var agentDir, sessionID string
	if s.services != nil {
		agentDir = s.services.AgentDir()
	}
	if in := s.inner.Load(); in != nil {
		sessionID = in.ID()
	}
	planFile := planmode.PlanFilePath(agentDir, sessionID)

	ctrl := planmode.NewController(permApprover.Engine, planFile, approver)
	s.compactMu.Lock()
	s.planMode = ctrl
	s.compactMu.Unlock()

	planTools := []agent.AgentTool{
		tools.NewEnterPlanModeTool(ctrl),
		tools.NewExitPlanModeTool(ctrl),
	}
	return ctrl, planTools
}

// PlanModeController returns the Session's active Plan Mode controller, or nil.
func (s *Session) PlanModeController() *planmode.Controller {
	s.compactMu.Lock()
	defer s.compactMu.Unlock()
	return s.planMode
}
