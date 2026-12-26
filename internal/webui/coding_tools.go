package webui

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/coding/extension/builtin"
	"github.com/Pi-in-Go/PiG/internal/analysis"
	"github.com/Pi-in-Go/PiG/internal/analysis/runner"
)

func (a *app) bindCodingTools(s *coding.Session, cfg analysis.CodingConfig) error {
	ui := teamUI{analysisUI: analysisUI{&browserUI{app: a, session: s}}}
	ui.progress = func(update runner.TeamSnapshot) {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.session == s {
			a.setCodingAgents(update.Agents)
			a.codingTeam = &update.TeamState
			a.signal()
		}
	}
	return s.ConfigureCodingToolsWithSearch(cfg, ui, nil, builtin.ToolMatcher())
}

type codingToolsState struct {
	Points     []coding.RewindPoint  `json:"points"`
	Defaults   analysis.CodingConfig `json:"defaults"`
	Active     analysis.CodingConfig `json:"active"`
	Tools      []string              `json:"tools"`
	AgentTools []string              `json:"agentTools"`
}

func (a *app) getCodingTools(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	s, active, id := a.session, a.codingConfig, a.SessionID
	a.mu.Unlock()
	if expected := r.Header.Get("X-Hiro-Session"); s == nil || id == "" || expected != "" && id != expected {
		http.Error(w, errBusy.Error(), http.StatusConflict)
		return
	}
	defaults, err := s.SettingsManager().GetCodingToolsConfig()
	if err != nil {
		// bind has warned the user and disabled the tools. Offer safe values
		// for editing without overwriting the invalid settings on disk.
		defaults = analysis.DefaultCodingConfig()
	}
	writeJSON(w, codingToolsState{Points: s.RewindPoints(), Defaults: defaults, Active: active, Tools: analysis.CodingToolNames(), AgentTools: analysis.ChildToolNames()})
}

type codingToolsRequest struct {
	Checkpoint string                `json:"checkpoint"`
	Action     string                `json:"action"`
	Config     analysis.CodingConfig `json:"config"`
	Skill      string                `json:"skill"`
	Text       string                `json:"text"`
}

func (a *app) changeCodingTools(w http.ResponseWriter, r *http.Request) {
	var in codingToolsRequest
	in.Config.Agents.MaxDepth = 1 // Older clients did not opt into nested delegation.
	if !decode(w, r, &in) {
		return
	}
	id := r.Header.Get("X-Hiro-Session")
	if id == "" {
		http.Error(w, errBusy.Error(), http.StatusConflict)
		return
	}
	if in.Action == "skill" {
		accepted(w, a.start(id, "prompt", func(ctx context.Context, s *coding.Session) error {
			text, err := s.CodingSkillPrompt(in.Skill, in.Text)
			if err != nil {
				return err
			}
			a.mu.Lock()
			plan := a.Mode == "plan"
			a.mu.Unlock()
			text, _, err = (promptInput{Message: text}).prepare(false, plan)
			if err != nil {
				return err
			}
			return s.Prompt(ctx, text)
		}))
		return
	}
	done := make(chan error, 1)
	err := a.startOperation(id, "coding-tools", func(_ context.Context, s *coding.Session) error {
		switch in.Action {
		case "rewind":
			if in.Checkpoint == "" {
				return errors.New("请选择回滚检查点")
			}
			if _, err := s.RewindCommand(in.Checkpoint); err != nil {
				return err
			}
		case "defaults":
			if in.Config.AgentModel != "" {
				provider, model, _ := strings.Cut(in.Config.AgentModel, "/")
				if s.ModelRuntime().GetModel(provider, model) == nil {
					return fmt.Errorf("找不到子代理模型 %s", in.Config.AgentModel)
				}
			}
			sm := s.SettingsManager()
			if err := sm.SetCodingToolsConfig(in.Config); err != nil {
				return err
			}
			if err := sm.Flush(); err != nil {
				return err
			}
		case "configure":
			if err := a.bindCodingTools(s, in.Config); err != nil {
				return err
			}
			active := s.CodingToolsConfig()
			a.mu.Lock()
			a.codingConfig = active
			a.setCodingAgents(nil)
			a.mu.Unlock()
		default:
			return errors.New("unknown coding tools action")
		}
		a.mu.Lock()
		a.PluginRevision++
		a.mu.Unlock()
		return nil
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
		a.getCodingTools(w, r)
	case <-r.Context().Done():
	}
}
