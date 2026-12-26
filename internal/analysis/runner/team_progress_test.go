package runner

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/Pi-in-Go/PiG/ai"
)

type progressUI struct {
	*testUI
	last  TeamSnapshot
	count int
}

func (ui *progressUI) TeamProgress(update TeamSnapshot) {
	ui.last = update
	ui.count++
}

func TestTeamPromptGrouping(t *testing.T) {
	s, runtime := testTeam(t, 0)
	ui := &progressUI{testUI: &testUI{}}
	s.ui, s.consented = ui, true
	ctx := t.Context()
	call := func(name string, args arguments) {
		t.Helper()
		if _, err := s.agentTool(ctx, name, args); err != nil {
			t.Fatal(name, err)
		}
	}
	complete := func(id string) {
		t.Helper()
		runtime.next(t).reply(t, ai.TextContent{Text: "done " + id})
		call("wait_agent", arguments{ID: id})
	}
	s.beginAgents(ctx)
	defer s.endAgents()
	if ui.count != 0 {
		t.Fatal("unexpected progress before the first delegation")
	}
	var first []string
	for n := 1; n <= 10; n++ {
		id := fmt.Sprintf("agent-%d", n)
		first = append(first, id)
		call("spawn_agent", arguments{Message: "start"})
		complete(id)
	}
	s.endAgents()
	if !slices.Equal(ui.last.CurrentAgentIDs, first) {
		t.Fatal(ui.last.CurrentAgentIDs)
	}
	for i, a := range ui.last.Agents {
		if a.ID != first[i] || a.Result != "done "+a.ID {
			t.Fatal(a)
		}
	}
	count := ui.count
	s.beginAgents(ctx)
	if ui.count != count+1 || ui.last.CurrentAgentIDs == nil || len(ui.last.CurrentAgentIDs) != 0 || len(ui.last.Agents) != 10 {
		t.Fatalf("expected an empty current group and retained history: %+v", ui.last)
	}
	encoded, err := json.Marshal(s.TeamSnapshot().TeamState)
	if err != nil || !bytes.Contains(encoded, []byte(`"currentAgentIds":[]`)) {
		t.Fatalf("missing group reset: %s %v", encoded, err)
	}
	s.endAgents()
	s.beginAgents(ctx)
	if ui.count != count+1 {
		t.Fatal("redundant refresh when history is unchanged")
	}
	call("followup_task", arguments{ID: "agent-10", Message: "continue"})
	complete("agent-10")
	call("send_message", arguments{ID: "agent-2", Message: "wake"})
	complete("agent-2")
	if !slices.Equal(ui.last.CurrentAgentIDs, []string{"agent-2", "agent-10"}) {
		t.Fatal(ui.last.CurrentAgentIDs)
	}
	call("close_agent", arguments{ID: "agent-2"})
	if !slices.Equal(ui.last.CurrentAgentIDs, []string{"agent-10"}) {
		t.Fatal(ui.last.CurrentAgentIDs)
	}
}
