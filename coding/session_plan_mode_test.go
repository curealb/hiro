package coding

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/internal/codingagent/permissions"
	"github.com/Pi-in-Go/PiG/internal/codingagent/planmode"
)

func TestSessionPlanModeLifecycleAndHardPermissionEnforcement(t *testing.T) {
	model := fakeModelWithProvider(&scriptedProvider{})
	sess, err := NewSession(newTestServicesSmallKeep(t), SessionOptions{Model: model, NoSession: true})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })

	// Start in acceptEdits so we can verify ModePlan overrides it and Exit restores it.
	sess.EnablePermissions(permissions.Policy{Mode: permissions.ModeAcceptEdits}, nil)

	var approved bool
	ctrl, planTools := sess.EnablePlanMode(planmode.PlanApproverFunc(func(_ context.Context, _, _ string) (planmode.ExitDecision, error) {
		if !approved {
			return planmode.ExitDecision{Approved: false, Feedback: "Add tests section"}, nil
		}
		return planmode.ExitDecision{Approved: true}, nil
	}))
	enterTool, exitTool := planTools[0], planTools[1]

	// Before Plan Mode: edit is allowed by acceptEdits.
	if res := sess.permissionBeforeToolCallHook(t.Context(), "c0", "edit", json.RawMessage(`{"path":"main.go"}`)); res.Block {
		t.Fatalf("expected edit allowed before Plan Mode, got %+v", res)
	}

	// 1. Enter Plan Mode via tool.
	if _, err := enterTool.Execute(t.Context(), "c1", json.RawMessage(`{}`), nil); err != nil {
		t.Fatalf("enter_plan_mode: %v", err)
	}
	planFile := ctrl.Status().PlanFile

	// 2. Hard enforcement: code edits & bash are blocked, read & planFile write are allowed.
	if res := sess.permissionBeforeToolCallHook(t.Context(), "c2", "edit", json.RawMessage(`{"path":"main.go"}`)); !res.Block {
		t.Fatalf("expected edit main.go blocked in Plan Mode, got %+v", res)
	}
	if res := sess.permissionBeforeToolCallHook(t.Context(), "c3", "bash", json.RawMessage(`{"command":"rm foo"}`)); !res.Block {
		t.Fatalf("expected bash blocked in Plan Mode, got %+v", res)
	}
	if res := sess.permissionBeforeToolCallHook(t.Context(), "c4", "read", json.RawMessage(`{"path":"main.go"}`)); res.Block {
		t.Fatalf("expected read allowed in Plan Mode, got %+v", res)
	}
	writePlanArgs, _ := json.Marshal(map[string]string{"path": planFile})
	if res := sess.permissionBeforeToolCallHook(t.Context(), "c5", "write", writePlanArgs); res.Block {
		t.Fatalf("expected writing plan file %q allowed in Plan Mode, got %+v", planFile, res)
	}

	// 3. Write plan, reject first exit -> stays in Plan Mode.
	if err := os.WriteFile(planFile, []byte("# Implementation Plan\n\n- Step 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := exitTool.Execute(t.Context(), "c6", json.RawMessage(`{}`), nil); err != nil {
		t.Fatalf("exit_plan_mode rejected: %v", err)
	}
	if !ctrl.Status().Active {
		t.Fatal("expected Plan Mode to remain active after rejection")
	}
	if res := sess.permissionBeforeToolCallHook(t.Context(), "c7", "edit", json.RawMessage(`{"path":"main.go"}`)); !res.Block {
		t.Fatalf("expected edit still blocked after rejected exit, got %+v", res)
	}

	// 4. Approve exit -> restores acceptEdits and unblocks code edits.
	approved = true
	if _, err := exitTool.Execute(t.Context(), "c8", json.RawMessage(`{}`), nil); err != nil {
		t.Fatalf("exit_plan_mode approved: %v", err)
	}
	if ctrl.Status().Active {
		t.Fatal("expected Plan Mode inactive after approval")
	}
	if res := sess.permissionBeforeToolCallHook(t.Context(), "c9", "edit", json.RawMessage(`{"path":"main.go"}`)); res.Block {
		t.Fatalf("expected edit allowed after restoring acceptEdits, got %+v", res)
	}
	if !strings.HasSuffix(planFile, ".md") {
		t.Fatalf("unexpected plan file path: %q", planFile)
	}
}
