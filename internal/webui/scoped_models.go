package webui

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/internal/codingagent"
)

type modelScope struct {
	Revision      uint64   `json:"revision"`
	ModelRevision uint64   `json:"modelRevision"`
	Models        []string `json:"models"`
	Saved         []string `json:"saved"`
	Unavailable   []string `json:"unavailable,omitempty"`
}

// Keep the potentially long cycling list out of streaming message updates.
// Resolve saved patterns against the published snapshot without refreshing auth.
func describeScope(s *coding.Session, available []*ai.Model) modelScope {
	scope := modelScope{Models: []string{}, Saved: []string{}}
	for _, row := range s.ScopedModels() {
		if m := row.Model; m != nil {
			scope.Models = append(scope.Models, m.ProviderMeta.ProviderID+"/"+m.ID)
		}
	}
	patterns := s.SettingsManager().GetEnabledModels()
	if len(patterns) == 0 {
		return scope
	}
	catalog := make([]codingagent.RuntimeModel, 0, len(available))
	for _, m := range available {
		catalog = append(catalog, codingagent.RuntimeModel{Provider: m.ProviderMeta.ProviderID, ID: m.ID, Name: m.DisplayName})
	}
	result := codingagent.ResolveModelScopeFromModels(patterns, catalog)
	for _, row := range result.ScopedModels {
		scope.Saved = append(scope.Saved, row.Model.Provider+"/"+row.Model.ID)
	}
	for _, warning := range result.Diagnostics {
		if warning.Code == "no-match" {
			scope.Unavailable = append(scope.Unavailable, warning.Pattern)
		}
	}
	return scope
}

func (a *app) scopedModels(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	id := r.Header.Get("X-Hiro-Session")
	if id == "" || a.SessionID != id {
		a.mu.Unlock()
		accepted(w, errBusy)
		return
	}
	s, revision, catalog := a.session, a.PluginRevision, a.ModelRevision
	a.mu.Unlock()
	scope := describeScope(s, s.AvailableModelSnapshot())
	scope.Revision, scope.ModelRevision = revision, catalog
	writeJSON(w, scope)
}

func (a *app) changeScopedModels(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Revision      uint64   `json:"revision"`
		ModelRevision uint64   `json:"modelRevision"`
		Models        []string `json:"models"`
		Persist       bool     `json:"persist"`
	}
	if !decode(w, r, &in) {
		return
	}
	id := r.Header.Get("X-Hiro-Session")
	a.mu.Lock()
	stale := a.PluginRevision != in.Revision || a.ModelRevision != in.ModelRevision
	a.mu.Unlock()
	if id == "" || in.Models == nil || stale {
		accepted(w, errBusy)
		return
	}
	accepted(w, a.start(id, "settings", func(_ context.Context, s *coding.Session) error {
		a.mu.Lock()
		stale := a.PluginRevision != in.Revision || a.ModelRevision != in.ModelRevision
		a.mu.Unlock()
		if stale {
			return errBusy
		}
		// A catalog descriptor does not own a provider. Only bind exact IDs to
		// the native models this Session can actually send requests through.
		available := s.AvailableModelSnapshot()
		byID := make(map[string]*ai.Model, len(available))
		for _, m := range available {
			byID[m.ProviderMeta.ProviderID+"/"+m.ID] = m
		}
		levels := make(map[string]ai.ModelThinkingLevel)
		for _, row := range s.ScopedModels() {
			if m := row.Model; m != nil && row.ThinkingLevel != "" {
				levels[m.ProviderMeta.ProviderID+"/"+m.ID] = row.ThinkingLevel
			}
		}
		scoped := make([]coding.ScopedModel, 0, len(in.Models))
		for _, key := range in.Models {
			m := byID[key]
			if m == nil {
				return errors.New("轮换模型不可用或重复，请重新选择")
			}
			delete(byID, key)
			scoped = append(scoped, coding.ScopedModel{Model: m, ThinkingLevel: levels[key]})
		}
		// As in /scoped-models, choosing all removes the limit, so newly
		// available providers will join the rotation automatically.
		if len(byID) == 0 {
			scoped = nil
		}
		if in.Persist {
			var enabled []string
			if len(scoped) > 0 {
				enabled = slices.Clone(in.Models)
				for i, key := range enabled {
					if level := levels[key]; level != "" {
						enabled[i] += ":" + string(level)
					}
				}
				enabled = append(enabled, describeScope(s, available).Unavailable...)
			}
			if err := s.SettingsManager().SetEnabledModels(enabled); err != nil {
				return err
			}
			if err := s.SettingsManager().Flush(); err != nil {
				return err
			}
		}
		s.SetScopedModels(scoped)
		return nil
	}))
}

func (a *app) cycleModel(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Direction string `json:"direction"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Direction != "forward" && in.Direction != "backward" {
		http.Error(w, "未知的轮换方向", http.StatusBadRequest)
		return
	}
	id := r.Header.Get("X-Hiro-Session")
	if id == "" {
		accepted(w, errBusy)
		return
	}
	accepted(w, a.start(id, "model", func(_ context.Context, s *coding.Session) error {
		next, err := s.CycleModel(in.Direction)
		if err == nil && next == nil {
			return errors.New("没有其他可轮换的模型")
		}
		return err
	}))
}
