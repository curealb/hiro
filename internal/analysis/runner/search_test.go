package runner

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/coding/extension/builtin/toolsearch"
	"github.com/Pi-in-Go/PiG/internal/analysis"
	"github.com/Pi-in-Go/PiG/internal/toolcatalog"
)

func TestAnalysisToolSearch(t *testing.T) {
	cfg := analysis.DefaultConfig()
	cfg.ToolSearch = "true"
	cfg.Tools = []string{"read", "save_report", "spawn_agent", "wait_agent", "search_files", "load_skill"}
	cfg.Skills.Enabled = []string{"builtin:binary-overview"}
	cfg.Agents.MaxDepth = 1
	rt := make(teamRuntime, 4)
	ui := &testUI{allow: true}
	s, err := New(Options{Root: t.TempDir(), Skills: analysis.SkillCatalog{AgentDir: t.TempDir()}, Config: cfg,
		Runtime: rt, Model: &ai.Model{ID: "demo", ProviderMeta: ai.ProviderMetadata{ProviderID: "test"}},
		UI: ui, Search: toolsearch.Search})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx, cancel := context.WithCancel(t.Context())
	// Explicit offline calls do not depend on model discovery.
	if _, err := s.Local(ctx, "search_files", json.RawMessage(`{"query":"offline"}`)); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { defer close(done); done <- s.Prompt(ctx, "check", "") }()
	defer func() { cancel(); <-done }()
	initial := rt.next(t)
	if !slices.Equal(initial.tools, []string{"read", "save_report", "spawn_agent", "wait_agent", "tool_search"}) ||
		!strings.Contains(initial.body, "load_skill") || strings.Contains(initial.body, "builtin:binary-overview") {
		t.Fatalf("unexpected first request %v: %s", initial.tools, initial.body)
	}
	initial.reply(t, ai.ToolCall{ID: "find", Name: toolcatalog.Name, Arguments: ai.JsonObject{"query": "select:load_skill,bash"}})
	loaded := rt.next(t)
	if !slices.Equal(loaded.tools, append(initial.tools, "load_skill")) ||
		!strings.Contains(loaded.body, "builtin:binary-overview") || strings.Contains(loaded.body, "builtin:log-analysis") {
		t.Fatalf("unexpected selected tools %v: %s", loaded.tools, loaded.body)
	}
	ui.allow = false
	loaded.reply(t, ai.ToolCall{ID: "skill", Name: "load_skill", Arguments: ai.JsonObject{"id": "builtin:binary-overview"}})
	denied := rt.next(t)
	if ui.confirmations != 2 || !strings.Contains(denied.body, errDeclined.Error()) || strings.Contains(denied.body, "二进制初查") {
		t.Fatalf("skill consent bypassed: %s", denied.body)
	}
	denied.reply(t, ai.ToolCall{ID: "spawn", Name: "spawn_agent", Arguments: ai.JsonObject{"message": "look around"}})
	parent, child := rt.next(t), rt.next(t)
	if child.id == s.ID {
		parent, child = child, parent
	}
	if !slices.Equal(child.tools, []string{"read", "tool_search"}) || strings.Contains(child.body, "save_report") ||
		strings.Contains(child.body, "load_skill") || strings.Contains(child.body, "spawn_agent") {
		t.Fatalf("child received out-of-scope tools: %s", child.body)
	}
	parent.reply(t, ai.ToolCall{ID: "wait", Name: "wait_agent", Arguments: ai.JsonObject{"id": "agent-1"}})
	child.reply(t, ai.ToolCall{ID: "discover", Name: toolcatalog.Name, Arguments: ai.JsonObject{"query": "select:save_report,search_files"}})
	child = rt.next(t)
	if !slices.Equal(child.tools, []string{"read", "tool_search", "search_files"}) {
		t.Fatalf("child tool scope: %v", child.tools)
	}
	child.reply(t, ai.TextContent{Text: "finished"})
	parent = rt.next(t)
	if !strings.Contains(parent.body, "finished") || !slices.Equal(parent.tools, loaded.tools) {
		t.Fatalf("child discovery affected parent: %v", parent.tools)
	}
	parent.reply(t, ai.TextContent{Text: "done"})
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	cfg.ToolSearch = "false"
	if err := s.Configure(cfg); err != nil || len(s.agent.Tools()) != len(cfg.Tools) || s.agent.Tools()[5].Name() != "load_skill" {
		t.Fatalf("failed to restore eager declarations: %v", err)
	}
}

func TestCodingMemberToolSearch(t *testing.T) {
	parent, rt := testTeam(t, 4)
	cfg := analysis.DefaultCodingConfig()
	cfg.ToolSearch = "true"
	cfg.Agents.MaxDepth = 1
	cfg.Agents.MaxAgents = 2
	s := NewCoding(Options{Config: cfg.Config, Runtime: rt, Search: toolsearch.Search}, parent.agent, CodingOptions{
		ChildTools: func() []agent.AgentTool {
			return []agent.AgentTool{tool{parent, "read"}, tool{parent, "write"}}
		},
		Enabled: func(name string) bool { return name != "task_get" },
	})
	ctx := t.Context()
	s.BeginCoding(ctx, parent.model, parent.model, ai.ThinkingOff, false)
	defer s.EndCoding()
	spawn := func() teamCall {
		t.Helper()
		if _, err := s.agentTool(ctx, "spawn_agent", arguments{Message: "inspect", Role: "explore"}); err != nil {
			t.Fatal(err)
		}
		c := rt.next(t)
		if !slices.Equal(c.tools, []string{"read", "tool_search"}) || strings.Contains(c.body, "task_get") {
			t.Fatalf("unexpected initial child capabilities: %s", c.body)
		}
		return c
	}
	c := spawn()
	c.reply(t, ai.ToolCall{ID: "find", Name: toolcatalog.Name, Arguments: ai.JsonObject{"query": "select:list_agents,task_get,write,spawn_agent"}})
	c = rt.next(t)
	if !slices.Equal(c.tools, []string{"read", "tool_search", "list_agents"}) {
		t.Fatalf("discovery exceeded child scope: %v", c.tools)
	}
	c.reply(t, ai.ToolCall{ID: "list", Name: "list_agents", Arguments: ai.JsonObject{}})
	c = rt.next(t)
	if !strings.Contains(c.body, "running") {
		t.Fatalf("loaded tool did not execute: %s", c.body)
	}
	c.reply(t, ai.TextContent{Text: "done"})
	spawn().reply(t, ai.TextContent{Text: "done"})
}

func TestConcurrentToolSearch(t *testing.T) {
	s, _ := testTeam(t, 1)
	s.search = toolsearch.Search
	cfg := s.Config
	cfg.ToolSearch = "true"
	cfg.Tools = []string{"search_files", "update_plan"}
	if err := s.Configure(cfg); err != nil {
		t.Fatal(err)
	}
	search := s.agent.Tools()[0]
	var wg sync.WaitGroup
	for _, name := range []string{"search_files", "update_plan", "search_files"} {
		wg.Go(func() {
			args, _ := json.Marshal(map[string]string{"query": name})
			if _, err := search.Execute(t.Context(), "", args, nil); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	got := s.agent.Tools()
	if len(got) != 3 || got[1].Name() == got[2].Name() {
		t.Fatal("concurrent discovery lost or duplicated a tool")
	}
	cfg.Tools = []string{}
	if err := s.Configure(cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := search.Execute(t.Context(), "", json.RawMessage(`{"query":"update_plan"}`), nil); err != nil || len(s.agent.Tools()) != 0 {
		t.Fatal("an old search re-enabled a disabled tool")
	}
}
