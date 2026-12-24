// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/internal/codingagent/permissions"
	"github.com/Pi-in-Go/PiG/internal/codingagent/planmode"
	"github.com/Pi-in-Go/PiG/internal/codingagent/sandbox"
	"github.com/Pi-in-Go/PiG/internal/codingagent/subagent"
	"github.com/Pi-in-Go/PiG/internal/codingagent/tools"
)

type mechanismMetrics struct {
	Decisions   []coding.ToolDecision `json:"decisions"`
	Plans       []bool                `json:"plans_approved"`
	Bash        int                   `json:"sandbox_spawns"`
	ProxyBlocks int                   `json:"proxy_blocks"`
	Checkpoints int                   `json:"edit_checkpoints"`
	Background  []subagent.TaskStatus `json:"background_tasks"`
}

type fullProfile struct {
	mu               sync.Mutex
	metrics          mechanismMetrics
	approvals, plans []string
	config           sandbox.Config
	manager          *sandbox.Manager
	bash             *tools.BashTool
	child            *tools.SubagentTool
	enter            *tools.EnterPlanModeTool
	exit             *tools.ExitPlanModeTool
}

func script(raw string, allowed ...string) ([]string, error) {
	if raw == "" {
		return nil, nil
	}
	steps := strings.Split(raw, ",")
	for _, step := range steps {
		if !slices.Contains(allowed, step) {
			return nil, fmt.Errorf("invalid approval %q (want one of %v)", step, allowed)
		}
	}
	return steps, nil
}

// An omitted script models a cooperative reviewer. A supplied script never
// grants additional approvals once the specified decisions are exhausted.
func nextDecision(steps *[]string, fallback string) string {
	if *steps == nil {
		return fallback
	}
	if len(*steps) == 0 {
		return "deny"
	}
	result := (*steps)[0]
	*steps = (*steps)[1:]
	return result
}

func (f *fullProfile) Prompt(_ context.Context, _ permissions.Request, _ permissions.Decision) (permissions.PromptResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	choice := nextDecision(&f.approvals, "allow_once")
	if choice == "cancel" {
		return permissions.PromptResult{}, context.Canceled
	}
	return permissions.PromptResult{Choice: permissions.ApprovalChoice(choice)}, nil
}

func (f *fullProfile) ApprovePlan(_ context.Context, _, content string) (planmode.ExitDecision, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	approved := nextDecision(&f.plans, "approve") == "approve" && strings.TrimSpace(content) != ""
	f.metrics.Plans = append(f.metrics.Plans, approved)
	if !approved {
		return planmode.ExitDecision{Feedback: "Revise the plan before proceeding."}, nil
	}
	return planmode.ExitDecision{Approved: true}, nil
}

var fullTools = []string{"read", "bash", "edit", "write", "subagent", "enter_plan_mode", "exit_plan_mode"}

// Register the tools before NewSession builds its initial transcript. Bind the
// same instances to the finished Session before the first provider request.
func prepareFull(ctx context.Context, services *coding.AgentSessionServices, settings *coding.SessionOptions, opts options) (*fullProfile, error) {
	approvals, err := script(opts.toolApprovals, "allow_once", "allow_session", "deny", "cancel")
	if err != nil {
		return nil, err
	}
	plans, err := script(opts.planApprovals, "approve", "reject")
	if err != nil {
		return nil, err
	}
	cfg := sandbox.DefaultConfig(services.CWD())
	if opts.proxyDomains != "" {
		cfg.AllowedDomains = strings.Split(opts.proxyDomains, ",")
		for _, domain := range cfg.AllowedDomains {
			if strings.TrimSpace(domain) == "" {
				return nil, errors.New("empty proxy domain")
			}
		}
		cfg.AllowNetwork = true
	}
	args, err := sandbox.BuildBwrapArgs(cfg, "true", nil)
	if err != nil {
		return nil, err
	}
	probe, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(probe, cfg.BwrapPath, args...).CombinedOutput(); err != nil {
		return nil, fmt.Errorf("full requires working bwrap: %w: %s", err, out)
	}
	reg, _ := subagent.LoadRegistry(services.AgentDir(), services.CWD())
	f := &fullProfile{
		config: cfg, approvals: approvals, plans: plans,
		bash:  &tools.BashTool{CWD: services.CWD(), Settings: services.SettingsManager()},
		child: tools.NewSubagentTool(reg, nil),
		enter: tools.NewEnterPlanModeTool(nil),
		exit:  tools.NewExitPlanModeTool(nil),
	}
	settings.Tools = []agent.AgentTool{f.bash, f.child, f.enter, f.exit}
	settings.InitialActiveToolNames = slices.Clone(fullTools)
	if opts.metricsPath != "" {
		settings.OnToolDecision = func(d coding.ToolDecision) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.metrics.Decisions = append(f.metrics.Decisions, d)
		}
	}
	return f, nil
}

func (f *fullProfile) bind(s *coding.Session, stream agent.StreamFn) error {
	if got := s.ActiveToolNames(); !slices.Equal(got, fullTools) {
		return fmt.Errorf("unexpected full tool set: %v", got)
	}
	mgr, err := s.EnableSandbox(f.config)
	if err != nil {
		return err
	}
	f.manager = mgr
	wrap := s.SandboxSpawnHook()
	f.bash.SpawnHook = func(spawn tools.BashSpawnContext) tools.BashSpawnContext {
		f.mu.Lock()
		f.metrics.Bash++
		f.mu.Unlock()
		// The model client runs in the parent. Shell tools have no need
		// for provider keys, including a gateway placeholder.
		spawn.Env = slices.DeleteFunc(spawn.Env, func(kv string) bool {
			name, _, _ := strings.Cut(kv, "=")
			return strings.HasSuffix(name, "_API_KEY")
		})
		return wrap(spawn)
	}
	*f.child = *s.NewSubagentTool(stream)
	s.EnablePermissions(permissions.Policy{Mode: permissions.ModeDefault, AutoAllowBashIfSandboxed: true}, f)
	controller, _ := s.EnablePlanMode(f)
	f.enter.Controller, f.exit.Controller = controller, controller
	s.EnableEditGuard()
	return nil
}

func drainSubagents(s *trial, timeout time.Duration) error {
	tasks := s.SubagentTasks()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	for _, task := range tasks.List() {
		if _, err := tasks.Wait(ctx, task.ID); err != nil {
			tasks.CancelAll()
			grace, stop := context.WithTimeout(context.Background(), time.Second)
			defer stop()
			for _, pending := range tasks.List() {
				_, _ = tasks.Wait(grace, pending.ID)
			}
			return fmt.Errorf("wait for subagents: %w", err)
		}
	}
	return nil
}

func (f *fullProfile) report(s *trial) *mechanismMetrics {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := f.metrics
	m.Checkpoints = len(s.FileHistory().Checkpoints())
	m.ProxyBlocks = len(f.manager.Violations.List())
	for _, task := range s.SubagentTasks().List() {
		m.Background = append(m.Background, task.Status)
	}
	return &m
}
