package coding

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/internal/analysis/runner"
	"github.com/Pi-in-Go/PiG/internal/codingagent/permissions"
	"github.com/Pi-in-Go/PiG/internal/codingagent/sandbox"
	"github.com/Pi-in-Go/PiG/internal/codingagent/tools"
)

// boundToolPolicy is published as one snapshot. A command approved for a
// workspace keeps the restricted operations even if the mode later changes.
type boundToolPolicy struct {
	approver  *permissions.Approver
	workspace *sandbox.Workspace
}

// SetBoundPermissions is the Web runtime's alternative to the SDK's early
// permission hook. The caller serializes changes while the session is idle.
func (s *Session) SetBoundPermissions(ctx context.Context, mode permissions.Mode, workspace bool, ui permissions.Prompter) error {
	if s.CodingPlanActive() {
		return errors.New("cannot replace permissions while a plan is active")
	}
	prev := s.boundPermissions.Load()
	var box *sandbox.Workspace
	if workspace {
		if prev != nil {
			box = prev.workspace
		}
		if box == nil {
			var err error
			box, err = sandbox.OpenWorkspace(ctx, s.CWD(), s.services.AgentDir())
			if err != nil {
				return err
			}
		}
	}
	policy := permissions.Policy{Mode: mode, AutoAllowBashIfSandboxed: box != nil}
	s.boundPermissions.Store(&boundToolPolicy{permissions.NewApprover(permissions.NewEngine(policy), ui), box})
	if prev != nil && prev.workspace != box {
		prev.workspace.Close()
	}
	return nil
}

// Only these concrete local tools can inherit the engine's read and edit
// defaults. Extensions, including deferred ones, can reuse any of their names.
func nativeFileOrPlanTool(tool agent.AgentTool) bool {
	switch t := tool.(type) {
	case *tools.ReadTool:
		return t.Operations == nil
	case *tools.GrepTool:
		return t.Operations == nil
	case *tools.FindTool:
		return t.Operations == nil
	case *tools.LsTool:
		return t.Operations == nil
	case *tools.EditTool:
		return t.Operations == nil
	case *tools.WriteTool:
		return t.Operations == nil
	case historyAgentTool, *codingPlanAction, *tools.EnterPlanModeTool, *tools.ExitPlanModeTool:
		return true
	}
	return false
}

func (t *sessionBoundTool) permissionRequest() permissions.Request {
	return permissions.Request{
		ToolName:             t.Name(),
		CustomImplementation: !nativeFileOrPlanTool(t.AgentTool),
		GuardedBuiltin:       isCodingSearch(t.AgentTool) || runner.IsCodingTool(t.AgentTool) && t.Name() != "save_report" && t.Name() != "apply_patch",
	}
}

// BindExecution runs on the exact tool chosen by the loop, including after
// a registry reload or a nested call. Never infer isolation from a tool name.
func (t *sessionBoundTool) BindExecution(ctx context.Context, id string, args json.RawMessage) (agent.AgentTool, error) {
	p := t.session.executionPolicy()
	if p == nil {
		return t, nil
	}
	req := t.permissionRequest()
	req.ToolCallID, req.Subject = id, extractToolPermissionSubject(req.ToolName, args)
	bound := *t
	if c := t.session.codingTools.Load(); c != nil && !req.ReadOnly() {
		c.plan.mu.Lock()
		bound.planGeneration = c.plan.generation
		c.plan.mu.Unlock()
	}
	if p.workspace != nil {
		restricted, err := p.bindWorkspace(t.AgentTool, args, &req)
		if err != nil {
			return nil, err
		}
		bound.AgentTool = restricted
	}
	dec, err := p.approver.Authorize(ctx, req)
	t.session.recordToolDecision(req.ToolName, dec.Source, dec.Behavior != permissions.BehaviorAllow)
	if err != nil {
		return nil, err
	}
	if dec.Behavior != permissions.BehaviorAllow {
		return nil, errors.New(dec.Reason)
	}
	bound.authorized = true
	return &bound, nil
}

