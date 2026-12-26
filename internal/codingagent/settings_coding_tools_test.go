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

func TestAgentLimitSettings(t *testing.T) {
	t.Setenv("CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS", "40")
	t.Setenv("CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH", "2")
	sm := writeSettingsLayers(t, `{"codingTools":{"agents":{"maxAgents":3,"maxTurns":8}}}`, "")
	cfg, err := sm.GetCodingToolsConfig()
	want := analysis.AgentConfig{MaxAgents: 3, MaxTurns: 8, MaxDepth: 2, AutoWake: true}
	if err != nil || cfg.Agents != want {
		t.Fatalf("legacy limits: %+v, %v", cfg.Agents, err)
	}
	cfg.Agents = analysis.AgentConfig{MaxAgents: 48, MaxDepth: 1, MaxTotalTurns: 500, MaxRetained: 128}
	if err := sm.SetCodingToolsConfig(cfg); err != nil {
		t.Fatal(err)
	}
	sm.Reload()
	if got, err := sm.GetCodingToolsConfig(); err != nil || got.Agents != cfg.Agents {
		t.Fatalf("saved limits: %+v, %v", got.Agents, err)
	}
}
