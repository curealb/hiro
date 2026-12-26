package runner

import (
	"github.com/Pi-in-Go/PiG/ai"
	"strings"
	"testing"
)

func TestTeamMail(t *testing.T) {
	s, rt := testTeam(t, 0)
	s.Config.Tools = append(s.Config.Tools, "read_mailbox")
	s.Config.Agents.MaxAgents = 2
	ctx := t.Context()
	s.consented = true
	s.beginAgents(ctx)
	defer s.endAgents()
	call := func(actor, name string, a arguments) string {
		t.Helper()
		text, err := s.agentToolAs(ctx, actor, name, a)
		if err != nil {
			t.Fatal(name, err)
		}
		return text
	}
	call(leadID, "spawn_agent", arguments{Message: "first"})
	a := rt.next(t)
	call(leadID, "spawn_agent", arguments{Message: "second"})
	b := rt.next(t)
	a.reply(t, ai.ToolCall{ID: "send", Name: "send_message", Arguments: ai.JsonObject{"message": "private A to B", "id": "agent-2"}})
	a = rt.next(t)
	if !strings.Contains(a.body, "message queued") {
		t.Fatal(a.body)
	}
	if got := call(leadID, "read_mailbox", arguments{}); got != "[]" {
		t.Fatal("private message leaked", got)
	}
	if _, err := s.agentToolAs(ctx, "agent-1", "send_message", arguments{ID: "agent-1", Message: "self"}); err == nil {
		t.Fatal("self loop")
	}
	if got := call("agent-2", "read_mailbox", arguments{IncludeRead: true}); !strings.Contains(got, `"read":false`) {
		t.Fatal(got)
	}
	b.reply(t, ai.TextContent{Text: "initial"})
	b = rt.next(t)
	if !strings.Contains(b.body, "private A to B") || !strings.Contains(b.body, "agent-1") {
		t.Fatal(b.body)
	}
	if got := call("agent-2", "read_mailbox", arguments{}); got != "[]" {
		t.Fatal(got)
	}
	b.reply(t, ai.TextContent{Text: "updated"})
	if got := call(leadID, "wait_agent", arguments{ID: "agent-2"}); !strings.Contains(got, "updated") {
		t.Fatal(got)
	}
	call("agent-1", "send_message", arguments{ID: "*", Message: "broadcast update"})
	if got := call(leadID, "wait_agent", arguments{ID: "agent-1", TimeoutMS: 50}); !strings.Contains(got, `"status":"message"`) || !strings.Contains(got, "broadcast update") {
		t.Fatal(got)
	}
	call("agent-1", "send_message", arguments{ID: leadID, Message: "progress report"})
	if msgs := s.team.reports(nil); len(msgs) != 1 || !strings.Contains(string(msgs[0].User.Content.(ai.UserText)), "progress report") {
		t.Fatal(msgs)
	}
	if msgs := s.team.reports(nil); len(msgs) != 0 {
		t.Fatal("report replayed")
	}
	call("agent-1", "send_message", arguments{ID: "agent-2", Message: "wake up"})
	b = rt.next(t)
	if !strings.Contains(b.body, "broadcast update") || !strings.Contains(b.body, "wake up") || !strings.Contains(b.body, "updated") {
		t.Fatalf("resume: %s", b.body)
	}
	b.reply(t, ai.TextContent{Text: "awake"})
	a.reply(t, ai.TextContent{Text: "done"})
	for range 2 {
		call(leadID, "wait_agent", arguments{TimeoutMS: 1000})
	}
	s.clearAgents()
	if len(s.team.mail.log) != 0 {
		t.Fatal("retained private messages")
	}
}

func TestTeamQueuedWake(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		s, rt := testTeam(t, 0)
		s.Config.Agents.AutoWake = enabled
		ctx := t.Context()
		s.consented = true
		s.beginAgents(ctx)
		call := func(name string, a arguments) string {
			t.Helper()
			v, err := s.agentTool(ctx, name, a)
			if err != nil {
				t.Fatal(err)
			}
			return v
		}
		call("spawn_agent", arguments{Message: "idle"})
		rt.next(t).reply(t, ai.TextContent{Text: "ready"})
		call("wait_agent", arguments{})
		call("spawn_agent", arguments{Message: "occupy"})
		worker := rt.next(t)
		call("send_message", arguments{ID: "agent-1", Message: "followup detail"})
		if got := call("list_agents", arguments{}); !strings.Contains(got, `"unread":1`) {
			t.Fatal(got)
		}
		worker.reply(t, ai.TextContent{Text: "free"})
		call("wait_agent", arguments{ID: "agent-2"})
		if !enabled {
			call("followup_task", arguments{ID: "agent-1", Message: "resume now"})
		}
		awake := rt.next(t)
		if !strings.Contains(awake.body, "followup detail") {
			t.Fatal(awake.body)
		}
		awake.reply(t, ai.TextContent{Text: "caught up"})
		if got := call("wait_agent", arguments{}); !strings.Contains(got, "caught up") {
			t.Fatal(got)
		}
		s.endAgents()
	}
}

func TestTeamWakePreservesResults(t *testing.T) {
	s, rt := testTeam(t, 0)
	s.Config.Agents.MaxTotalTurns = 2
	s.consented = true
	s.beginAgents(t.Context())
	defer s.endAgents()
	call := func(name string, a arguments) string {
		t.Helper()
		v, err := s.agentTool(t.Context(), name, a)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	call("spawn_agent", arguments{Message: "original"})
	rt.next(t).reply(t, ai.TextContent{Text: "first-result"})
	s.team.wg.Wait()
	call("send_message", arguments{ID: "agent-1", Message: "resume"})
	rt.next(t).reply(t, ai.TextContent{Text: "second-result"})
	s.team.wg.Wait()
	call("send_message", arguments{ID: "agent-1", Message: "no more budget"})
	for _, want := range []string{"first-result", "second-result"} {
		if got := call("wait_agent", arguments{ID: "agent-1", TimeoutMS: 100}); !strings.Contains(got, want) {
			t.Fatal(got)
		}
	}
	if got := call("list_agents", arguments{}); !strings.Contains(got, `"unread":1`) {
		t.Fatal(got)
	}
}
