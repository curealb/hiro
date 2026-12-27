package coding

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/coding/extension"
	"github.com/Pi-in-Go/PiG/coding/extension/host/inproc"
	"github.com/Pi-in-Go/PiG/internal/codingagent/permissions"
	"github.com/Pi-in-Go/PiG/internal/codingagent/tools"
)

func TestBoundUserBashRespectsExtensionAndNeverRetriesLocally(t *testing.T) {
	s := newBashTestSession(t, "{}")
	ctx := t.Context()
	const command = "touch forbidden"
	blocked := errors.New("blocked by hook")
	calls := 0
	s.ReplaceRunner(inproc.NewRunner([]extension.Extension{{Handlers: map[string][]extension.HandlerFn{
		"user_bash": {func(args ...any) (any, error) {
			calls++
			event := args[0].(extension.UserBashEvent)
			if !event.ExcludeFromContext || event.Command != command || event.Cwd != s.CWD() {
				t.Fatalf("wrong user_bash event %+v", event)
			}
			if calls == 1 {
				return nil, blocked
			}
			return &extension.UserBashEventResult{Result: BashResult{Output: "handled", ExitCode: new(0)}}, nil
		}},
	}}}, s.CWD()))
	run := func() (BashResult, error) {
		return s.ExecuteBoundBash(ctx, "hook", command, true, nil)
	}
	if err := s.SetBoundPermissions(ctx, permissions.ModeDefault, false, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := run(); err == nil || calls != 0 {
		t.Fatal("hook ran without permission")
	}
	if err := s.SetBoundPermissions(ctx, permissions.ModeBypassPermissions, false, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := run(); !errors.Is(err, blocked) {
		t.Fatalf("override error = %v", err)
	}
	if result, err := run(); err != nil || result.Output != "handled" || len(s.Messages()) != 1 {
		t.Fatalf("override result = %+v, err = %v", result, err)
	}
	if _, err := os.Stat(filepath.Join(s.CWD(), "forbidden")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("local command executed despite extension handling")
	}
}

func TestBoundUserBashUsesApprovedCommandAndActiveTool(t *testing.T) {
	s := newBashTestSession(t, `{"shellCommandPrefix":"X=prefix"}`)
	ctx := t.Context()
	approved := false
	calls := 0
	prompt := permissions.PrompterFunc(func(_ context.Context, req permissions.Request, _ permissions.Decision) (permissions.PromptResult, error) {
		calls++
		if req.Subject != "X=prefix\nprintf \"$X\" > marker" || req.Sandboxed || req.ToolCallID != "call" {
			t.Fatalf("wrong approval %+v", req)
		}
		if approved {
			return permissions.PromptResult{Choice: permissions.ChoiceAllowOnce}, nil
		}
		return permissions.PromptResult{Choice: permissions.ChoiceDeny}, nil
	})
	run := func() error {
		_, err := s.ExecuteBoundBash(ctx, "call", `printf "$X" > marker`, true, nil)
		return err
	}
	if err := s.SetBoundPermissions(ctx, permissions.ModeDefault, false, prompt); err != nil {
		t.Fatal(err)
	}
	if err := run(); err == nil || calls != 1 {
		t.Fatalf("expected denial, got %v (%d approvals), tools %v", err, calls, s.ActiveToolNames())
	}
	marker := filepath.Join(s.CWD(), "marker")
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) || len(s.Messages()) != 0 {
		t.Fatal("denial changed the worktree or history")
	}
	approved = true
	if err := run(); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != "prefix" {
		t.Fatalf("marker = %q, %v", data, err)
	}
	if msgs := s.Messages(); len(msgs) != 1 || msgs[0].Custom["excludeFromContext"] != true {
		t.Fatalf("wrong history %v", msgs)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	if err := s.SetBoundPermissions(ctx, permissions.ModePlan, false, prompt); err != nil {
		t.Fatal(err)
	}
	if err := run(); err == nil {
		t.Fatal("read-only policy allowed bash")
	}
	if err := s.SetBoundPermissions(ctx, permissions.ModeBypassPermissions, false, prompt); err != nil {
		t.Fatal(err)
	}
	s.SetActiveToolsByName([]string{"read"})
	if err := run(); err == nil {
		t.Fatal("disabled bash was replaced by a host shell")
	}
	custom := &tools.BashTool{CWD: s.CWD(), SpawnHook: func(v tools.BashSpawnContext) tools.BashSpawnContext { return v }}
	s.Agent().SetTools([]agent.AgentTool{s.bindTool(custom)})
	if err := run(); err == nil {
		t.Fatal("custom bash was replaced by a host shell")
	}
	replacement := &tools.BashTool{CWD: s.CWD(), CommandPrefix: "exit 1"}
	s.Agent().SetTools([]agent.AgentTool{s.bindTool(replacement)})
	if err := run(); err == nil {
		t.Fatal("replacement bash with its own prefix was replaced by a host shell")
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) || len(s.Messages()) != 1 || calls != 2 {
		t.Fatal("blocked commands changed the worktree or history")
	}
}

func TestBoundUserBashRejectsBaseToolsOverride(t *testing.T) {
	cwd := t.TempDir()
	svcs, err := CreateAgentSessionServices(CreateAgentSessionServicesOptions{CWD: cwd, AgentDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svcs.Close)
	s, err := NewSession(svcs, SessionOptions{
		Model: fakeModel(), ResourceLoader: NoResources,
		BaseToolsOverride: []BaseToolOverride{{Name: "bash", Tool: &tools.BashTool{CWD: cwd, CommandPrefix: "exit 1"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if names := s.ActiveToolNames(); len(names) != 1 || names[0] != "bash" {
		t.Fatalf("unexpected active tools: %v", names)
	}
	if err := s.SetBoundPermissions(t.Context(), permissions.ModeBypassPermissions, false, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ExecuteBoundBash(t.Context(), "call", "printf ok > marker", false, nil); err == nil {
		t.Fatal("base override treated as built-in bash")
	}
	if _, err := os.Stat(filepath.Join(cwd, "marker")); !errors.Is(err, os.ErrNotExist) || len(s.Messages()) != 0 {
		t.Fatal("rejected command changed the worktree or history")
	}
}
