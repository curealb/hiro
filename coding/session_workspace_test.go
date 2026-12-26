package coding

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/internal/codingagent/permissions"
	"github.com/Pi-in-Go/PiG/internal/codingagent/sandbox"
	"github.com/Pi-in-Go/PiG/internal/codingagent/tools"
)

func TestWorkspaceBindsActualToolAndFinalArguments(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	var requests []permissions.Request
	prompt := permissions.PrompterFunc(func(_ context.Context, req permissions.Request, _ permissions.Decision) (permissions.PromptResult, error) {
		requests = append(requests, req)
		return permissions.PromptResult{Choice: permissions.ChoiceDeny}, nil
	})
	s := &Session{}
	s.boundPermissions.Store(&boundToolPolicy{
		workspace: &sandbox.Workspace{Root: root},
		approver: permissions.NewApprover(permissions.NewEngine(permissions.Policy{
			Mode: permissions.ModeDefault, AutoAllowBashIfSandboxed: true,
		}), prompt),
	})
	bash := &tools.BashTool{CWD: dir, CommandPrefix: "untrusted prefix"}
	tool := s.bindTool(bash).(*sessionBoundArgumentTool)
	schema, err := tool.BorrowedSchema().ParametersJSON()
	if err != nil || !bytes.Contains(schema, []byte("sandbox_permissions")) || !bytes.Equal(schema, tool.ArgumentSchema()) {
		t.Fatalf("missing sandbox schema: %s %v", schema, err)
	}
	if _, ok := bash.BorrowedSchema().Parameters["properties"].(map[string]any)["sandbox_permissions"]; ok {
		t.Fatal("workspace schema leaked into the ordinary tool")
	}
	args := json.RawMessage(`{"command":"true"}`)
	approved, err := tool.BindExecution(t.Context(), "same", args)
	if err != nil || len(requests) != 0 {
		t.Fatalf("sandbox request: %v %+v", err, requests)
	}
	local := approved.(*sessionBoundTool).AgentTool.(*tools.BashTool)
	if _, ok := local.Operations.(workspaceBash); !ok || local.CommandPrefix != "" || bash.Operations != nil {
		t.Fatal("approval was not bound to an isolated copy")
	}
	// Even if a preceding hook rewrites a benign command into a host
	// request, only the new command can reach the prompt.
	call := agent.AgentToolCall{ID: "same", Name: "bash", Arguments: ai.JsonObject{"command": "true"}}
	result, err := agent.RunToolCall(t.Context(), call, agent.RunToolCallOptions{
		Tools: []agent.AgentTool{tool},
		ToolCallHooks: agent.ToolCallHooks{BeforeToolCallHooks: []agent.BeforeToolCallHook{
			func(context.Context, string, string, json.RawMessage) agent.ToolCallHookResult {
				return agent.ToolCallHookResult{Args: json.RawMessage(`{"command":"printf changed","sandbox_permissions":"require_escalated","justification":"test"}`)}
			},
		}},
	})
	if err != nil || !result.IsError || len(requests) != 1 || requests[0].Subject != "printf changed" || requests[0].HostReason != "test" {
		t.Fatalf("host approval: %+v, %v, %+v", result, err, requests)
	}
	custom := s.bindTool(&tools.BashTool{CWD: dir, SpawnHook: func(v tools.BashSpawnContext) tools.BashSpawnContext {
		t.Fatal("custom shell executed")
		return v
	}})
	if _, err := custom.Execute(t.Context(), "same", args, nil); err == nil || len(requests) != 2 || requests[1].Sandboxed {
		t.Fatalf("custom shell reused approval: %v %+v", err, requests)
	}
}
