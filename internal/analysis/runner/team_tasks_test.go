package runner

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestTeamBoard(t *testing.T) {
	var board teamBoard
	members := map[string]*teamMember{"agent-1": {}, "agent-2": {}}
	call := func(name, actor string, a arguments) TeamTask {
		t.Helper()
		data, err := board.run(name, actor, a, members)
		if err != nil {
			t.Fatalf("%s as %s: %v", name, actor, err)
		}
		var task TeamTask
		if err := json.Unmarshal([]byte(data), &task); err != nil {
			t.Fatal(err)
		}
		return task
	}
	reject := func(name, actor string, a arguments) {
		t.Helper()
		before := board.snapshot()
		if _, err := board.run(name, actor, a, members); err == nil || !reflect.DeepEqual(before, board.snapshot()) {
			t.Fatalf("expected atomic rejection for %s as %s: %+v", name, actor, a)
		}
	}

	reject("task_create", "parent", arguments{Subject: " "})
	reject("task_create", "parent", arguments{Subject: "invalid", DependsOn: []string{"missing"}})
	reject("task_create", "stranger", arguments{Subject: "invalid"})
	read := call("task_create", "parent", arguments{Subject: "Read", Description: "full description"})
	deps := []string{read.ID}
	plan := call("task_create", "agent-1", arguments{Subject: "Plan", DependsOn: deps})
	verify := call("task_create", "parent", arguments{Subject: "Verify", DependsOn: []string{plan.ID}})
	deps[0] = "modified"
	snapshot := board.snapshot()
	snapshot[1].DependsOn[0] = "modified"
	if board.snapshot()[1].DependsOn[0] != read.ID {
		t.Fatal("task dependencies shared across request or snapshot")
	}
	reject("task_update", "parent", arguments{ID: read.ID, DependsOn: []string{verify.ID}})
	reject("task_update", "parent", arguments{ID: read.ID, DependsOn: []string{read.ID}})
	reject("task_update", "parent", arguments{ID: verify.ID, DependsOn: []string{read.ID, read.ID}})
	reject("task_update", "agent-1", arguments{ID: plan.ID, DependsOn: []string{}})
	reject("task_update", "agent-1", arguments{ID: plan.ID, Owner: "agent-1"})
	reject("task_update", "parent", arguments{ID: plan.ID, Owner: "agent-2", Status: "in_progress"})
	reject("task_update", "agent-1", arguments{ID: read.ID, Status: "completed"})
	reject("task_update", "parent", arguments{ID: read.ID, Owner: "missing"})
	reject("task_update", "agent-2", arguments{ID: read.ID, Owner: "agent-1"})
	if claim := call("task_update", "agent-1", arguments{ID: read.ID, Status: "in_progress"}); claim.Owner != "agent-1" {
		t.Fatal(claim)
	}
	reject("task_update", "agent-2", arguments{ID: read.ID, Status: "in_progress"})
	reject("task_update", "agent-2", arguments{ID: read.ID, Status: "completed"})
	reject("task_update", "agent-1", arguments{ID: read.ID, Status: "completed", Result: strings.Repeat("x", 8193)})
	reject("task_update", "parent", arguments{ID: read.ID, Owner: "agent-2"})
	call("task_update", "agent-1", arguments{ID: read.ID, Status: "completed", Result: "full result"})
	reject("task_update", "parent", arguments{ID: read.ID, Status: "pending"})
	call("task_update", "parent", arguments{ID: plan.ID, Owner: "agent-1"})
	reject("task_update", "agent-2", arguments{ID: plan.ID, Status: "in_progress"})
	call("task_update", "agent-1", arguments{ID: plan.ID, Status: "in_progress"})
	board.release("agent-1")
	if released := call("task_get", "agent-2", arguments{ID: plan.ID}); released.Status != "pending" || released.Owner != "" {
		t.Fatal(released)
	}
	if done := call("task_get", "agent-2", arguments{ID: read.ID}); done.Result != "full result" || done.Owner != "agent-1" {
		t.Fatal(done)
	}
	call("task_update", "agent-2", arguments{ID: plan.ID, Status: "in_progress"})
	call("task_update", "parent", arguments{ID: plan.ID, Status: "completed"})
	call("task_update", "parent", arguments{ID: verify.ID, Status: "in_progress"})
	data, err := board.run("task_list", "agent-2", arguments{}, members)
	var tasks []TeamTask
	if err != nil || json.Unmarshal([]byte(data), &tasks) != nil || len(tasks) != 3 ||
		tasks[0].ID != read.ID || tasks[0].Description != "" || tasks[0].Result != "" ||
		tasks[1].Status != "completed" || tasks[2].Owner != "parent" {
		t.Fatalf("task list %s: %v", data, err)
	}
}

func TestTeamAtomicClaim(t *testing.T) {
	s, rt := testTeam(t, 0)
	ctx := t.Context()
	s.consented = true
	s.Config.Agents.MaxAgents = 2
	s.Config.Tools = append(s.Config.Tools, "task_create", "task_update", "task_list", "task_get")
	s.beginAgents(ctx)
	defer s.endAgents()
	if _, err := s.agentTool(ctx, "task_create", arguments{Subject: "only one owner"}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := s.agentTool(ctx, "spawn_agent", arguments{Message: "claim"}); err != nil {
			t.Fatal(err)
		}
		rt.next(t)
	}
	claimed := make(chan string, 2)
	for _, actor := range []string{"agent-1", "agent-2"} {
		go func() {
			if _, err := s.agentToolAs(ctx, actor, "task_update", arguments{ID: "task-1", Status: "in_progress"}); err == nil {
				claimed <- actor
			} else {
				claimed <- ""
			}
		}()
	}
	a, b := <-claimed, <-claimed
	if (a == "") == (b == "") {
		t.Fatal("expected exactly one claim", a, b)
	}
	if _, err := s.agentTool(ctx, "close_agent", arguments{ID: a + b}); err != nil {
		t.Fatal(err)
	}
	if data, err := s.agentTool(ctx, "task_list", arguments{}); err != nil || !strings.Contains(data, "pending") || strings.Contains(data, `"owner":`) {
		t.Fatal(data, err)
	}
	s.clearAgents()
	if len(s.team.board.order) > 0 {
		t.Fatal("tasks retained after reset")
	}
}
