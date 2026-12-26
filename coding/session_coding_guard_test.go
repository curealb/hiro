package coding

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/internal/codingagent/permissions"
)

func codingCall(t *testing.T, s *Session, name, raw string) (string, bool) {
	t.Helper()
	for _, tool := range s.Tools() {
		if tool.Name() != name {
			continue
		}
		result, err := tool.Execute(t.Context(), "id", json.RawMessage(raw), nil)
		if err != nil {
			return err.Error(), true
		}
		return (agent.ToolResultMessage{Content: result.Content}).Text(), result.IsError
	}
	t.Fatalf("missing tool %s in %v", name, s.ActiveToolNames())
	return "", true
}

func TestCodingGuardLocal(t *testing.T) {
	s, err := NewSession(newTestServices(t), SessionOptions{Model: fakeModel()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.EnableCodingEditGuard()
	file := filepath.Join(s.CWD(), "demo")
	put := func(value string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(value string) {
		t.Helper()
		if data, err := os.ReadFile(file); err != nil || string(data) != value {
			t.Fatalf("file=%s err=%v", data, err)
		}
	}
	call := func(name, raw string, fail bool, want string) {
		t.Helper()
		out, bad := codingCall(t, s, name, raw)
		if fail != bad || !strings.Contains(out, want) {
			t.Fatalf("%s: error=%t, output=%s", name, bad, out)
		}
	}
	put("old")
	const write = `{"path":"demo","content":"new"}`
	const edit = `{"path":"demo","edits":[{"oldText":"old","newText":"new"}]}`
	const read = `{"path":"@demo"}`
	call("write", write, true, "read")
	call("edit", edit, true, "read")
	check("old")
	call("read", read, false, "old")
	put("ext")
	call("write", write, true, "modified externally")
	check("ext")
	put("old")
	call("read", read, false, "old")
	if len(s.FileHistory().Checkpoints()) != 0 {
		t.Fatal("failed mutation left a checkpoint")
	}
	call("edit", edit, false, "")
	check("new")
	call("write", `{"path":"created","content":"created"}`, false, "")
	cps := s.FileHistory().Checkpoints()
	if len(cps) != 2 {
		t.Fatal(cps)
	}
	put("external")
	if _, err = s.RewindFiles(cps[0].ID); err == nil {
		t.Fatal("rewind clobbered external change")
	}
	check("external")
	created := filepath.Join(s.CWD(), "created")
	if _, err = os.Stat(created); err != nil {
		t.Fatal(err)
	}
	put("new")
	if err = s.SetBoundPermissions(t.Context(), permissions.ModePlan, false, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = s.RewindFiles(cps[0].ID); err == nil {
		t.Fatal("rewind in read-only mode")
	}
	check("new")
	if err = s.SetBoundPermissions(t.Context(), permissions.ModeBypassPermissions, false, nil); err != nil {
		t.Fatal(err)
	}
	if paths, err := s.RewindFiles(cps[0].ID); err != nil || len(paths) != 2 {
		t.Fatalf("rewind=%v err=%v", paths, err)
	}
	check("old")
	if _, err = os.Stat(created); !os.IsNotExist(err) {
		t.Fatal("created file still present")
	}
	call("write", write, false, "")
	backup := s.FileHistory().Checkpoints()[0].Files[file].BackupFile
	if err = s.NewSession(""); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(backup); !os.IsNotExist(err) {
		t.Fatal("old backup leaked")
	}
	call("write", write, true, "read")
}
