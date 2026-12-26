package coding

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/internal/analysis/runner"
	"github.com/Pi-in-Go/PiG/internal/codingagent"
	"github.com/Pi-in-Go/PiG/internal/codingagent/permissions"
	"github.com/Pi-in-Go/PiG/internal/codingagent/planmode"
	"github.com/Pi-in-Go/PiG/internal/codingagent/tools"
)

// A controller belongs to one planning cycle and the permission engine in
// force at entry. Do not carry approval across model tools or session changes.
type codingPlan struct {
	mu         sync.Mutex
	ui         runner.UI
	controller *planmode.Controller
	policy     *boundToolPolicy
	generation uint64
	mutations  int
}

// Admission and entering plan mode are mutually exclusive. Do not hold mu
// while waiting for a user, a subprocess, or a nested tool call.
func (p *codingPlan) beginMutation(bound bool, generation uint64) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.controller != nil && p.controller.Status().Active {
		return errors.New("tool blocked in plan mode")
	}
	if bound && generation != p.generation {
		return errors.New("plan changed during tool approval, request authorization again")
	}
	p.mutations++
	return nil
}

func (p *codingPlan) endMutation() {
	p.mu.Lock()
	p.mutations--
	p.mu.Unlock()
}

func (p *codingPlan) notify(active bool) {
	if ui, ok := p.ui.(interface{ PlanModeChanged(bool) }); ok {
		ui.PlanModeChanged(active)
	}
}

func (p *codingPlan) current() (*planmode.Controller, *boundToolPolicy) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.controller == nil || !p.controller.Status().Active {
		return nil, nil
	}
	return p.controller, p.policy
}

func (s *Session) CodingPlanActive() bool {
	if c := s.codingTools.Load(); c != nil {
		ctrl, _ := c.plan.current()
		return ctrl != nil
	}
	return false
}

// The ordinary CLI has no per-call approval engine by default. Supply a
// read-only binding only while planning. Web keeps its actual sandbox.
func (s *Session) executionPolicy() *boundToolPolicy {
	if p := s.boundPermissions.Load(); p != nil {
		return p
	}
	if c := s.codingTools.Load(); c != nil {
		_, p := c.plan.current()
		return p
	}
	return nil
}

func (c *codingTools) enterPlan(ctx context.Context, s *Session) (agent.AgentToolResult, error) {
	if s.codingTools.Load() != c {
		return agent.AgentToolResult{}, errors.New("plan mode: stale session tools")
	}
	s.toolRegistryMu.RLock()
	active := s.ActiveToolNames()
	search, ok := s.toolRegistry.entry("tool_search")
	discoverable := ok && c.search != nil && search.tool == c.search && slices.Contains(active, "tool_search")
	for _, name := range []string{"enter_plan_mode", "exit_plan_mode"} {
		entry, ok := s.toolRegistry.entry(name)
		action, managed := entry.tool.(*codingPlanAction)
		if !ok || !managed || action.owner != c || !slices.Contains(active, name) && !discoverable {
			s.toolRegistryMu.RUnlock()
			return agent.AgentToolResult{}, errors.New("请先在编程工具中启用进入计划和提交审批两个工具")
		}
	}
	s.toolRegistryMu.RUnlock()
	p := &c.plan
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.controller != nil && p.controller.Status().Active {
		return tools.NewEnterPlanModeTool(p.controller).Execute(ctx, "", nil, nil)
	}
	if p.mutations != 0 {
		return agent.AgentToolResult{}, errors.New("wait for running modifications to finish before entering plan mode")
	}
	approver := s.PermissionApprover()
	if approver == nil {
		approver = permissions.NewApprover(permissions.NewEngine(permissions.Policy{Mode: permissions.ModeDefault}), nil)
	}
	id := s.ID()
	ctrl := planmode.NewManagedController(approver.Engine, planmode.PlanFilePath(s.services.AgentDir(), id),
		planmode.PlanApproverFunc(func(ctx context.Context, path, text string) (planmode.ExitDecision, error) {
			ok, err := p.ui.Confirm(codingagent.WithPlanReview(ctx), "批准计划并恢复原权限？", text+"\n\n计划文件 "+path)
			if s.ID() != id || s.codingTools.Load() != c {
				return planmode.ExitDecision{}, errors.New("plan mode: session changed")
			}
			return planmode.ExitDecision{Approved: ok}, err
		}))
	result, err := tools.NewEnterPlanModeTool(ctrl).Execute(ctx, "", nil, nil)
	if err != nil {
		return result, err
	}
	p.controller = ctrl
	p.generation++
	p.policy = &boundToolPolicy{approver: approver}
	return result, nil
}

func (s *Session) cancelCodingPlan() {
	if c := s.codingTools.Load(); c != nil {
		if ctrl, _ := c.plan.current(); ctrl != nil {
			ctrl.Cancel()
			c.plan.notify(false)
		}
	}
}

// SetCodingPlan is a human action. Leaving manually abandons the pending
// draft, never supplies a positive approval or starts an implementation.
func (s *Session) SetCodingPlan(active bool) error {
	if !s.IsIdle() {
		return errors.New("plan mode: session busy")
	}
	if !active {
		s.cancelCodingPlan()
		return nil
	}
	c := s.codingTools.Load()
	if c == nil {
		return errors.New("plan mode: coding tools unavailable")
	}
	if _, err := c.enterPlan(context.Background(), s); err != nil {
		return err
	}
	c.plan.notify(true)
	return nil
}

type codingPlanAction struct {
	agent.AgentTool
	s     *Session
	owner *codingTools
	log   *codingagent.Session // bound per handle, including same-ID replacements
}

func codingPlanActions(s *Session, c *codingTools) []agent.AgentTool {
	schema := planmode.NewManagedController(nil, "", nil)
	return []agent.AgentTool{
		&codingPlanAction{AgentTool: tools.NewEnterPlanModeTool(schema), s: s, owner: c},
		&codingPlanAction{AgentTool: tools.NewExitPlanModeTool(schema), s: s, owner: c},
	}
}

func (t *codingPlanAction) Execute(ctx context.Context, id string, args json.RawMessage, update agent.ToolUpdateCallback) (agent.AgentToolResult, error) {
	if err := ctx.Err(); err != nil {
		return agent.AgentToolResult{}, err
	}
	if t.s.codingTools.Load() != t.owner || t.s.Inner() != t.log {
		return agent.AgentToolResult{}, errors.New("plan mode: stale tools")
	}
	p := &t.owner.plan
	defer func() { p.notify(t.s.CodingPlanActive()) }()
	if t.Name() == "enter_plan_mode" {
		return t.owner.enterPlan(ctx, t.s)
	}
	ctrl, _ := p.current()
	if ctrl == nil || t.s.Inner() != t.log {
		return agent.AgentToolResult{}, fmt.Errorf("%s requires an active plan", t.Name())
	}
	return tools.NewExitPlanModeTool(ctrl).Execute(ctx, id, args, update)
}
