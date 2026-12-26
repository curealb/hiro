package runner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/internal/analysis"
)

type testUI struct {
	allow         bool
	confirmations int
}

func (ui *testUI) Confirm(context.Context, string, string) (bool, error) {
	ui.confirmations++
	return ui.allow, nil
}
func (*testUI) Ask(_ context.Context, _ string, options []string) (string, error) {
	return options[0], nil
}

// Record the actual normalized wire inputs to a complete two-request turn.
type recordingRuntime struct {
	tools    [][]ai.ToolSchema
	requests []string
}

func (r *recordingRuntime) StreamSimple(_ context.Context, _ *ai.Model, req ai.Context, _ ...ai.StreamOptions) *ai.AssistantMessageEventStream {
	r.tools = append(r.tools, ai.GetCurrentTools(req.Messages))
	raw, _ := json.Marshal(req.Messages)
	r.requests = append(r.requests, string(raw))
	s := ai.NewAssistantMessageEventStream()
	answer := &ai.AssistantMessage{Provider: "test", Model: "mock", StopReason: ai.StopReasonStop, Content: []ai.AssistantContentBlock{ai.TextContent{Text: "done"}}}
	if len(r.requests) == 1 {
		answer.StopReason = ai.StopReasonToolUse
		answer.Content = []ai.AssistantContentBlock{ai.ToolCall{ID: "id", Name: "read", Arguments: ai.JsonObject{"path": "demo.log", "lines": 1}}}
	}
	_ = s.Push(ai.StartEvent{Partial: &ai.AssistantMessage{Provider: "test", Model: "mock", StopReason: ai.StopReasonPending}})
	_ = s.Push(ai.DoneEvent{Reason: answer.StopReason, Message: answer})
	return s
}

func TestAnalysisSession(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "demo.log"), []byte("selected line\nprivate rest\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ui := &testUI{}
	rt := &recordingRuntime{}
	cfg := analysis.DefaultConfig()
	s, err := New(Options{Root: root, Config: cfg, Skills: analysis.SkillCatalog{AgentDir: t.TempDir()},
		Model: &ai.Model{ID: "mock", ProviderMeta: ai.ProviderMetadata{ProviderID: "test"}}, Runtime: rt, UI: ui})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()
	if err := s.Prompt(ctx, "inspect demo.log", ""); err == nil || len(rt.requests) > 0 || len(s.Messages) > 0 {
		t.Fatal("declined turn reached model or history")
	}
	ui.allow = true
	if err := s.Prompt(ctx, "inspect demo.log", ""); err != nil {
		t.Fatal(err)
	}
	if len(rt.requests) != 2 || strings.Contains(rt.requests[0], "selected line") || !strings.Contains(rt.requests[1], "selected line") || strings.Contains(rt.requests[1], "private rest") || strings.Contains(rt.requests[1], root) {
		t.Fatalf("unexpected transcript %v", rt.requests)
	}
	if len(s.Messages) != 3 || s.Messages[1].Role != "tool" || s.Messages[2].Text != "done" {
		t.Fatalf("display: %+v", s.Messages)
	}
	if len(rt.tools[0]) != len(cfg.Tools) {
		t.Fatalf("unexpected tools: %d", len(rt.tools[0]))
	}
	for _, definition := range rt.tools[0] {
		if !slices.Contains(cfg.Tools, definition.Name) || definition.Description == "" {
			t.Fatalf("bad tool: %s", definition.Name)
		}
	}
	bad := cfg
	bad.Tools = []string{"bash"}
	if s.Configure(bad) == nil {
		t.Fatal("registered shell")
	}
	next := cfg
	next.Tools = []string{"load_skill"}
	next.Sandbox.MaxConcurrency = 7
	if err := s.Configure(next); err != nil {
		t.Fatal(err)
	}
	if s.Config.Sandbox != cfg.Sandbox {
		t.Fatal("session selection changed resource limits")
	}
	if _, err := s.Local(ctx, "read", json.RawMessage(`{"path":"demo.log"}`)); err == nil {
		t.Fatal("ran disabled tool")
	}
	if err := s.Prompt(ctx, "describe", "builtin:binary-overview"); err != nil {
		t.Fatal(err)
	}
	if ui.confirmations != 2 || len(rt.tools[2]) != 1 || rt.tools[2][0].Name != "load_skill" ||
		!strings.Contains(rt.requests[2], "二进制初查") || strings.Contains(rt.requests[0], "二进制初查") {
		t.Fatal("wrong session consent, tool or skill selection")
	}
	next.Tools = []string{}
	if err := s.Configure(next); err != nil {
		t.Fatal(err)
	}
	if err := s.Prompt(ctx, "describe", "builtin:binary-overview"); err == nil {
		t.Fatal("called disabled skill")
	}
	if err := s.Prompt(ctx, "finish", ""); err != nil || len(rt.tools[3]) != 0 {
		t.Fatalf("could not disable tools: %v", err)
	}
}

func TestAnalysisTools(t *testing.T) {
	cfg := analysis.DefaultConfig()
	cfg.Results.InlineTokenBudget = 8
	cfg.Results.BatchTokenBudget = 12
	s, err := New(Options{Root: t.TempDir(), Config: cfg, Skills: analysis.SkillCatalog{AgentDir: t.TempDir()}, UI: &testUI{}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()
	for _, tc := range []struct{ name, params, want string }{
		{"save_report", `{"name":"review.md","content":"Hi"}`, "review.md"},
		{"request_user_input", `{"question":"Choose","options":["yes","no"]}`, "yes"},
		{"update_plan", `{"plan":[{"step":"inspect","status":"in_progress"}]}`, "inspect"},
		{"load_skill", `{"id":"builtin:binary-overview"}`, "二进制初查"},
	} {
		text, err := s.Local(ctx, tc.name, json.RawMessage(tc.params))
		if err != nil || !strings.Contains(text, tc.want) {
			t.Errorf("%s: %q %v", tc.name, text, err)
		}
	}
	for _, tc := range []struct{ name, params string }{
		{"bash", `{}`}, {"read", `{"path":"../escape"}`},
		{"update_plan", `{"plan":[{"step":"x","status":"in_progress"},{"step":"y","status":"in_progress"}]}`},
		{"save_report", `{"name":"bad.sh","content":"no"}`},
		{"load_skill", `{"id":"codex:review"}`},
	} {
		if _, err := s.Local(ctx, tc.name, json.RawMessage(tc.params)); err == nil {
			t.Errorf("accepted %s: %s", tc.name, tc.params)
		}
	}
	if _, err := (tool{s, "load_skill"}).Execute(ctx, "", json.RawMessage(`{"id":"builtin:binary-overview"}`), nil); err == nil {
		t.Fatal("implicit skill invocation")
	}
	s.resetBudget()
	out, err := s.inline("abcdefghijk", "read")
	_, id, ok := strings.Cut(out, "read_artifact id=")
	if err != nil || !ok || !strings.HasPrefix(out, "abcdefgh\n") {
		t.Fatalf("spill: %q %v", out, err)
	}
	if text, _ := s.inline("123456", "read_artifact"); !strings.HasPrefix(text, "1234\n") {
		t.Fatalf("batch: %s", text)
	}
	result, err := s.Local(ctx, "read_artifact", json.RawMessage(`{"id":"`+strings.TrimSuffix(id, "]")+`"}`))
	if err != nil || !strings.Contains(result, "abcdefghijk") {
		t.Fatalf("artifact: %q %v", result, err)
	}
}
