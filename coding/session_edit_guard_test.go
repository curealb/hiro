package coding

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/agent"
)

func TestSessionEditGuardHooksAndRewind(t *testing.T) {
	model := fakeModelWithProvider(&scriptedProvider{})
	svcs := newTestServicesSmallKeep(t)
	sess, err := NewSession(svcs, SessionOptions{Model: model, NoSession: true})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })

	sess.EnableEditGuard()

	target := filepath.Join(svcs.CWD(), "demo.go")
	if err := os.WriteFile(target, []byte("package demo\n// original\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	argsJSON, _ := json.Marshal(map[string]string{"path": target})

	// 1. Editing before reading is blocked by BeforeToolCallHook.
	if res := sess.editGuardBeforeToolCallHook(t.Context(), "call-1", "edit", argsJSON); !res.Block || !strings.Contains(res.Reason, "read") {
		t.Fatalf("expected edit before read blocked, got %+v", res)
	}

	// 2. Successful read updates FileStateCache via AfterToolCallHook.
	sess.editGuardAfterToolCallHook(t.Context(), "call-2", "read", argsJSON, agent.AgentToolResult{})

	// 3. Edit now passes BeforeToolCallHook and captures pre-edit backup under "call-3".
	if res := sess.editGuardBeforeToolCallHook(t.Context(), "call-3", "edit", argsJSON); res.Block {
		t.Fatalf("expected edit after read allowed, got %+v", res)
	}
	if err := os.WriteFile(target, []byte("package demo\n// edited by agent\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sess.editGuardAfterToolCallHook(t.Context(), "call-3", "edit", argsJSON, agent.AgentToolResult{})

	// 4. External disk modification blocks the next edit until re-read.
	if err := os.WriteFile(target, []byte("package demo\n// external user change\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if res := sess.editGuardBeforeToolCallHook(t.Context(), "call-4", "edit", argsJSON); !res.Block || !strings.Contains(res.Reason, "modified externally") {
		t.Fatalf("expected stale external edit blocked, got %+v", res)
	}

	// 5. RewindFiles("call-3") restores original content captured before call-3.
	restored, err := sess.RewindFiles("call-3")
	if err != nil || len(restored) != 1 {
		t.Fatalf("RewindFiles failed: restored=%v err=%v", restored, err)
	}
	got, _ := os.ReadFile(target)
	if string(got) != "package demo\n// original\n" {
		t.Fatalf("content after rewind = %q, want original", string(got))
	}
}
