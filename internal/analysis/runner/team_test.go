package runner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/internal/analysis"
)

type teamCall struct {
	id, body string
	tools    []string
	results  map[string]string
	stream   *ai.AssistantMessageEventStream
}

type teamRuntime chan teamCall

func (r teamRuntime) StreamSimple(ctx context.Context, _ *ai.Model, req ai.Context, options ...ai.StreamOptions) *ai.AssistantMessageEventStream {
	body, _ := json.Marshal(req.Messages)
	call := teamCall{id: options[0].SessionID, body: string(body), stream: ai.NewAssistantMessageEventStream()}
	call.results = make(map[string]string)
	for _, msg := range req.Messages {
		if result, ok := msg.(ai.ToolResultMessage); ok {
			call.results[result.ToolCallID] = ai.ContentText(result.Content)
		}
	}
	for _, schema := range ai.GetCurrentTools(req.Messages) {
		call.tools = append(call.tools, schema.Name)
	}
	select {
	case r <- call:
	case <-ctx.Done():
	}
	return call.stream
}

func (r teamRuntime) next(t *testing.T) teamCall {
	t.Helper()
	select {
	case call := <-r:
		return call
	case <-time.After(3 * time.Second):
		t.Fatal("missing model request")
		return teamCall{}
	}
}

func (c teamCall) reply(t *testing.T, block ai.AssistantContentBlock) {
	t.Helper()
	reason := ai.StopReasonStop
	if _, ok := block.(ai.ToolCall); ok {
		reason = ai.StopReasonToolUse
	}
	if err := c.stream.Push(ai.DoneEvent{Reason: reason, Message: &ai.AssistantMessage{
		Provider: "test", Model: "demo", StopReason: reason, Content: []ai.AssistantContentBlock{block}, Usage: ai.Usage{TotalTokens: 5},
	}}); err != nil {
		t.Fatal(err)
	}
}