func (p *boundToolPolicy) bindWorkspace(tool agent.AgentTool, args json.RawMessage, req *permissions.Request) (agent.AgentTool, error) {
	switch builtin := tool.(type) {
	case *tools.BashTool:
		if builtin.Operations != nil || builtin.SpawnHook != nil {
			return tool, nil // custom shell implementations still require approval
		}
		var in struct {
			Command       string `json:"command"`
			Permissions   string `json:"sandbox_permissions"`
			Justification string `json:"justification"`
		}
		if err := json.Unmarshal(args, &in); err != nil {
			return nil, err
		}
		// Do not let a project shellPath, prefix, startup file or PATH run
		// anything before bwrap. The approval dialog shows the exact command.
		shell := &tools.BashTool{CWD: p.workspace.Root.Name(), HideSessionEnvironment: true}
		req.Subject = in.Command
		switch in.Permissions {
		case "", "use_default":
			shell.Operations = workspaceBash{p.workspace}
			req.Sandboxed = true
		case "require_escalated":
			req.HostReason = strings.TrimSpace(in.Justification)
			if req.HostReason == "" {
				return nil, errors.New("running outside the workspace sandbox requires a justification")
			}
		default:
			return nil, errors.New("unknown sandbox_permissions")
		}
		return shell, nil
	case *tools.WriteTool:
		if builtin.Operations == nil {
			if ops := p.fileOps(builtin.CWD, args, req); ops != nil {
				local := *builtin
				local.Operations = &tools.WriteOperations{WriteFile: ops.WriteFile, Mkdir: ops.Mkdir, OpenGuarded: ops.OpenGuarded}
				return &local, nil
			}
		}
	case *tools.EditTool:
		if builtin.Operations == nil {
			if ops := p.fileOps(builtin.CWD, args, req); ops != nil {
				local := *builtin
				local.Operations = &tools.EditOperations{Access: ops.Access, ReadFile: ops.ReadFile, WriteFile: ops.WriteFile, OpenGuarded: ops.OpenGuarded}
				return &local, nil
			}
		}
	}
	return tool, nil
}

func (p *boundToolPolicy) fileOps(cwd string, args json.RawMessage, req *permissions.Request) *sandbox.WorkspaceFileOps {
	var in struct {
		Path string `json:"path"`
	}
	if json.Unmarshal(args, &in) != nil || in.Path == "" {
		return nil
	}
	path, err := tools.ResolveToCwd(in.Path, cwd)
	if err != nil {
		return nil
	}
	req.Subject = path
	ops, err := sandbox.NewWorkspaceFile(p.workspace.Root, path)
	if err != nil {
		return nil
	}
	req.BuiltinEditPath, req.Sandboxed = path, true
	return ops
}

type workspaceBash struct{ box *sandbox.Workspace }

func (b workspaceBash) Exec(ctx context.Context, command, _ string, opts tools.BashOperationsExecOptions) (tools.BashOperationsResult, error) {
	launch, err := b.box.Prepare(ctx)
	if err != nil {
		return tools.BashOperationsResult{}, fmt.Errorf("workspace sandbox: %w", err)
	}
	defer launch.Close()
	ops := tools.LocalShellOperations{
		ShellName: "bash", ExtraFiles: launch.Files,
		ResolveShell: func() (tools.ShellConfig, error) {
			return tools.ShellConfig{Path: sandbox.WorkspaceBwrap, Args: launch.Args}, nil
		},
	}
	opts.Env = []string{}
	return ops.Exec(ctx, command, "/", opts)
}

func workspaceBashSchema(schema ai.ToolSchema) ai.ToolSchema {
	schema.Description += " Runs offline in a sandbox. Only the project and session-private /tmp are writable. For necessary host access, submit a separate call with sandbox_permissions=require_escalated and explain why. Never repeat a partially executed command blindly."
	schema.PromptGuidelines = nil
	// BorrowedSchema shares both maps with ordinary sessions.
	schema.Parameters = maps.Clone(schema.Parameters)
	props := maps.Clone(schema.Parameters["properties"].(map[string]any))
	props["sandbox_permissions"] = map[string]any{"type": "string", "enum": []string{"use_default", "require_escalated"}}
	props["justification"] = map[string]any{"type": "string", "description": "Reason to request one-time execution outside the sandbox."}
	schema.Parameters["properties"] = props
	return schema
}
