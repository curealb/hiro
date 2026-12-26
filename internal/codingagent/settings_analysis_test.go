package codingagent

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/Pi-in-Go/PiG/internal/analysis"
)

func TestAnalysisConfig(t *testing.T) {
	t.Run("defaults are independent and do not change coding tools", func(t *testing.T) {
		sm := NewSettingsManager(t.TempDir(), t.TempDir())
		cfg, err := sm.GetAnalysisConfig()
		if err != nil {
			t.Fatal(err)
		}
		if err := cfg.Validate(); err != nil {
			t.Fatal(err)
		}
		if len(cfg.Tools) != 22 || len(cfg.Skills.Enabled) != 8 || !slices.Equal(cfg.Skills.Sources, []string{"builtin"}) {
			t.Fatalf("unexpected analysis defaults: %+v", cfg)
		}
		cfg.Tools[0], cfg.Skills.Sources[0], cfg.Skills.Enabled[0] = "changed", "changed", "changed"
		next, err := sm.GetAnalysisConfig()
		if err != nil || next.Tools[0] != "read" || next.Skills.Sources[0] != "builtin" || next.Skills.Enabled[0] != "builtin:binary-overview" {
			t.Fatalf("shared analysis defaults: %+v, %v", next, err)
		}
		if _, err := os.Stat(sm.GlobalPath()); !os.IsNotExist(err) {
			t.Fatalf("reading defaults touched settings.json: %v", err)
		}
		if err := sm.SetAnalysisConfig(next); err != nil {
			t.Fatal(err)
		}
		if got := sm.ResolvedDefaultTools(); !slices.Equal(got, DefaultToolNames()) {
			t.Fatalf("coding tools changed: %v", got)
		}
	})

	t.Run("global defaults survive reload and ignore project settings", func(t *testing.T) {
		sm := writeSettingsLayers(t,
			`{"other":42,"analysis":{"read":{"defaultLines":500,"future":true},"sandbox":{"maxConcurrency":2}}}`,
			`{"analysis":{"tools":["bash"],"sandbox":{"maxConcurrency":7}}}`)
		sm.SetProjectTrusted(true)
		sm.Reload()
		if _, ok := sm.GetProjectSettings().extra["analysis"]; !ok {
			t.Fatal("project settings were not loaded")
		}
		cfg, err := sm.GetAnalysisConfig()
		want := analysis.DefaultConfig()
		want.Read.DefaultLines, want.Sandbox.MaxConcurrency = 500, 2
		if err != nil || !reflect.DeepEqual(cfg, want) {
			t.Fatalf("resolved defaults: %+v, %v", cfg, err)
		}
		cfg.Read.Deduplicate = false
		cfg.Tools = []string{}
		cfg.Skills.Enabled = []string{}
		if err := sm.SetAnalysisConfig(cfg); err != nil {
			t.Fatal(err)
		}
		sm.Reload()
		if got, err := sm.GetAnalysisConfig(); err != nil || !reflect.DeepEqual(got, cfg) {
			t.Fatalf("reloaded settings: %+v, %v", got, err)
		}
		data, err := os.ReadFile(sm.GlobalPath())
		if err != nil {
			t.Fatal(err)
		}
		var saved struct {
			Other    int
			Analysis struct {
				Read struct{ Future bool }
			}
		}
		if err := json.Unmarshal(data, &saved); err != nil || saved.Other != 42 || !saved.Analysis.Read.Future {
			t.Fatalf("lost unrelated settings: %s, %v", data, err)
		}
	})

	t.Run("explicit local skill selection replaces builtins", func(t *testing.T) {
		sm := writeSettingsLayers(t, `{"analysis":{"skills":{"sources":["codex"],"enabled":["codex:review"]}}}`, "")
		cfg, err := sm.GetAnalysisConfig()
		if err != nil || !slices.Equal(cfg.Skills.Sources, []string{"codex"}) || !slices.Equal(cfg.Skills.Enabled, []string{"codex:review"}) {
			t.Fatalf("local skills: %+v, %v", cfg.Skills, err)
		}
	})

	t.Run("invalid writes leave the current defaults intact", func(t *testing.T) {
		sm := NewSettingsManager(t.TempDir(), t.TempDir())
		cfg := analysis.DefaultConfig()
		cfg.Sandbox.MaxConcurrency = 9
		if err := sm.SetAnalysisConfig(cfg); err == nil {
			t.Fatal("saved invalid concurrency")
		}
		if got, err := sm.GetAnalysisConfig(); err != nil || !reflect.DeepEqual(got, analysis.DefaultConfig()) {
			t.Fatalf("invalid settings took effect: %+v, %v", got, err)
		}
		if _, err := os.Stat(sm.GlobalPath()); !os.IsNotExist(err) {
			t.Fatalf("invalid settings touched settings.json: %v", err)
		}
	})

	for _, invalid := range []string{
		`{"tools":["bash"]}`,
		`{"tools":["exec_command"]}`,
		`{"tools":["apply_patch"]}`,
		`{"agents":{"maxAgents":0}}`,
		`{"agents":{"maxDepth":0}}`,
		`{"agents":{"maxTurns":-1}}`,
		`{"agents":{"maxTotalTurns":-1}}`,
		`{"agents":{"maxRetained":-1}}`,
		`{"agents":{"maxAgents":5,"maxRetained":4}}`,
		`{"external":{"searchUrl":"file:///search"}}`,
		`{"tools":["read","read"]}`,
		`{"tools":null}`,
		`{"read":{"defaultLines":3000,"maxLines":1000}}`,
		`{"sandbox":{"timeoutSeconds":121}}`,
		`{"sandbox":{"maxMemoryMiB":0}}`,
		`{"sandbox":{"tempSpaceMiB":1025}}`,
		`{"results":{"batchTokenBudget":100}}`,
		`{"results":{"sessionStorageMiB":5}}`,
		`{"skills":{"enabled":["codex:review"]}}`,
		`{"skills":{"sources":["builtin","/tmp"]}}`,
		`{"skills":{"enabled":["builtin:../outside"]}}`,
		`{"skills":{"implicitInvocation":true}}`,
		`{"read":{"deduplicate":"false"}}`,
	} {
		sm := writeSettingsLayers(t, `{"analysis":`+invalid+`}`, "")
		if _, err := sm.GetAnalysisConfig(); err == nil {
			t.Errorf("accepted invalid analysis settings: %s", invalid)
		}
	}
}
