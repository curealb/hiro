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
