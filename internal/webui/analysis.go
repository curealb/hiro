package webui

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/coding/extension"
	"github.com/Pi-in-Go/PiG/coding/extension/builtin"
	"github.com/Pi-in-Go/PiG/internal/analysis"
	"github.com/Pi-in-Go/PiG/internal/analysis/runner"
)

type analysisUI struct{ ui *browserUI }

type teamUI struct {
	analysisUI
	progress func(runner.TeamSnapshot)
}

func (ui teamUI) TeamProgress(update runner.TeamSnapshot) { ui.progress(update) }

func (u analysisUI) Confirm(ctx context.Context, title, message string) (bool, error) {
	return u.ui.Confirm(ctx, title, message, extension.ExtensionUIDialogOptions{})
}

func (u analysisUI) Ask(ctx context.Context, question string, options []string) (string, error) {
	if len(options) > 0 {
		return u.ui.Select(ctx, question, options, extension.ExtensionUIDialogOptions{})
	}
	return u.ui.Input(ctx, question, "", extension.ExtensionUIDialogOptions{})
}

type analysisSnapshot struct {
	Defaults        analysis.Config `json:"defaults"`
	DefaultsInvalid bool            `json:"defaultsInvalid,omitempty"`
	Tools           []string        `json:"tools"`
	Active          *runner.State   `json:"active,omitempty"`
}

// Only a completed turn is published to other tabs. Neither the provider
// transcript nor the contents of a manually invoked Skill are returned.
func (a *app) getAnalysis(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	s, active, sessionID := a.session, a.analysisState, a.SessionID
	a.mu.Unlock()
	if id := r.Header.Get("X-Hiro-Session"); s == nil || id != "" && id != sessionID {
		http.Error(w, errBusy.Error(), http.StatusConflict)
		return
	}
	defaults, err := s.SettingsManager().GetAnalysisConfig()
	if err != nil {
		// Keep the live session readable. These are editable suggestions only.
		// Starting a new session still requires a valid saved configuration.
		defaults = analysis.DefaultConfig()
	}
	writeJSON(w, analysisSnapshot{Defaults: defaults, DefaultsInvalid: err != nil, Tools: analysis.ToolNames(), Active: active})
}

func (a *app) analysisSkills(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	catalog := analysis.SkillCatalog{AgentDir: a.agentDir, ProjectDir: a.CWD}
	a.mu.Unlock()
	sources := strings.Split(r.URL.Query().Get("sources"), ",")
	if len(sources) > 5 {
		http.Error(w, "too many skill sources", http.StatusBadRequest)
		return
	}
	items, err := catalog.List(sources)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, items)
}

type analysisRequest struct {
	Action string          `json:"action"`
	ID     string          `json:"id"`
	Root   string          `json:"root"`
	Config analysis.Config `json:"config"`
	Text   string          `json:"text"`
	Skill  string          `json:"skill"`
}

func (a *app) changeAnalysis(w http.ResponseWriter, r *http.Request) {
	var in analysisRequest
	in.Config.Agents.MaxDepth = 1 // Older clients did not opt into nested delegation.
	if !decode(w, r, &in) {
		return
	}
	id := r.Header.Get("X-Hiro-Session")
	if id == "" {
		http.Error(w, errBusy.Error(), http.StatusConflict)
		return
	}
	done := make(chan error, 1)
	err := a.startOperation(id, "analysis", func(ctx context.Context, s *coding.Session) error {
		err := a.runAnalysis(ctx, s, in)
		var team runner.TeamSnapshot
		if a.analysis != nil {
			team = a.analysis.TeamSnapshot()
		}
		a.mu.Lock()
		a.analysisState = nil
		if a.analysis != nil {
			snapshot := a.analysis.State
			snapshot.Agents, snapshot.Team = team.Agents, &team.TeamState
			a.analysisState = &snapshot
		}
		a.setAnalysisTeam(team)
		a.mu.Unlock()
		return err
	}, done)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	select {
	case err := <-done:
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		a.getAnalysis(w, r)
	case <-r.Context().Done():
		// As with ordinary prompts, the server owns an admitted operation.
	}
}

func (a *app) runAnalysis(ctx context.Context, s *coding.Session, in analysisRequest) error {
	sm := s.SettingsManager()
	switch in.Action {
	case "defaults":
		if err := sm.SetAnalysisConfig(in.Config); err != nil {
			return err
		}
		return sm.Flush()
	case "start":
		if a.analysis != nil {
			return errors.New("请先结束当前分析会话")
		}
		root, err := workspacePath(in.Root)
		if err != nil {
			return err
		}
		cfg, err := sm.GetAnalysisConfig()
		if err != nil {
			return errors.New("分析默认配置无效，请在「设置 → 分析」修复后再启动新会话")
		}
		if s.Model() == nil {
			return errors.New("请先选择可用模型")
		}
		a.analysis, err = runner.New(runner.Options{
			Search: builtin.ToolMatcher(),
			Config: cfg, Root: root, Skills: analysis.SkillCatalog{AgentDir: a.agentDir, ProjectDir: s.CWD()},
			Model: s.Model(), Runtime: s.ModelRuntime(), Thinking: s.ThinkingLevel(),
			UI: teamUI{analysisUI: analysisUI{&browserUI{app: a, session: s}}, progress: func(update runner.TeamSnapshot) {
				a.mu.Lock()
				defer a.mu.Unlock()
				if a.session == s {
					a.setAnalysisTeam(update)
					a.signal()
				}
			}},
		})
		return err
	}
	if a.analysis == nil || in.ID != a.analysis.ID {
		return errors.New("分析会话已更改")
	}
	switch in.Action {
	case "configure":
		return a.analysis.Configure(in.Config)
	case "prompt":
		return a.analysis.Prompt(ctx, in.Text, in.Skill)
	case "close":
		err := a.analysis.Close()
		a.analysis = nil
		return err
	default:
		return errors.New("unknown analysis action")
	}
}

// Called during a rebind or after all work has drained on shutdown.
func (a *app) endAnalysis() {
	if a.analysis != nil {
		_ = a.analysis.Close()
	}
	a.analysis, a.analysisState = nil, nil
}
