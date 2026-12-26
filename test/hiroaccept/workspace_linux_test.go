package hiroaccept

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/internal/codingagent/permissions"
)

// Exercise the Web workspace policy through real bound tools, without asking a
// model to select shell commands. Missing kernel support must not pass this test.
func TestWorkspacePolicy(t *testing.T) {
	if os.Getenv("HIRO_SANDBOX_ACCEPTANCE") != "1" {
		t.Skip("set HIRO_SANDBOX_ACCEPTANCE=1 on a Linux host with bubblewrap")
	}
	work, dir := t.TempDir(), t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PIG_HOME", t.TempDir())
	t.Chdir(work)
	session, err := coding.CreateAgentSession(coding.CreateAgentSessionOptions{
		CWD: work, AgentDir: dir, Tools: []string{"bash", "write"},
	})
	if err != nil {
		t.Fatal(err)
	}
	s := session.Session
	defer s.Close()
	var asked []permissions.Request
	deny := permissions.PrompterFunc(func(_ context.Context, req permissions.Request, _ permissions.Decision) (permissions.PromptResult, error) {
		asked = append(asked, req)
		return permissions.PromptResult{Choice: permissions.ChoiceDeny}, nil
	})
	if err := s.SetBoundPermissions(t.Context(), permissions.ModeDefault, true, deny); err != nil {
		t.Fatal(err)
	}
	call := func(id, name string, args ai.JsonObject, rejected bool) {
		t.Helper()
		result, err := agent.RunToolCall(t.Context(), agent.AgentToolCall{ID: id, Name: name, Arguments: args}, agent.RunToolCallOptions{Tools: s.Tools()})
		if err != nil || result.IsError != rejected {
			t.Fatalf("%s unexpected result, error=%v: %v", id, result.IsError, err)
		}
	}
	call("edit", "write", ai.JsonObject{"path": "note.txt", "content": "fixture"}, false)
	call("shell", "bash", ai.JsonObject{"command": "test \"$(cat note.txt)\" = fixture && readlink /proc/self/ns/net > namespace"}, false)
	net, err := os.Readlink("/proc/self/ns/net")
	if err != nil {
		t.Fatal(err)
	}
	child, err := os.ReadFile(filepath.Join(work, "namespace"))
	if err != nil || strings.TrimSpace(string(child)) == "" || strings.TrimSpace(string(child)) == net || len(asked) != 0 {
		t.Fatal("missing isolated network namespace or unexpected approval")
	}
	const host = "printf denied > forbidden"
	call("host", "bash", ai.JsonObject{"command": host, "sandbox_permissions": "require_escalated", "justification": "synthetic approval test"}, true)
	if len(asked) != 1 || asked[0].Subject != host || asked[0].ToolCallID != "host" || asked[0].Sandboxed {
		t.Fatal("incorrect approval target")
	}
	if _, err := os.Lstat(filepath.Join(work, "forbidden")); !os.IsNotExist(err) {
		t.Fatal("denied command left an effect")
	}
}
