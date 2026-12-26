package runner

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/internal/analysis"
)

func TestCodingAgentDescriptions(t *testing.T) {
	cfg := analysis.DefaultCodingConfig()
	cfg.Agents = analysis.AgentConfig{MaxAgents: 4, MaxTurns: 6}
	s := NewCoding(Options{Config: cfg.Config}, nil, CodingOptions{
		AgentModel: "local/worker.1",
		AgentTools: []string{"read", "edit"},
		ChildTools: func() []agent.AgentTool {
			t.Fatal("schema generation consulted the live parent")
			return nil
		},
	})
	defer s.Close()
	spawn := (tool{s, "spawn_agent"}).Schema()
	for _, want := range []string{"local/worker.1", "read, edit", "4 concurrent agents", "6 model turns", "parallel", "single response", "wait_agent", "close_agent", "read-only", "mock tests"} {
		if !strings.Contains(spawn.Description, want) {
			t.Errorf("missing %q in %s", want, spawn.Description)
		}
	}
	for _, schema := range []ai.ToolSchema{spawn, (tool{s, "wait_agent"}).Schema()} {
		start, end := strings.IndexByte(schema.Description, '{'), strings.IndexByte(schema.Description, '}')
		if start < 0 || end < start {
			t.Fatalf("missing example for %s", schema.Name)
		}
		example := json.RawMessage(schema.Description[start : end+1])
		if _, err := ai.ValidateToolArgumentsSchema(schema.Name, schema.Parameters, example); err != nil {
			t.Errorf("invalid example for %s: %v", schema.Name, err)
		}
	}

	cfg.Tools = []string{"spawn_agent"}
	cfg.Agents.MaxAgents = 1
	limited := NewCoding(Options{Config: cfg.Config}, nil, CodingOptions{})
	defer limited.Close()
	desc := (tool{limited, "spawn_agent"}).Schema().Description
	if strings.Contains(desc, "wait_agent") || strings.Contains(desc, "close_agent") || strings.Contains(desc, "parallel") ||
		!strings.Contains(desc, "parent model") || !strings.Contains(desc, "collection is disabled") {
		t.Errorf("incorrect instructions for a limited session: %s", desc)
	}
	if got := (tool{&Session{}, "spawn_agent"}).Schema().Description; got != specs["spawn_agent"].description || !strings.Contains(got, "read-only") {
		t.Errorf("coding guidance leaked into analysis: %s", got)
	}
}
