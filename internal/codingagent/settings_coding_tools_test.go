package codingagent

import (
	"reflect"
	"testing"

	"github.com/Pi-in-Go/PiG/internal/analysis"
)

func TestCodingToolsConfig(t *testing.T) {
	sm := writeSettingsLayers(t,
		`{"codingTools":{"agentModel":"test/model","agents":{"maxAgents":2}}}`,
		`{"codingTools":{"agentModel":"project/override","agentTools":["bash"]}}`)
	sm.SetProjectTrusted(true)
	sm.Reload()
	want := analysis.DefaultCodingConfig()
	want.Agents.MaxAgents, want.AgentModel = 2, "test/model"
	if got, err := sm.GetCodingToolsConfig(); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("user-only settings: %+v, %v", got, err)
	}
	want.AgentTools, want.Tools, want.Skills.Enabled = []string{}, []string{}, []string{}
	want.AgentModel = ""
	if err := sm.SetCodingToolsConfig(want); err != nil {
		t.Fatal(err)
	}
	bad := want.Clone()
	bad.AgentTools = []string{"spawn_agent"}
	if err := sm.SetCodingToolsConfig(bad); err == nil {
		t.Fatal("accepted recursive child delegation")
	}
	sm.Reload()
	if got, err := sm.GetCodingToolsConfig(); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("failed to persist empty selections: %+v, %v", got, err)
	}
	if got, err := sm.GetAnalysisConfig(); err != nil || !reflect.DeepEqual(got, analysis.DefaultConfig()) {
		t.Fatalf("analysis configuration changed: %+v, %v", got, err)
	}
}
