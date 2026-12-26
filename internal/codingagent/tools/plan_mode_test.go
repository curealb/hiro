package tools

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/internal/codingagent/permissions"
	"github.com/Pi-in-Go/PiG/internal/codingagent/planmode"
)

func TestEnterAndExitPlanModeTools(t *testing.T) {
	engine := permissions.NewEngine(permissions.Policy{Mode: permissions.ModeDefault})
	planFile := planmode.PlanFilePath(t.TempDir(), "s1")

	var approved bool
	ctrl := planmode.NewController(engine, planFile, planmode.PlanApproverFunc(func(_ context.Context, _, _ string) (planmode.ExitDecision, error) {
		if !approved {
			return planmode.ExitDecision{Approved: false, Feedback: "Need rollback plan"}, nil
		}
		return planmode.ExitDecision{Approved: true}, nil
	}))

	enterTool := NewEnterPlanModeTool(ctrl)
	exitTool := NewExitPlanModeTool(ctrl)

	// 1. Enter plan mode.
	res, err := enterTool.Execute(context.Background(), "c1", json.RawMessage(`{}`), nil)
	if err != nil {
		t.Fatalf("enter_plan_mode failed: %v", err)
	}
	text := (agent.ToolResultMessage{Content: res.Content}).Text()
	if !strings.Contains(text, planFile) || engine.Mode() != permissions.ModePlan {
		t.Fatalf("unexpected enter result: text=%q mode=%q", text, engine.Mode())
	}

	// Verify exit_plan_mode itself is permitted while in ModePlan.
	if dec := engine.Evaluate(permissions.Request{ToolName: "exit_plan_mode"}); dec.Behavior != permissions.BehaviorAllow {
		t.Fatalf("exit_plan_mode must be allowed in ModePlan, got %+v", dec)
	}

	// 2. Write plan file and reject first exit.
	if err := os.WriteFile(planFile, []byte("# Plan\n\n1. Do work\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err = exitTool.Execute(context.Background(), "c2", json.RawMessage(`{}`), nil)
	if err != nil {
		t.Fatalf("exit_plan_mode rejected call returned err: %v", err)
	}
	text = (agent.ToolResultMessage{Content: res.Content}).Text()
	if !strings.Contains(text, "Need rollback plan") || engine.Mode() != permissions.ModePlan {
		t.Fatalf("expected rejection feedback and ModePlan retained, got text=%q mode=%q", text, engine.Mode())
	}

	// 3. Approve second exit.
	approved = true
	res, err = exitTool.Execute(context.Background(), "c3", json.RawMessage(`{}`), nil)
	if err != nil {
		t.Fatalf("exit_plan_mode approved call failed: %v", err)
	}
	text = (agent.ToolResultMessage{Content: res.Content}).Text()
	if !strings.Contains(text, "Plan approved") || engine.Mode() != permissions.ModeDefault {
		t.Fatalf("expected approval and restored default mode, got text=%q mode=%q", text, engine.Mode())
	}
}

func TestManagedPlanModeTools(t *testing.T) {
	p := permissions.NewEngine(permissions.Policy{})
	path := planmode.PlanFilePath(t.TempDir(), "session")
	var seen []string
	c := planmode.NewManagedController(p, path, planmode.PlanApproverFunc(func(_ context.Context, file, text string) (planmode.ExitDecision, error) {
		if data, err := os.ReadFile(file); err != nil || string(data) != text || file != path {
			t.Fatalf("reviewed unsaved content %q: %v", text, err)
		}
		seen = append(seen, text)
		return planmode.ExitDecision{Approved: len(seen) == 2, Feedback: "more tests"}, nil
	}))
	enter, exit := NewEnterPlanModeTool(c), NewExitPlanModeTool(c)
	if !strings.Contains(enter.Schema().Description, "exit_plan_mode") || exit.Schema().Parameters["required"] == nil {
		t.Fatal("missing managed input schema")
	}
	res, err := enter.Execute(t.Context(), "enter", json.RawMessage(`{}`), nil)
	if err != nil || !strings.Contains((agent.ToolResultMessage{Content: res.Content}).Text(), "plan field") {
		t.Fatalf("missing plan directions, %v", err)
	}
	for _, bad := range []string{`{}`, `{"plan":"  "}`, `{"plan":"a","plan":"b"}`, `{"plan":123}`, `{"plan":"x","path":"elsewhere"}`} {
		if _, err := exit.Execute(t.Context(), "bad", json.RawMessage(bad), nil); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) || len(seen) != 0 {
		t.Fatal("invalid proposal wrote or requested approval")
	}
	res, err = exit.Execute(t.Context(), "first", json.RawMessage(`{"plan":"# Draft"}`), nil)
	if err != nil || !strings.Contains((agent.ToolResultMessage{Content: res.Content}).Text(), "more tests") || p.Mode() != permissions.ModePlan {
		t.Fatalf("failed to stay in plan mode: %v", err)
	}
	if _, err = exit.Execute(t.Context(), "revision", json.RawMessage(`{"plan":"# With tests"}`), nil); err != nil || p.Mode() != permissions.ModeDefault || strings.Join(seen, ",") != "# Draft,# With tests" {
		t.Fatalf("revised plan review = %q, %v", seen, err)
	}
}
