package runner

import (
	"slices"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/ai"
)

func TestTeamScopes(t *testing.T) {
	s, rt := testTeam(t, 0)
	s.Config.Agents.MaxDepth = 2
	s.Config.Agents.MaxAgents = 2
	s.Config.Agents.MaxRetained = 3
	ctx := t.Context()
	s.consented = true
	s.beginAgents(ctx)
	defer s.endAgents()
	if _, err := s.agentTool(ctx, "spawn_agent", arguments{Message: "delegate"}); err != nil {
		t.Fatal(err)
	}
	parent := rt.next(t)
	if !slices.Contains(parent.tools, "spawn_agent") {
		t.Fatal(parent.tools)
	}
	parent.reply(t, ai.ToolCall{ID: "nest", Name: "spawn_agent", Arguments: ai.JsonObject{"message": "nested"}})
	parent, child := rt.next(t), rt.next(t)
	if strings.HasSuffix(parent.id, "agent-2") {
		parent, child = child, parent
	}
	if slices.Contains(child.tools, "spawn_agent") || !strings.Contains(parent.body, "agent-2") {
		t.Fatalf("nested: %s %v", parent.body, child.tools)
	}
	if _, err := s.agentToolAs(ctx, "agent-2", "spawn_agent", arguments{Message: "deeper"}); err == nil {
		t.Fatal("depth limit bypass")
	}
	if _, err := s.agentTool(ctx, "spawn_agent", arguments{Message: "another"}); err == nil {
		t.Fatal("nested work not counted")
	}
	child.reply(t, ai.TextContent{Text: "ok nested"})
	parent.reply(t, ai.ToolCall{ID: "await", Name: "wait_agent", Arguments: ai.JsonObject{"id": "agent-2"}})
	parent = rt.next(t)
	if !strings.Contains(parent.body, "ok nested") {
		t.Fatal(parent.body)
	}
	if _, err := s.agentTool(ctx, "spawn_agent", arguments{Message: "another"}); err != nil {
		t.Fatal(err)
	}
	peer := rt.next(t)
	if _, err := s.agentToolAs(ctx, "agent-1", "close_agent", arguments{ID: "agent-3"}); err == nil {
		t.Fatal("closed sibling")
	}
	peer.reply(t, ai.TextContent{Text: "peer"})
	parent.reply(t, ai.TextContent{Text: "done"})
	for range 2 {
		if got, err := s.agentTool(ctx, "wait_agent", arguments{}); err != nil || strings.Contains(got, "agent-2") {
			t.Fatal(got, err)
		}
	}
	if _, err := s.agentTool(ctx, "spawn_agent", arguments{Message: "extra"}); err == nil {
		t.Fatal("retention limit ignored")
	}
	if _, err := s.agentTool(ctx, "close_agent", arguments{ID: "agent-3"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.agentTool(ctx, "spawn_agent", arguments{Message: "next"}); err != nil {
		t.Fatal(err)
	}
	rt.next(t).reply(t, ai.TextContent{Text: "done"})
}

func TestTeamPartialAndResume(t *testing.T) {
	s, rt := testTeam(t, 1)
	s.consented = true
	ctx := t.Context()
	s.beginAgents(ctx)
	defer s.endAgents()
	if _, err := s.agentTool(ctx, "spawn_agent", arguments{Message: "look"}); err != nil {
		t.Fatal(err)
	}
	rt.next(t).reply(t, ai.ToolCall{ID: "check", Name: "list_agents", Arguments: ai.JsonObject{}})
	if got, err := s.agentTool(ctx, "wait_agent", arguments{}); err != nil || !strings.Contains(got, "partial") {
		t.Fatal(got, err)
	}
	if _, err := s.agentTool(ctx, "followup_task", arguments{ID: "agent-1", Message: "continue"}); err != nil {
		t.Fatal(err)
	}
	rt.next(t).reply(t, ai.TextContent{Text: "finished"})
	if got, err := s.agentTool(ctx, "wait_agent", arguments{}); err != nil || !strings.Contains(got, "finished") {
		t.Fatal(got, err)
	}
}
