// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/internal/codingagent/memory"
	"github.com/Pi-in-Go/PiG/internal/codingagent/subagent"
)

func fullOptions(t *testing.T) options {
	t.Helper()
	if out, err := exec.Command("bwrap", "--ro-bind", "/", "/", "--unshare-net", "--", "/bin/true").CombinedOutput(); err != nil {
		if os.Getenv("PIG_REQUIRE_BWRAP") == "1" {
			t.Fatalf("bwrap: %v %s", err, out)
		}
		t.Skipf("requires bwrap: %v %s", err, out)
	}
	o := fauxOptions(t)
	o.strategy = "full"
	o.cwd = t.TempDir()
	o.metricsPath = filepath.Join(t.TempDir(), "metrics.json")
	return o
}

func openFull(t *testing.T, o options) *trial {
	t.Helper()
	root, err := os.MkdirTemp(o.projectRoot, "test-full-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	s, err := newSession(t.Context(), o, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close(); s.Services().Close() })
	return s
}

// Script only provider responses. Session performs validation, tool dispatch,
// approvals, file I/O and usage accounting through its normal execution loop.
func scripted(t *testing.T, checkTools bool, calls ...ai.ToolCall) agent.StreamFn {
	i := 0
	return func(_ context.Context, m *ai.Model, tc ai.TranscriptContext, _ ai.StreamOptions) (*ai.AssistantMessageEventStream, error) {
		if checkTools && i == 0 {
			var names []string
			for _, tool := range ai.GetCurrentTools(tc.Messages()) {
				names = append(names, tool.Name)
			}
			if !slices.Equal(names, fullTools) {
				t.Errorf("model saw tools %v", names)
			}
		}
		msg := ai.AssistantMessage{
			Provider: m.ProviderMeta.ProviderID, Model: m.ID,
			Usage:      ai.Usage{Input: 10, Output: 2, TotalTokens: 12},
			StopReason: ai.StopReasonStop,
			Content:    []ai.AssistantContentBlock{ai.TextContent{Text: "done"}},
		}
		if i < len(calls) {
			msg.StopReason = ai.StopReasonToolUse
			msg.Content = []ai.AssistantContentBlock{calls[i]}
		}
		i++
		stream := ai.NewAssistantMessageEventStream()
		_ = stream.Push(ai.DoneEvent{Reason: msg.StopReason, Message: &msg})
		stream.End()
		return stream, nil
	}
}

func drive(t *testing.T, s *trial, calls ...ai.ToolCall) {
	t.Helper()
	s.Agent().SetStreamFunction(scripted(t, true, calls...))
	if got, err := send(t.Context(), s, "exercise tools"); err != nil || got != "done" {
		t.Fatalf("send: %q, %v", got, err)
	}
}

func writeCall(id, path, content string) ai.ToolCall {
	return ai.ToolCall{ID: id, Name: "write", Arguments: ai.JsonObject{"path": path, "content": content}}
}

func checkFile(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != want {
		t.Fatalf("%s: got %q (%v), want %q", path, data, err, want)
	}
}

func TestFullPlanAndApprovals(t *testing.T) {
	o := fullOptions(t)
	o.planApprovals = "reject,approve"
	o.toolApprovals = "allow_session,deny,cancel,allow_once"
	s := openFull(t, o)
	plan := s.PlanModeController().Status().PlanFile
	file := filepath.Join(o.cwd, "target")
	drive(t, s, writeCall("initial", "target", "initial"),
		ai.ToolCall{ID: "enter", Name: "enter_plan_mode", Arguments: ai.JsonObject{}},
		writeCall("blocked", "target", "wrong"),
		writeCall("draft", plan, "first"),
		ai.ToolCall{ID: "reject", Name: "exit_plan_mode", Arguments: ai.JsonObject{}},
		writeCall("blocked-again", "target", "wrong"))
	checkFile(t, file, "initial")
	checkFile(t, plan, "first")
	if !s.PlanModeController().Status().Active {
		t.Fatal("left plan mode after rejection")
	}
	drive(t, s, writeCall("revise", plan, "revised"),
		ai.ToolCall{ID: "approve", Name: "exit_plan_mode", Arguments: ai.JsonObject{}},
		writeCall("cached", "target", "approved"),
		writeCall("deny", "denied", "bad"), writeCall("cancel", "cancelled", "bad"),
		writeCall("once", "once", "ok"), writeCall("exhausted", "once", "bad"))
	checkFile(t, file, "approved")
	checkFile(t, plan, "revised")
	checkFile(t, filepath.Join(o.cwd, "once"), "ok")
	for _, p := range []string{"denied", "cancelled"} {
		if _, err := os.Stat(filepath.Join(o.cwd, p)); !os.IsNotExist(err) {
			t.Errorf("unexpected write %s: %v", p, err)
		}
	}
	m := s.metrics.report(s, nil).Mechanisms
	counts := map[string]int{}
	for _, d := range m.Decisions {
		if d.Blocked {
			counts[d.Source]++
		}
	}
	if !slices.Equal(m.Plans, []bool{false, true}) || counts["mode"] != 2 || counts["prompt_deny"] != 2 || counts["prompt_error"] != 1 || m.Checkpoints != 5 {
		t.Fatalf("decisions: %+v", m)
	}
}

func TestFullEditConflictAndRewind(t *testing.T) {
	o := fullOptions(t)
	s := openFull(t, o)
	path := filepath.Join(o.cwd, "file")
	if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	read := ai.ToolCall{ID: "read1", Name: "read", Arguments: ai.JsonObject{"path": "file"}}
	drive(t, s, writeCall("unread", "file", "bad"), read)
	checkFile(t, path, "old")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	drive(t, s, writeCall("stale", "file", "bad"))
	checkFile(t, path, "new")
	read.ID = "read2"
	drive(t, s, read, ai.ToolCall{ID: "edit1", Name: "edit", Arguments: ai.JsonObject{"path": "file", "edits": []any{ai.JsonObject{"oldText": "new", "newText": "fixed"}}}})
	checkFile(t, path, "fixed")
	m := s.metrics.report(s, nil).Mechanisms
	if _, err := s.RewindFiles("edit1"); err != nil {
		t.Fatal(err)
	}
	checkFile(t, path, "new")
	blocked := 0
	for _, d := range m.Decisions {
		if d.Source == "edit_guard" && d.Blocked {
			blocked++
		}
	}
	if blocked != 2 || m.Checkpoints != 1 {
		t.Fatalf("edit guard: %+v", m)
	}
}

func TestFullSubagent(t *testing.T) {
	o := fullOptions(t)
	o.toolApprovals = "allow_once,deny,allow_once,allow_once"
	o.childStream = scripted(t, false, writeCall("denied", "denied", "bad"), writeCall("unread", "existing", "bad"), writeCall("ok", "created", "ok"))
	s := openFull(t, o)
	path := filepath.Join(o.cwd, "existing")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	drive(t, s, ai.ToolCall{ID: "delegate", Name: "subagent", Arguments: ai.JsonObject{"description": "write files", "prompt": "exercise guards"}})
	r := s.metrics.report(s, nil)
	if r.Usage.Subagent.Total != 48 || r.Usage.Main.Total != 24 || r.Usage.Total.Total != 72 {
		t.Fatalf("usage %+v, decisions %+v", r.Usage, r.Mechanisms)
	}
	checkFile(t, path, "original")
	checkFile(t, filepath.Join(o.cwd, "created"), "ok")
	if _, err := os.Stat(filepath.Join(o.cwd, "denied")); !os.IsNotExist(err) {
		t.Fatalf("denied file: %v", err)
	}
}

func TestFullBackgroundDrain(t *testing.T) {
	o := fullOptions(t)
	release := make(chan struct{})
	stub := scripted(t, false)
	o.childStream = func(ctx context.Context, m *ai.Model, tc ai.TranscriptContext, opts ai.StreamOptions) (*ai.AssistantMessageEventStream, error) {
		select {
		case <-release:
			return stub(ctx, m, tc, opts)
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	s := openFull(t, o)
	drive(t, s, ai.ToolCall{ID: "launch", Name: "subagent", Arguments: ai.JsonObject{"description": "wait locally", "prompt": "wait", "run_in_background": true}})
	close(release)
	if err := finishSession(s, o.memoryWait); err != nil {
		t.Fatal(err)
	}
	r := s.metrics.report(s, nil)
	if !slices.Equal(r.Mechanisms.Background, []subagent.TaskStatus{subagent.TaskCompleted}) || r.Usage.Subagent.Total != 12 || r.Usage.Total.Total != 36 {
		t.Fatalf("background: %+v %+v", r.Mechanisms, r.Usage)
	}
}

func TestFullSandboxAndProxy(t *testing.T) {
	t.Setenv("DEEPSEEK_API_KEY", "dummy")
	o := fullOptions(t)
	outside := filepath.Join(t.TempDir(), "protected")
	if err := os.WriteFile(outside, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	s := openFull(t, o)
	cmd := fmt.Sprintf("test -z \"$DEEPSEEK_API_KEY\" && printf allowed > inside; printf bad > %q", outside)
	drive(t, s, ai.ToolCall{ID: "bash", Name: "bash", Arguments: ai.JsonObject{"command": cmd}})
	checkFile(t, filepath.Join(o.cwd, "inside"), "allowed")
	checkFile(t, outside, "original")
	m := s.metrics.report(s, nil).Mechanisms
	if m.Bash != 1 || len(m.Decisions) != 1 || m.Decisions[0].Source != "sandbox" {
		t.Fatalf("sandbox: %+v", m)
	}

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { hits.Add(1); io.WriteString(w, "ok") }))
	defer srv.Close()
	o.proxyDomains = "127.0.0.1"
	p := openFull(t, o)
	denied := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
	cmd = fmt.Sprintf("curl --noproxy '' -fsS %q > allowed && curl --noproxy '' -s -o /dev/null -w '%%{http_code}' %q > status", srv.URL, denied)
	drive(t, p, ai.ToolCall{ID: "proxy", Name: "bash", Arguments: ai.JsonObject{"command": cmd}})
	checkFile(t, filepath.Join(o.cwd, "allowed"), "ok")
	checkFile(t, filepath.Join(o.cwd, "status"), "403")
	if hits.Load() != 1 || p.metrics.report(p, nil).Mechanisms.ProxyBlocks != 1 {
		t.Fatalf("proxy: hits=%d", hits.Load())
	}
}

func TestFullMemoryAcrossSessions(t *testing.T) {
	o := fullOptions(t)
	o.projectRoot = t.TempDir()
	s := openFull(t, o)
	s.SetMemoryCompleter(memory.ExtractCompleterFunc(func(_ context.Context, system, _ string) (string, error) {
		if strings.Contains(system, "rolling session-memory") {
			return "# Current State\nsession-only", nil
		}
		return `{"memories":[{"filename":"fact.md","name":"Fact","type":"project","description":"project-only","body":"shared fact"}]}`, nil
	}))
	if _, err := send(t.Context(), s, strings.Repeat("a", 42000)+" What is 20+22?"); err != nil {
		t.Fatal(err)
	}
	if err := finishSession(s, o.memoryWait); err != nil {
		t.Fatal(err)
	}
	if notes, ok, err := s.ReadSessionMemory(); err != nil || !ok || !strings.Contains(notes, "session-only") {
		t.Fatalf("notes %q %v", notes, err)
	}
	if jobs := s.metrics.report(s, nil).MemoryJobs; len(jobs) != 2 || jobs[0].Status != "updated" || jobs[1].Status != "updated" {
		t.Fatalf("jobs %+v", jobs)
	}
	for _, same := range []bool{true, false} {
		if !same {
			o.cwd = t.TempDir()
		}
		nextSession := openFull(t, o)
		if _, ok, err := nextSession.ReadSessionMemory(); ok || err != nil {
			t.Fatalf("session leak %v %v", ok, err)
		}
		stub := scripted(t, true)
		nextSession.Agent().SetStreamFunction(func(ctx context.Context, m *ai.Model, tc ai.TranscriptContext, opts ai.StreamOptions) (*ai.AssistantMessageEventStream, error) {
			prompt := ai.GetCurrentSystemPrompt(tc.Messages())
			if strings.Contains(prompt, "project-only") != same || strings.Contains(prompt, "session-only") {
				t.Errorf("wrong memory in model request, same project=%v", same)
			}
			return stub(ctx, m, tc, opts)
		})
		if _, err := send(t.Context(), nextSession, "check"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFullJSONL(t *testing.T) {
	o := fullOptions(t)
	var out strings.Builder
	if err := run(t.Context(), o, strings.NewReader("{\"prompt\":\"What is 20+22?\"}\n"), &out); err != nil {
		t.Fatal(err)
	}
	var r reply
	if err := json.Unmarshal([]byte(out.String()), &r); err != nil || r.Strategy != "full" {
		t.Fatalf("reply %v %v", r, err)
	}
	data, err := os.ReadFile(o.metricsPath)
	if err != nil {
		t.Fatal(err)
	}
	var report taskReport
	if err := json.Unmarshal(data, &report); err != nil || report.Mechanisms == nil || report.Strategy != "full" || report.Status != "ok" {
		t.Fatalf("report %s %v", data, err)
	}
}

func TestFullBackgroundTimeout(t *testing.T) {
	o := fullOptions(t)
	o.childStream = func(ctx context.Context, _ *ai.Model, _ ai.TranscriptContext, _ ai.StreamOptions) (*ai.AssistantMessageEventStream, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	s := openFull(t, o)
	drive(t, s, ai.ToolCall{ID: "launch", Name: "subagent", Arguments: ai.JsonObject{"description": "wait locally", "prompt": "wait", "run_in_background": true}})
	err := finishSession(s, 100*time.Millisecond)
	r := s.metrics.report(s, err)
	if !errors.Is(err, context.DeadlineExceeded) || r.Status != "timeout" || !slices.Equal(r.Mechanisms.Background, []subagent.TaskStatus{subagent.TaskCancelled}) {
		t.Fatalf("error %v, status %s, tasks %v", err, r.Status, r.Mechanisms.Background)
	}
}

func TestFullInvalidOptions(t *testing.T) {
	o := fauxOptions(t)
	o.toolApprovals = "allow_once"
	check := func(want string) {
		t.Helper()
		var out strings.Builder
		err := run(t.Context(), o, strings.NewReader(`{"prompt":"test"}`), &out)
		if err == nil || !strings.Contains(err.Error(), want) || out.Len() != 0 {
			t.Fatalf("want %q before first reply, got %v %q", want, err, out.String())
		}
	}
	check("require -strategy full")
	o.strategy = "full"
	o.projectRoot = t.TempDir()
	check("requires -cwd")
	o.cwd = t.TempDir()
	o.planApprovals = "accept"
	check("invalid approval")
	o.planApprovals = ""
	t.Setenv("PATH", t.TempDir())
	check("requires working bwrap")
}
