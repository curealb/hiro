package coding

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/internal/codingagent/permissions"
	"github.com/Pi-in-Go/PiG/internal/codingagent/sandbox"
)

func TestSessionPermissionsWithSandboxLinkageAndBeforeToolHook(t *testing.T) {
	model := fakeModelWithProvider(&scriptedProvider{})
	sess, err := NewSession(newTestServicesSmallKeep(t), SessionOptions{Model: model, NoSession: true})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })

	// Enable sandbox with "git push" excluded from sandbox.
	sbCfg := sandbox.DefaultConfig(t.TempDir())
	sbCfg.ExcludedCommands = []string{"git push"}
	if _, err := sess.EnableSandbox(sbCfg); err != nil {
		t.Fatalf("EnableSandbox: %v", err)
	}

	denyRules, _ := permissions.MustParseRules([]string{"read(*.env)"})
	var promptCalls int
	approver := sess.EnablePermissions(permissions.Policy{
		Mode:                     permissions.ModeDefault,
		AutoAllowBashIfSandboxed: true,
		DenyRules:                denyRules,
	}, permissions.PrompterFunc(func(_ context.Context, req permissions.Request, _ permissions.Decision) (permissions.PromptResult, error) {
		promptCalls++
		if req.ToolName == "bash" && strings.HasPrefix(req.Subject, "git push") {
			return permissions.PromptResult{Choice: permissions.ChoiceDeny, Reason: "no remote push"}, nil
		}
		return permissions.PromptResult{Choice: permissions.ChoiceAllowSession}, nil
	}))

	// 1. Read-only tool allowed without prompt; .env blocked by deny rule.
	if res := sess.permissionBeforeToolCallHook(t.Context(), "c1", "read", json.RawMessage(`{"path":"main.go"}`)); res.Block {
		t.Fatalf("expected read main.go allowed, got %+v", res)
	}
	if res := sess.permissionBeforeToolCallHook(t.Context(), "c2", "read", json.RawMessage(`{"path":".env"}`)); !res.Block {
		t.Fatalf("expected read .env denied, got %+v", res)
	}

	// 2. Sandboxed bash command auto-allowed with 0 prompts.
	if res := sess.permissionBeforeToolCallHook(t.Context(), "c3", "bash", json.RawMessage(`{"command":"go build ./..."}`)); res.Block {
		t.Fatalf("expected sandboxed bash auto-allowed, got %+v", res)
	}
	if promptCalls != 0 {
		t.Fatalf("expected 0 prompts for read/sandboxed bash, got %d", promptCalls)
	}

	// 3. Excluded (unsandboxed) bash command triggers prompter -> denied!
	res := sess.permissionBeforeToolCallHook(t.Context(), "c4", "bash", json.RawMessage(`{"command":"git push origin main"}`))
	if !res.Block || !strings.Contains(res.Reason, "no remote push") || promptCalls != 1 {
		t.Fatalf("expected unsandboxed git push to prompt and block, got res=%+v calls=%d", res, promptCalls)
	}

	// 4. Edit tool prompts once, caches session rule, second edit skips prompt.
	if res := sess.permissionBeforeToolCallHook(t.Context(), "c5", "edit", json.RawMessage(`{"path":"foo.go"}`)); res.Block || promptCalls != 2 {
		t.Fatalf("expected first edit allowed via session prompt, got res=%+v calls=%d", res, promptCalls)
	}
	if res := sess.permissionBeforeToolCallHook(t.Context(), "c6", "edit", json.RawMessage(`{"path":"foo.go"}`)); res.Block || promptCalls != 2 {
		t.Fatalf("expected second edit cached without prompting, got res=%+v calls=%d", res, promptCalls)
	}

	// 5. Plan mode blocks new edits immediately without prompting.
	approver.Engine.SetMode(permissions.ModePlan)
	if res := sess.permissionBeforeToolCallHook(t.Context(), "c7", "edit", json.RawMessage(`{"path":"bar.go"}`)); !res.Block || promptCalls != 2 {
		t.Fatalf("expected plan mode to block edit without prompting, got res=%+v calls=%d", res, promptCalls)
	}
}