func testTeam(t *testing.T, turns int) (*Session, teamRuntime) {
	t.Helper()
	cfg := analysis.DefaultConfig()
	cfg.Agents.MaxAgents = 1
	cfg.Agents.MaxDepth = 1
	cfg.Agents.MaxTurns = turns
	cfg.Sandbox.MaxConcurrency = 1
	cfg.Tools = []string{
		"spawn_agent", "list_agents", "send_message", "wait_agent", "interrupt_agent", "close_agent", "followup_task",
		"read", "search_files", "view_image", "load_skill", "request_user_input", "save_report",
		"exec_command", "write_stdin", "apply_patch",
	}
	rt := make(teamRuntime, 4)
	s, err := New(Options{Root: t.TempDir(), Skills: analysis.SkillCatalog{AgentDir: t.TempDir()}, Config: cfg,
		Runtime: rt, Model: &ai.Model{ID: "demo", ProviderMeta: ai.ProviderMetadata{ProviderID: "test"}}, UI: &testUI{allow: true}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, rt
}

func TestAnalysisTeam(t *testing.T) {
	t.Run("real loop only lends enabled sample tools", func(t *testing.T) {
		s, rt := testTeam(t, 4)
		if err := os.WriteFile(filepath.Join(s.Root, "sample.log"), []byte("only for child"), 0600); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		errCh := make(chan error, 1)
		go func() { defer close(errCh); errCh <- s.Prompt(ctx, "private parent question", "") }()
		defer func() { cancel(); <-errCh }()
		rt.next(t).reply(t, ai.ToolCall{ID: "a", Name: "spawn_agent", Arguments: ai.JsonObject{"message": "check log", "role": "log"}})
		parent, child := rt.next(t), rt.next(t)
		if child.id == s.ID {
			parent, child = child, parent
		}
		if !slices.Equal(child.tools, []string{"read", "search_files", "list_agents", "send_message"}) || strings.Contains(child.body, "private parent") || !strings.Contains(child.body, "check log") {
			t.Fatalf("child tools %v transcript %s", child.tools, child.body)
		}
		parent.reply(t, ai.ToolCall{ID: "b", Name: "wait_agent", Arguments: ai.JsonObject{"timeoutMs": 2000}})
		child.reply(t, ai.ToolCall{ID: "c", Name: "read", Arguments: ai.JsonObject{"path": "sample.log"}})
		call := rt.next(t)
		if !strings.Contains(call.body, "only for child") {
			t.Fatalf("sample read: %s", call.body)
		}
		call.reply(t, ai.TextContent{Text: "verified"})
		call = rt.next(t)
		if !strings.Contains(call.body, "verified") || strings.Contains(call.body, "only for child") {
			t.Fatalf("delegation: %s", call.body)
		}
		call.reply(t, ai.TextContent{Text: "done"})
		if err := <-errCh; err != nil {
			t.Fatal(err)
		}
	})

	t.Run("steering followup and quotas", func(t *testing.T) {
		s, rt := testTeam(t, 3)
		s.Config.Agents.MaxTotalTurns = 3
		ctx := t.Context()
		s.beginAgents(ctx)
		defer s.endAgents()
		if _, err := s.agentTool(ctx, "spawn_agent", arguments{Message: "no"}); err == nil {
			t.Fatal("unapproved request")
		}
		s.consented = true
		call := func(name string, a arguments) string {
			t.Helper()
			text, err := s.agentTool(ctx, name, a)
			if err != nil {
				t.Fatal(name, err)
			}
			return text
		}
		var first MemberInfo
		if err := json.Unmarshal([]byte(call("spawn_agent", arguments{Message: "first"})), &first); err != nil {
			t.Fatal(err)
		}
		request := rt.next(t)
		if _, err := s.agentTool(ctx, "spawn_agent", arguments{Message: "extra"}); err == nil {
			t.Fatal("ignored maxAgents")
		}
		if !strings.Contains(call("list_agents", arguments{}), first.ID) || !strings.Contains(call("wait_agent", arguments{TimeoutMS: 1}), "timeout") {
			t.Fatal("running task not visible")
		}
		call("send_message", arguments{ID: first.ID, Message: "redirected"})
		request.reply(t, ai.TextContent{Text: "initial"})
		steered := rt.next(t)
		if !strings.Contains(steered.body, "redirected") {
			t.Fatal("steering message lost")
		}
		steered.reply(t, ai.TextContent{Text: "corrected"})
		if !strings.Contains(call("wait_agent", arguments{}), "corrected") {
			t.Fatal("missing answer")
		}
		call("followup_task", arguments{ID: first.ID, Message: "more"})
		follow := rt.next(t)
		if !strings.Contains(follow.body, "corrected") || !strings.Contains(follow.body, "more") {
			t.Fatal("lost earlier context")
		}
		follow.reply(t, ai.TextContent{Text: "finished"})
		if !strings.Contains(call("wait_agent", arguments{ID: first.ID}), "finished") {
			t.Fatal("missing followup")
		}
		call("close_agent", arguments{ID: first.ID})
		if call("list_agents", arguments{}) != "[]" {
			t.Fatal("closed worker retained")
		}
		if _, err := s.agentTool(ctx, "spawn_agent", arguments{Message: "more"}); err == nil {
			t.Fatal("escaped aggregate turn budget")
		}
	})

	t.Run("interrupt drain and revoke", func(t *testing.T) {
		s, rt := testTeam(t, 4)
		s.Config.Agents.MaxAgents = 2
		ctx := t.Context()
		s.consented = true
		s.beginAgents(ctx)
		if _, err := s.agentTool(ctx, "spawn_agent", arguments{Message: "wait"}); err != nil {
			t.Fatal(err)
		}
		rt.next(t)
		if _, err := s.agentTool(ctx, "spawn_agent", arguments{Message: "independent"}); err != nil {
			t.Fatal(err)
		}
		rt.next(t).reply(t, ai.TextContent{Text: "first available"})
		if text, err := s.agentTool(ctx, "wait_agent", arguments{}); err != nil || !strings.Contains(text, "first available") {
			t.Fatalf("wait any: %s %v", text, err)
		}
		if text, err := s.agentTool(ctx, "interrupt_agent", arguments{ID: "agent-1"}); err != nil || !strings.Contains(text, "cancelled") {
			t.Fatalf("interrupt: %s %v", text, err)
		}
		if _, err := s.agentTool(ctx, "followup_task", arguments{ID: "agent-1", Message: "continue"}); err != nil {
			t.Fatal(err)
		}
		rt.next(t)
		s.endAgents()
		s.beginAgents(ctx)
		if text, err := s.agentTool(ctx, "list_agents", arguments{}); err != nil || !strings.Contains(text, "cancelled") {
			t.Fatalf("parent ended: %s %v", text, err)
		}
		s.endAgents()
		cfg := s.Config
		cfg.Tools = []string{}
		if err := s.Configure(cfg); err != nil || len(s.team.members) != 0 {
			t.Fatal("configuration retained delegated agents")
		}
	})
}

func TestCodingTeam(t *testing.T) {
	parent, rt := testTeam(t, 4)
	parent.resetBudget()
	ctx := t.Context()
	if err := os.WriteFile(filepath.Join(parent.Root, "example"), []byte("child content"), 0600); err != nil {
		t.Fatal(err)
	}
	var snapshots [][]MemberInfo
	var tokens atomic.Int64
	config := analysis.DefaultConfig()
	config.Agents.MaxAgents = 3
	s := NewCoding(Options{Root: parent.Root, Config: config, Runtime: rt}, parent.agent, CodingOptions{
		ChildTools: func() []agent.AgentTool {
			return []agent.AgentTool{tool{parent, "read"}, tool{parent, "write"}, tool{parent, "bash"}, tool{parent, "spawn_agent"}}
		},
		ChildBefore: []agent.BeforeToolCallHook{func(_ context.Context, _, name string, _ json.RawMessage) agent.ToolCallHookResult {
			return agent.ToolCallHookResult{Block: name == "write", Reason: "parent denied"}
		}},
		ChildAfter: []agent.AfterToolCallHook{func(_ context.Context, _, name string, _ json.RawMessage, result agent.AgentToolResult) agent.AfterToolCallResult {
			if name == "read" && !result.IsError {
				return agent.AfterToolCallResult{Content: []ai.ToolResultMessageContent{ai.TextContent{Text: "parent filtered"}}}
			}
			return agent.AfterToolCallResult{}
		}},
		Progress: func(list []MemberInfo) { snapshots = append(snapshots, list) },
		Usage: func(id, provider, model string, usage ai.Usage) {
			if id == "" || provider != "test" || model != "demo" {
				t.Errorf("incorrect usage attribution: %q %q %q", id, provider, model)
			}
			tokens.Add(int64(usage.TotalTokens))
		},
	})
	s.BeginCoding(ctx, parent.model, parent.model, ai.ThinkingOff, false)
	t.Cleanup(s.EndCoding)
	call := func(name string, a arguments) string {
		t.Helper()
		text, err := s.agentTool(ctx, name, a)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return text
	}
	for _, role := range []string{"explore", "plan", "worker"} {
		call("spawn_agent", arguments{Role: role, Message: "task-" + role})
	}
	if _, err := s.agentTool(ctx, "spawn_agent", arguments{Message: "extra"}); err == nil {
		t.Fatal("fourth child exceeded the limit")
	}
	// Hold every response until all three model calls have arrived.
	calls := map[string]teamCall{}
	for range 3 {
		c := rt.next(t)
		id := strings.TrimPrefix(c.id, s.ID+"-")
		role := map[string]string{"agent-1": "explore", "agent-2": "plan", "agent-3": "worker"}[id]
		want := []string{"read"}
		if role == "worker" {
			want = append(want, "write", "bash")
		}
		if role == "" || !slices.Equal(c.tools, want) || !strings.Contains(c.body, "task-"+role) || strings.Count(c.body, "task-") != 1 {
			t.Fatalf("child %q tools %v transcript %s", c.id, c.tools, c.body)
		}
		calls[id] = c
	}
	calls["agent-3"].reply(t, ai.ToolCall{ID: "w", Name: "write", Arguments: ai.JsonObject{}})
	denied := rt.next(t)
	if !strings.Contains(denied.body, "parent denied") {
		t.Fatal(denied.body)
	}
	calls["agent-3"] = denied
	calls["agent-1"].reply(t, ai.ToolCall{ID: "r", Name: "read", Arguments: ai.JsonObject{"path": "example"}})
	filtered := rt.next(t)
	if !strings.Contains(filtered.body, "parent filtered") || strings.Contains(filtered.body, "child content") {
		t.Fatal(filtered.body)
	}
	calls["agent-1"] = filtered
	for _, id := range []string{"agent-3", "agent-1", "agent-2"} {
		calls[id].reply(t, ai.TextContent{Text: "result-" + id})
		var info MemberInfo
		if err := json.Unmarshal([]byte(call("wait_agent", arguments{TimeoutMS: 2000})), &info); err != nil || info.ID != id || info.Status != "completed" || info.Result != "result-"+id {
			t.Fatalf("wait any: %+v %v", info, err)
		}
	}
	if tokens.Load() != 25 {
		t.Fatalf("usage: %d", tokens.Load())
	}
	last := snapshots[len(snapshots)-1]
	if len(last) != 3 || last[0].Task != "task-explore" || last[0].Model != "test/demo" || last[0].Turns != 2 || last[0].Result != "result-agent-1" ||
		!slices.ContainsFunc(snapshots, func(list []MemberInfo) bool {
			return len(list) == 3 && list[0].Status == "running" && list[0].Tool == "read"
		}) {
		t.Fatalf("progress: %+v", snapshots)
	}
	call("close_agent", arguments{ID: "agent-1"})
	call("spawn_agent", arguments{Message: "reused slot"})
	rt.next(t)
	s.EndCoding()
	last = snapshots[len(snapshots)-1]
	if len(last) != 3 || last[2].Status != "cancelled" || last[2].ID != "agent-4" {
		t.Fatalf("parent ended: %+v", last)
	}
	s.BeginCoding(ctx, parent.model, parent.model, ai.ThinkingOff, true)
	if len(snapshots[len(snapshots)-1]) != 0 {
		t.Fatal("stale team after reset")
	}
}
