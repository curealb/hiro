package planmode

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/internal/codingagent/permissions"
)

func TestControllerEnterWritePlanApproveAndRestoreMode(t *testing.T) {
	engine := permissions.NewEngine(permissions.Policy{Mode: permissions.ModeAcceptEdits})
	planFile := PlanFilePath(t.TempDir(), "sess-42")

	var approveCalls int
	ctrl := NewController(engine, planFile, PlanApproverFunc(func(_ context.Context, path, content string) (ExitDecision, error) {
		approveCalls++
		if path != planFile || !strings.Contains(content, "Step 1") {
			t.Errorf("unexpected plan passed to approver: path=%q content=%q", path, content)
		}
		if approveCalls == 1 {
			return ExitDecision{Approved: false, Feedback: "Please add verification steps"}, nil
		}
		return ExitDecision{Approved: true}, nil
	}))

	// 1. Enter switches engine to ModePlan and remembers ModeAcceptEdits.
	st, err := ctrl.Enter()
	if err != nil || !st.Active || st.PreviousMode != permissions.ModeAcceptEdits {
		t.Fatalf("Enter failed: st=%+v err=%v", st, err)
	}
	if engine.Mode() != permissions.ModePlan {
		t.Fatalf("engine mode = %q, want plan", engine.Mode())
	}

	// 2. In ModePlan, code edits are blocked, read is allowed, and ONLY planFile is writable.
	if dec := engine.Evaluate(permissions.Request{ToolName: "edit", Subject: "main.go"}); dec.Behavior != permissions.BehaviorDeny {
		t.Fatalf("expected code edit denied in plan mode, got %+v", dec)
	}
	if dec := engine.Evaluate(permissions.Request{ToolName: "write", Subject: planFile}); dec.Behavior != permissions.BehaviorAllow {
		t.Fatalf("expected planFile write allowed in plan mode, got %+v", dec)
	}
	if dec := engine.Evaluate(permissions.Request{ToolName: "read", Subject: "main.go"}); dec.Behavior != permissions.BehaviorAllow {
		t.Fatalf("expected read allowed in plan mode, got %+v", dec)
	}

	// 3. Exiting before writing plan fails.
	if _, _, err := ctrl.Exit(context.Background()); err == nil {
		t.Fatal("expected Exit to fail when plan file does not exist")
	}

	// 4. Write plan file; first Exit is rejected -> stays in ModePlan with feedback.
	if err := os.WriteFile(planFile, []byte("# Plan\n\n- Step 1: refactor\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dec, _, err := ctrl.Exit(context.Background())
	if err != nil || dec.Approved || !strings.Contains(dec.Feedback, "verification") {
		t.Fatalf("expected rejected exit with feedback, got dec=%+v err=%v", dec, err)
	}
	if !ctrl.Status().Active || engine.Mode() != permissions.ModePlan {
		t.Fatalf("expected controller and engine to remain in plan mode after rejection")
	}

	// 5. Second Exit is approved -> restores ModeAcceptEdits and clears PlanFilePath.
	dec, _, err = ctrl.Exit(context.Background())
	if err != nil || !dec.Approved || dec.NextMode != permissions.ModeAcceptEdits {
		t.Fatalf("expected approved exit restoring acceptEdits, got dec=%+v err=%v", dec, err)
	}
	if ctrl.Status().Active || engine.Mode() != permissions.ModeAcceptEdits {
		t.Fatalf("expected active=false and mode=acceptEdits, got active=%v mode=%q", ctrl.Status().Active, engine.Mode())
	}
	if dec := engine.Evaluate(permissions.Request{ToolName: "edit", Subject: "main.go"}); dec.Behavior != permissions.BehaviorAllow {
		t.Fatalf("expected code edit allowed after restoring acceptEdits, got %+v", dec)
	}
}
