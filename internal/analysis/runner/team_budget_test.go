package runner

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/internal/analysis"
)

// Inspect what the loop actually sends to the worker, across concurrent
// siblings, multiple calls in one assistant response and subsequent requests.
func TestCodingMemberBudget(t *testing.T) {
	parent, rt := testTeam(t, 0)
	cfg := analysis.DefaultCodingConfig()
	cfg.Results.InlineTokenBudget, cfg.Results.BatchTokenBudget = 190, 290
	cfg.Agents.MaxAgents = 2
	s := NewCoding(Options{Config: cfg.Config, Runtime: rt}, parent.agent, CodingOptions{})
	ctx := t.Context()
	s.BeginCoding(ctx, parent.model, parent.model, ai.ThinkingOff, false)
	defer s.EndCoding()
	subject := strings.Repeat("资料", 42)
	if _, err := s.agentTool(ctx, "task_create", arguments{Subject: subject}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := s.agentTool(ctx, "spawn_agent", arguments{Message: "check tasks"}); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		c := rt.next(t)
		if err := c.stream.Push(ai.DoneEvent{Reason: ai.StopReasonToolUse, Message: &ai.AssistantMessage{
			Provider: "test", Model: "demo", StopReason: ai.StopReasonToolUse,
			Content: []ai.AssistantContentBlock{
				ai.ToolCall{ID: "first", Name: "task_list", Arguments: ai.JsonObject{}},
				ai.ToolCall{ID: "second", Name: "task_get", Arguments: ai.JsonObject{"id": "task-1"}},
			},
		}}); err != nil {
			t.Fatal(err)
		}
	}
	result := func(c teamCall, call string, limit int) (chunk, cursor string) {
		t.Helper()
		text := c.results[call]
		var page struct{ Chunk, Cursor string }
		if len(text) > limit || !utf8.ValidString(text) || json.Unmarshal([]byte(text), &page) != nil || page.Chunk == "" {
			t.Fatalf("%s output %d/%d: %q", call, len(text), limit, text)
		}
		return page.Chunk, page.Cursor
	}
	bodies := map[string]string{}
	for _, c := range []teamCall{rt.next(t), rt.next(t)} {
		chunk, cursor := result(c, "first", 190)
		_, next := result(c, "second", 290-len(c.results["first"]))
		if cursor == "" || next == "" || len(chunk) < 115 {
			t.Fatalf("missing pages in %s", c.id)
		}
		bodies[c.id] = chunk
		c.reply(t, ai.ToolCall{ID: "page-1", Name: "task_list", Arguments: ai.JsonObject{"cursor": cursor}})
	}
	pages := map[string]int{}
	for len(bodies) > 0 {
		c := rt.next(t)
		pages[c.id]++
		chunk, cursor := result(c, fmt.Sprintf("page-%d", pages[c.id]), 190)
		bodies[c.id] += chunk
		if cursor != "" {
			c.reply(t, ai.ToolCall{ID: fmt.Sprintf("page-%d", pages[c.id]+1), Name: "task_list", Arguments: ai.JsonObject{"cursor": cursor}})
			continue
		}
		var tasks []TeamTask
		if json.Unmarshal([]byte(bodies[c.id]), &tasks) != nil || len(tasks) != 1 || tasks[0].Subject != subject {
			t.Fatalf("incomplete tasks: %q", bodies[c.id])
		}
		delete(bodies, c.id)
		c.reply(t, ai.TextContent{Text: "ok"})
	}
	if s.remaining != cfg.Results.BatchTokenBudget {
		t.Fatal("spent parent budget")
	}
}

