package coding

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/internal/analysis"
	"github.com/Pi-in-Go/PiG/internal/codingagent/permissions"
)

func TestCodingToolOwnershipAndReload(t *testing.T) {
	s, err := NewSession(newTestServices(t), SessionOptions{Model: fakeModel()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cfg := analysis.DefaultCodingConfig()
	if err := s.ConfigureCodingTools(cfg, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.RefreshToolsAfterReload(); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(s.ActiveToolNames(), "spawn_agent") {
		t.Fatal("reload lost delegation")
	}
	if _, err := s.Inner().AppendMessage(agent.AgentMessage{User: &agent.UserMessage{Role: "user", Content: ai.UserText("parent")}}); err != nil {
		t.Fatal(err)
	}
	clone, err := s.Clone()
	if err != nil {
		t.Fatal(err)
	}
	defer clone.Close()
	if _, ok := clone.GetToolDefinition("spawn_agent"); ok {
		t.Fatal("clone retained live parent tools")
	}
	cfg.Tools = []string{}
	if err := s.ConfigureCodingTools(cfg, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.RefreshToolsAfterReload(); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.GetToolDefinition("spawn_agent"); ok {
		t.Fatal("reload reactivated disabled tool")
	}
}

func TestCodingToolCacheRequiresArtifactReader(t *testing.T) {
	cfg := analysis.DefaultCodingConfig()
	cfg.Tools = []string{"cache_result"}
	if cfg.Validate() == nil {
		t.Fatal("accepted a cache without an artifact reader")
	}
	cfg.Tools = append(cfg.Tools, "read_artifact")
	for _, excluded := range []map[string]struct{}{nil, {"read_artifact": {}}} {
		s, err := NewSession(newTestServices(t), SessionOptions{Model: fakeModel(), ExcludedTools: excluded})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		if err := s.ConfigureCodingTools(cfg, nil, nil); err != nil {
			t.Fatal(err)
		}
		for _, name := range cfg.Tools {
			_, registered := s.GetToolDefinition(name)
			if registered != (excluded == nil) {
				t.Errorf("excluded %v: %s registered=%t", excluded, name, registered)
			}
		}
	}
}

func TestCodingToolApprovalUsesActualImplementation(t *testing.T) {
	s, err := NewSession(newTestServices(t), SessionOptions{Model: fakeModel()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var asked []string
	ui := permissions.PrompterFunc(func(_ context.Context, req permissions.Request, _ permissions.Decision) (permissions.PromptResult, error) {
		asked = append(asked, req.ToolName)
		return permissions.PromptResult{Choice: permissions.ChoiceDeny}, nil
	})
	if err := s.SetBoundPermissions(t.Context(), permissions.ModeDefault, false, ui); err != nil {
		t.Fatal(err)
	}
	cfg := analysis.DefaultCodingConfig()
	cfg.Tools = append(cfg.Tools, "save_report")
	if err := s.ConfigureCodingTools(cfg, nil, nil); err != nil {
		t.Fatal(err)
	}
	bind := func(tool agent.AgentTool) error {
		_, err := s.bindTool(tool).(*sessionBoundTool).BindExecution(t.Context(), "test", json.RawMessage("{}"))
		return err
	}
	entry, _ := s.toolRegistry.entry("spawn_agent")
	if err := bind(entry.tool); err != nil {
		t.Fatal(err)
	}
	if err := bind(testSubagentStubTool{name: "spawn_agent"}); err == nil {
		t.Fatal("approved a replacement by name")
	}
	report, _ := s.toolRegistry.entry("save_report")
	if err := bind(report.tool); err == nil {
		t.Fatal("approved a durable file write without asking")
	}
	if !slices.Equal(asked, []string{"spawn_agent", "save_report"}) {
		t.Fatalf("unexpected prompts %v", asked)
	}
}
