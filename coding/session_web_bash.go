package coding

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/Pi-in-Go/PiG/coding/extension"
	"github.com/Pi-in-Go/PiG/internal/codingagent/permissions"
	"github.com/Pi-in-Go/PiG/internal/codingagent/tools"
)

// A browser command must never silently bypass a disabled or replaced bash
// tool by creating a different, unrestricted local shell.
func (s *Session) activeUserBash() *tools.BashTool {
	s.toolRegistryMu.RLock()
	defer s.toolRegistryMu.RUnlock()
	bash := s.toolRegistry.builtinBash
	entry, ok := s.toolRegistry.entry("bash")
	if !ok || bash == nil || entry.tool != bash || bash.Operations != nil || bash.SpawnHook != nil || bash.CWD != s.CWD() {
		return nil
	}
	for _, tool := range s.agent.Tools() {
		if tool.Name() != "bash" {
			continue
		}
		bound, ok := tool.(*sessionBoundArgumentTool)
		if !ok || bound.session != s || bound.AgentTool != bash {
			return nil
		}
		return bash
	}
	return nil
}

// ExecuteBoundBash runs interactive ! / !! on the Web session's idle operation
// lane. Unlike the SDK's ExecuteBash, it binds the shell and the exact command
// before requesting permission. The caller owns cancellation and joins the run.
func (s *Session) ExecuteBoundBash(ctx context.Context, id, command string, exclude bool, onChunk func(string)) (BashResult, error) {
	p := s.boundPermissions.Load()
	bash := s.activeUserBash()
	if p == nil || p.approver == nil || p.approver.Engine == nil || bash == nil {
		return BashResult{}, errors.New("当前会话未启用内置 Bash，无法直接执行命令")
	}
	// Keep the same exclusion between writes and entering plan mode as
	// sessionBoundTool.Execute, including while an extension handles the run.
	if c := s.codingTools.Load(); c != nil {
		if err := c.plan.beginMutation(false, 0); err != nil {
			return BashResult{}, err
		}
		defer c.plan.endMutation()
	}
	runner := s.ExtensionRunner()
	hook := runner != nil && runner.HasHandlers("user_bash")
	resolved := command
	var operations extension.BashOperations
	req := permissions.Request{ToolCallID: id, ToolName: "bash", Subject: command}
	if p.workspace != nil {
		// As in bindWorkspace, only a fixed bwrap launch may claim isolation.
		if hook {
			return BashResult{}, errors.New("工作区沙箱不支持扩展接管 Bash 命令")
		}
		operations = workspaceBash{p.workspace}
		req.Sandboxed = true
	} else {
		settings := s.services.Settings()
		if prefix := settings.GetCommandPrefix(); prefix != "" {
			resolved = prefix + "\n" + command
		}
		path, err := settings.GetShellPath()
		if err != nil {
			return BashResult{}, err
		}
		operations = tools.CreateLocalBashOperations(&tools.LocalBashOptions{ShellPath: path, BinDir: filepath.Join(s.services.AgentDir(), "bin")})
		req.Subject = resolved
		if path != "" {
			req.Subject = "Shell " + path + "\n" + req.Subject
		}
		if hook {
			req.Subject = "user_bash 扩展可接管执行\n" + req.Subject
		}
	}
	dec, err := p.approver.Authorize(ctx, req)
	s.recordToolDecision(req.ToolName, dec.Source, dec.Behavior != permissions.BehaviorAllow)
	if err != nil {
		return BashResult{}, err
	}
	if dec.Behavior != permissions.BehaviorAllow {
		return BashResult{}, errors.New(dec.Reason)
	}
	ready := func() error {
		if s.boundPermissions.Load() != p || s.activeUserBash() != bash || s.ExtensionRunner() != runner || p.approver.Engine.Mode() == permissions.ModePlan {
			return errors.New("Bash 权限或工具已变化，请重新提交")
		}
		return ctx.Err()
	}
	if err := ready(); err != nil {
		return BashResult{}, err
	}
	record := func(result BashResult) (BashResult, error) {
		if err := s.RecordBashResult(command, result, &exclude); err != nil {
			return result, fmt.Errorf("命令已执行，但保存会话失败，请先核对结果再重试。%w", err)
		}
		return result, nil
	}
	if hook {
		override, err := runner.EmitUserBash(ctx, extension.UserBashEvent{
			Type: "user_bash", Command: command, Cwd: bash.CWD, ExcludeFromContext: exclude,
		})
		if err != nil {
			return BashResult{}, err
		}
		if err := ready(); err != nil {
			return BashResult{}, err
		}
		if override != nil {
			if override.Result != nil {
				raw, err := json.Marshal(override.Result)
				if err != nil {
					return BashResult{}, err
				}
				var result BashResult
				if err := json.Unmarshal(raw, &result); err != nil {
					return BashResult{}, err
				}
				return record(result)
			}
			if override.Operations != nil {
				operations = override.Operations
			}
		}
	}
	out, err := tools.ExecuteBashWithOperations(ctx, resolved, bash.CWD, operations, tools.BashExecOptions{OnChunk: onChunk})
	if err != nil {
		return BashResult{}, err
	}
	result := BashResult{Output: out.Output, ExitCode: out.ExitCode, Cancelled: out.Cancelled,
		Truncated: out.Truncated, FullOutputPath: out.FullOutputPath, FullOutputError: out.FullOutputError}
	return record(result)
}
