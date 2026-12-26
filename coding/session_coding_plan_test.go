package coding

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/coding/extension/builtin"
	"github.com/Pi-in-Go/PiG/internal/analysis"
	"github.com/Pi-in-Go/PiG/internal/codingagent"
	"github.com/Pi-in-Go/PiG/internal/codingagent/permissions"
)

func TestCodingPlanPolicy(t *testing.T) {
	cfg := analysis.DefaultCodingConfig()
	cfg.AgentTools = []string{"read", "write", "bash"}
	cfg.ToolSearch = "false"
	s, err := NewSession(newTestServices(t), SessionOptions{Model: fakeModel()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.ConfigureCodingTools(cfg, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err = s.SetCodingPlan(true); err != nil {
		t.Fatal(err)
	}
	if !s.CodingPlanActive() {
		t.Fatal("not active")
	}
	if tools := s.codingTools.Load().childTools(s); len(tools) != 1 || tools[0].Name() != "read" {
		t.Fatal("child kept mutation tools")
	}
	if err = s.ConfigureCodingTools(cfg, nil, nil); err == nil {
		t.Fatal("reconfigured during planning")
	}
	if err = s.SetBoundPermissions(t.Context(), permissions.ModeBypassPermissions, false, nil); err == nil {
		t.Fatal("replaced policy during planning")
	}
	if text, bad := codingCall(t, s, "exit_plan_mode", `{"plan":"Check a file."}`); bad || !strings.Contains(text, "Plan rejected") || !s.CodingPlanActive() {
		t.Fatal(text)
	}
	const write = `{"path":"verify","content":"ok"}`
	if _, bad := codingCall(t, s, "write", write); !bad {
		t.Fatal("headless exit allowed writing")
	}
	path := filepath.Join(s.CWD(), "verify")
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("file created during planning")
	}
	if err = s.SetCodingPlan(false); err != nil {
		t.Fatal(err)
	}
	if text, bad := codingCall(t, s, "write", write); bad {
		t.Fatal(text)
	}
	if err = s.SetBoundPermissions(t.Context(), permissions.ModePlan, false, nil); err != nil {
		t.Fatal(err)
	}
	if err = s.SetCodingPlan(true); err == nil {
		t.Fatal("took over read-only policy")
	}
	if _, bad := codingCall(t, s, "enter_plan_mode", "{}"); !bad {
		t.Fatal("taking over read-only via model")
	}
	if s.PermissionApprover().Engine.Mode() != permissions.ModePlan {
		t.Fatal("permissions changed")
	}
}

func TestCodingPlanScope(t *testing.T) {
	cfg := analysis.DefaultCodingConfig()
	if cfg.Config.Validate() == nil {
		t.Fatal("analysis accepted coding-only tools")
	}
	cfg.Tools = []string{"enter_plan_mode"}
	if cfg.Validate() == nil {
		t.Fatal("unpaired plan tools")
	}
	cfg.Tools = append(cfg.Tools, "exit_plan_mode")
	s, err := NewSession(newTestServices(t), SessionOptions{Model: fakeModel(), ExcludedTools: map[string]struct{}{"exit_plan_mode": {}}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.ConfigureCodingTools(cfg, nil, nil); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(s.ActiveToolNames(), "enter_plan_mode") || s.SetCodingPlan(true) == nil {
		t.Fatal("CLI exclusion did not disable pair")
	}
}

func TestCodingPlanReplacement(t *testing.T) {
	cfg := analysis.DefaultCodingConfig()
	s, err := NewSession(newTestServices(t), SessionOptions{Model: fakeModel()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.SetBoundPermissions(t.Context(), permissions.ModeDefault, false, nil); err != nil {
		t.Fatal(err)
	}
	if err = s.ConfigureCodingTools(cfg, nil, nil); err != nil {
		t.Fatal(err)
	}
	if text, bad := codingCall(t, s, "enter_plan_mode", "{}"); bad {
		t.Fatal(text)
	}
	if err = s.NewSession(""); err != nil {
		t.Fatal(err)
	}
	if s.CodingPlanActive() || s.PermissionApprover().Engine.Mode() != permissions.ModeDefault {
		t.Fatal("leaked plan across sessions")
	}
	if _, bad := codingCall(t, s, "exit_plan_mode", `{"plan":"Old"}`); !bad {
		t.Fatal("submitted stale plan")
	}
}

func TestCodingPlanStaleHandles(t *testing.T) {
	for _, mode := range []string{"direct", "search"} {
		t.Run(mode, func(t *testing.T) {
			s, err := NewSession(newTestServices(t), SessionOptions{Model: fakeModel(), NoSession: true})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			cfg := analysis.DefaultCodingConfig()
			if mode == "search" {
				match := builtin.ToolMatcher()
				if match == nil {
					t.Skip("tool search stripped")
				}
				cfg.ToolSearch = "true"
				err = s.ConfigureCodingToolsWithSearch(cfg, nil, nil, match)
			} else {
				err = s.ConfigureCodingTools(cfg, nil, nil)
			}
			if err != nil {
				t.Fatal(err)
			}
			load := func() {
				t.Helper()
				if mode == "search" {
					if text, bad := codingCall(t, s, "tool_search", `{"query":"select:enter_plan_mode,exit_plan_mode"}`); bad {
						t.Fatal(text)
					}
				}
			}
			load()
			old := map[string]agent.AgentTool{}
			for _, tool := range s.Tools() {
				old[tool.Name()] = tool
			}
			if old["enter_plan_mode"] == nil || old["exit_plan_mode"] == nil {
				t.Fatal("missing plan actions")
			}
			// Reopening the same log can retain its ID while changing its owner.
			s.ReplaceInner(codingagent.NewSession(s.ID(), s.CWD()))
			load()
			if _, err := old["enter_plan_mode"].Execute(t.Context(), "old", json.RawMessage(`{}`), nil); err == nil || s.CodingPlanActive() {
				t.Fatal("old handle entered plan mode")
			}
			if text, bad := codingCall(t, s, "enter_plan_mode", "{}"); bad {
				t.Fatal(text)
			}
			ctrl, _ := s.codingTools.Load().plan.current()
			if _, err := old["exit_plan_mode"].Execute(t.Context(), "old", json.RawMessage(`{"plan":"stale"}`), nil); err == nil {
				t.Fatal("old handle submitted to the new session")
			}
			if _, err := os.Stat(ctrl.Status().PlanFile); !os.IsNotExist(err) || !s.CodingPlanActive() {
				t.Fatal("stale tool changed plan state")
			}
			if text, bad := codingCall(t, s, "exit_plan_mode", `{"plan":"fresh"}`); bad {
				t.Fatal(text)
			}
			if got, err := ctrl.ReadPlan(); err != nil || got != "fresh" {
				t.Fatalf("new handle saved %q, err %v", got, err)
			}
		})
	}
}
