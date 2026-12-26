package coding

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/internal/codingagent/permissions"
	"github.com/Pi-in-Go/PiG/internal/codingagent/sandbox"
	"github.com/Pi-in-Go/PiG/internal/codingagent/tools"
)

// ToolDecision contains no tool arguments, model output or file contents.
type ToolDecision struct {
	Tool    string `json:"tool"`
	Source  string `json:"source"`
	Blocked bool   `json:"blocked"`
}

func (s *Session) recordToolDecision(tool, source string, blocked bool) {
	if s.onToolDecision != nil {
		s.onToolDecision(ToolDecision{Tool: tool, Source: source, Blocked: blocked})
	}
}

// EnablePermissions installs (or replaces) the Session's tool-call permission
// engine and approval prompter on the underlying agent's BeforeToolCallHook.
func (s *Session) EnablePermissions(policy permissions.Policy, prompter permissions.Prompter) *permissions.Approver {
	approver := permissions.NewApprover(permissions.NewEngine(policy), prompter)

	s.compactMu.Lock()
	s.permissionApprover = approver
	needHook := !s.permissionHookInstalled && s.agent != nil
	if needHook {
		s.permissionHookInstalled = true
	}
	s.compactMu.Unlock()

	if needHook {
		s.agent.AddBeforeToolCallHook(s.permissionBeforeToolCallHook)
	}
	return approver
}

// PermissionApprover returns the active permission Approver, or nil if disabled.
func (s *Session) PermissionApprover() *permissions.Approver {
	if p := s.boundPermissions.Load(); p != nil {
		return p.approver
	}
	s.compactMu.Lock()
	defer s.compactMu.Unlock()
	return s.permissionApprover
}

func (s *Session) permissionBeforeToolCallHook(ctx context.Context, toolCallID, toolName string, args json.RawMessage) agent.ToolCallHookResult {
	// Subagents also inherit this hook. Bound permissions run once, after
	// all argument transformations, for parent, child and nested calls.
	if s.boundPermissions.Load() != nil {
		return agent.ToolCallHookResult{}
	}
	approver := s.PermissionApprover()
	if approver == nil {
		return agent.ToolCallHookResult{}
	}

	subject := extractToolPermissionSubject(toolName, args)
	sandboxed := s.isCommandSandboxedForPermissions(toolName, subject)

	dec, _ := approver.Authorize(ctx, permissions.Request{
		BuiltinEditPath: s.builtinEditPath(toolName, args),
		ToolCallID:      toolCallID,
		ToolName:        toolName,
		Subject:         subject,
		Sandboxed:       sandboxed,
	})
	s.recordToolDecision(toolName, dec.Source, dec.Behavior == permissions.BehaviorDeny)
	if dec.Behavior == permissions.BehaviorDeny {
		return agent.ToolCallHookResult{
			Block:  true,
			Reason: dec.Reason,
		}
	}
	return agent.ToolCallHookResult{}
}

// isCommandSandboxedForPermissions reports whether a bash tool call will run
// inside the Session's active sandbox (enabled and not in ExcludedCommands).
// Mirrors Claude Code's shouldUseSandbox + autoAllowBashIfSandboxed linkage.
func (s *Session) isCommandSandboxedForPermissions(toolName, command string) bool {
	if !strings.EqualFold(strings.TrimSpace(toolName), "bash") {
		return false
	}
	mgr := s.SandboxManager()
	if mgr == nil {
		return false
	}
	cfg := mgr.Config()
	if !cfg.Enabled {
		return false
	}
	return !sandbox.IsExcludedCommand(command, cfg.ExcludedCommands)
}

func extractToolPermissionSubject(toolName string, rawArgs json.RawMessage) string {
	if len(rawArgs) == 0 {
		return ""
	}
	var payload map[string]any
	if err := json.Unmarshal(rawArgs, &payload); err != nil || payload == nil {
		return ""
	}

	tool := strings.ToLower(strings.TrimSpace(toolName))
	switch tool {
	case "bash", "powershell":
		if cmd, ok := payload["command"].(string); ok {
			return strings.TrimSpace(cmd)
		}
	default:
		for _, key := range []string{"path", "file_path", "filePath", "command"} {
			if val, ok := payload[key].(string); ok && strings.TrimSpace(val) != "" {
				return strings.TrimSpace(val)
			}
		}
	}
	return ""
}

// Resolve exactly the path the file tool will use, before the permission
// subject is trimmed for display. Custom tools may have different semantics.
func (s *Session) builtinEditPath(name string, args json.RawMessage) string {
	if name != "write" && name != "edit" {
		return ""
	}
	s.toolRegistryMu.RLock()
	entry, _ := s.toolRegistry.entry(name)
	s.toolRegistryMu.RUnlock()
	var cwd string
	switch tool := entry.tool.(type) {
	case *tools.EditTool:
		if tool.Operations != nil {
			return ""
		}
		cwd = tool.CWD
	case *tools.WriteTool:
		if tool.Operations != nil {
			return ""
		}
		cwd = tool.CWD
	default:
		return ""
	}
	var in struct {
		Path string `json:"path"`
	}
	if json.Unmarshal(args, &in) != nil || in.Path == "" {
		return ""
	}
	path, err := tools.ResolveToCwd(in.Path, cwd)
	if err != nil {
		return ""
	}
	return path
}