func TestMemberBudgetMail(t *testing.T) {
	s, rt := testTeam(t, 0)
	s.Config.Tools = append(s.Config.Tools, "read_mailbox", "task_create", "task_list")
	s.Config.Results.InlineTokenBudget, s.Config.Results.BatchTokenBudget = 150, 150
	s.consented = true
	ctx := t.Context()
	s.beginAgents(ctx)
	defer s.endAgents()
	if _, err := s.agentTool(ctx, "spawn_agent", arguments{Message: "inspect"}); err != nil {
		t.Fatal(err)
	}
	rt.next(t)
	tools := map[string]agent.AgentTool{}
	for _, v := range s.team.members["agent-1"].agent.Tools() {
		tools[v.Name()] = v
	}
	child := tools["read"].(tool).s
	run := func(name, body string) (string, error) {
		res, err := tools[name].Execute(ctx, name, json.RawMessage(body), nil)
		if err != nil {
			return "", err
		}
		return res.Content[0].(ai.TextContent).Text, nil
	}
	if err := os.WriteFile(filepath.Join(s.Root, "sample.log"), []byte(strings.Repeat("a", 200)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := run("read", `{"path":"sample.log"}`); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("日\n\t\"志", 42)
	if _, err := s.agentTool(ctx, "send_message", arguments{ID: "agent-1", Message: long}); err != nil {
		t.Fatal(err)
	}
	if _, err := run("read_mailbox", "{}"); err == nil {
		t.Error("exhausted budget swallowed unread mail")
	}
	if _, err := run("task_create", `{"subject":"oops"}`); err == nil {
		t.Error("mutated the board without space for a receipt")
	}
	snap := s.TeamSnapshot()
	if snap.Messages[0].Read || len(snap.Tasks) != 0 {
		t.Fatalf("unexpected side effects: %v", snap)
	}
	var body, cursor string
	for i := 0; i < 40; i++ {
		child.resetBudget()
		raw := "{}"
		if cursor != "" {
			raw = fmt.Sprintf(`{"cursor":%q}`, cursor)
		}
		text, err := run("read_mailbox", raw)
		var page struct{ Chunk, Cursor string }
		if err != nil || len(text) > 150 || !utf8.ValidString(text) || json.Unmarshal([]byte(text), &page) != nil || page.Chunk == "" {
			t.Fatalf("bad page %q %v", text, err)
		}
		body += page.Chunk
		cursor = page.Cursor
		if cursor == "" {
			break
		}
		if i == 0 {
			child.resetBudget()
			if _, err := run("read_mailbox", `{"cursor":"wrong"}`); err == nil {
				t.Fatal("accepted stale cursor")
			}
			if _, err := run("read_mailbox", "{}"); err == nil {
				t.Fatal("overwrote pending mail")
			}
		}
	}
	var messages []TeamMessage
	if json.Unmarshal([]byte(body), &messages) != nil || len(messages) != 1 || messages[0].Text != long || !s.TeamSnapshot().Messages[0].Read {
		t.Fatal("lost a partial message", body)
	}
	child.resetBudget()
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			text, err := run("task_create", `{"subject":"item","description":"`+strings.Repeat("z", 300)+`"}`)
			if err == nil && (!strings.Contains(text, `"id":"task-`) || !json.Valid([]byte(text)) || len(text) > 150) {
				t.Errorf("lost creation receipt: %q", text)
			}
		})
	}
	wg.Wait()
	if n := len(s.TeamSnapshot().Tasks); n == 0 || n >= 4 {
		t.Fatalf("expected bounded concurrent creates, got %d", n)
	}
}

func TestMemberBudgetWait(t *testing.T) {
	s, rt := testTeam(t, 0)
	s.Config.Agents.MaxAgents, s.Config.Agents.MaxDepth = 2, 2
	s.Config.Results.InlineTokenBudget, s.Config.Results.BatchTokenBudget = 170, 170
	s.consented = true
	ctx := t.Context()
	s.beginAgents(ctx)
	defer s.endAgents()
	if _, err := s.agentTool(ctx, "spawn_agent", arguments{Message: "inspect"}); err != nil {
		t.Fatal(err)
	}
	parent := rt.next(t)
	if _, err := s.agentToolAs(ctx, "agent-1", "spawn_agent", arguments{Message: "nested"}); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("evidence", 25)
	rt.next(t).reply(t, ai.TextContent{Text: long})
	var collected strings.Builder
	args := ai.JsonObject{}
	for i := 0; i < 10; i++ {
		id := fmt.Sprintf("wait-%d", i)
		parent.reply(t, ai.ToolCall{ID: id, Name: "wait_agent", Arguments: args})
		parent = rt.next(t)
		text := parent.results[id]
		var page resultPage
		if len(text) > 170 || json.Unmarshal([]byte(text), &page) != nil || page.Chunk == "" {
			t.Fatalf("invalid wait page: %q", text)
		}
		collected.WriteString(page.Chunk)
		if page.Cursor == "" {
			break
		}
		args = ai.JsonObject{"cursor": page.Cursor}
	}
	var got MemberInfo
	if json.Unmarshal([]byte(collected.String()), &got) != nil || got.ID != "agent-2" || got.Status != "completed" || got.Result != long {
		t.Fatalf("incomplete child result: %s", collected.String())
	}
	if _, err := s.agentToolAs(ctx, "agent-1", "wait_agent", arguments{TimeoutMS: 10}); err == nil || !strings.Contains(err.Error(), "no matching") {
		t.Fatalf("completion was not consumed exactly once: %v", err)
	}
	parent.reply(t, ai.TextContent{Text: "done"})
}
