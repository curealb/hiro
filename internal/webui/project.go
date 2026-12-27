package webui

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"sync"

	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/internal/codingagent"
)

type trustStatus struct {
	Path        string                              `json:"path"`
	Parent      string                              `json:"parent,omitempty"`
	Active      bool                                `json:"active"`
	Saved       *codingagent.ProjectTrustStoreEntry `json:"saved"`
	ParentSaved *codingagent.ProjectTrustStoreEntry `json:"parentSaved"`
}

func (a *app) projectTrust(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	s := a.session
	current := r.Header.Get("X-Hiro-Session") == a.SessionID
	a.mu.Unlock()
	if !current {
		accepted(w, errBusy)
		return
	}
	store := codingagent.NewProjectTrustStore(a.agentDir)
	status := trustStatus{
		Path:   codingagent.GetProjectTrustPath(s.CWD()),
		Parent: codingagent.GetProjectTrustParentPath(s.CWD()),
		Active: s.SettingsManager().IsProjectTrusted(),
	}
	var err error
	status.Saved, err = store.GetEntry(status.Path)
	if status.Parent != "" && err == nil {
		status.ParentSaved, err = store.GetEntry(status.Parent)
	}
	if err != nil {
		http.Error(w, "无法读取项目信任设置", http.StatusInternalServerError)
		return
	}
	writeJSON(w, status)
}

func (a *app) saveProjectTrust(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Before    trustStatus `json:"before"`
		Target    string      `json:"target"`
		Trust     bool        `json:"trust"`
		Confirmed bool        `json:"confirmed"`
	}
	if !decode(w, r, &in) {
		return
	}
	id := r.Header.Get("X-Hiro-Session")
	if !in.Confirmed || id == "" || in.Target == "" {
		http.Error(w, "请确认要保存的信任设置", http.StatusBadRequest)
		return
	}
	done := make(chan error, 1)
	err := a.startOperation(id, "trust", func(_ context.Context, s *coding.Session) error {
		// Only a choice derived from the live project can change the store.
		// In particular, trusting its parent clears the project's override.
		path := codingagent.GetProjectTrustPath(s.CWD())
		parent := codingagent.GetProjectTrustParentPath(path)
		if in.Before.Path != path || in.Before.Parent != parent || in.Before.Active != s.SettingsManager().IsProjectTrusted() {
			return errBusy
		}
		for _, option := range codingagent.GetProjectTrustOptions(path, false) {
			if option.SavedPath != in.Target || option.Trusted != in.Trust {
				continue
			}
			expected := map[string]*codingagent.ProjectTrustStoreEntry{path: in.Before.Saved}
			if in.Target == parent {
				expected[parent] = in.Before.ParentSaved
			}
			ok, err := codingagent.NewProjectTrustStore(a.agentDir).SetManyIfCurrent(option.Updates, expected)
			if err != nil {
				return errors.New("无法保存项目信任设置")
			}
			if !ok {
				return errBusy
			}
			return nil
		}
		return errBusy
	}, done)
	if err == nil {
		err = <-done
	}
	if errors.Is(err, errBusy) {
		http.Error(w, errBusy.Error(), http.StatusConflict)
	} else if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
	} else {
		w.WriteHeader(http.StatusNoContent)
	}
}

// Only parse the bundled release notes on demand. Send one version at a time.
var releases = sync.OnceValue(codingagent.BundledChangelogEntries)

func changelog(w http.ResponseWriter, r *http.Request) {
	index := 0
	if raw := r.URL.Query().Get("index"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 || n >= len(releases()) {
			http.Error(w, "更新日志版本无效", http.StatusBadRequest)
			return
		}
		index = n
	}
	var content string
	entries := releases()
	versions := make([]string, len(entries))
	for i, e := range entries {
		versions[i] = e.Version()
	}
	if len(entries) > 0 {
		content = codingagent.NormalizeChangelogLinks(entries[index].Content, versions[index])
	}
	writeJSON(w, map[string]any{"versions": versions, "content": content})
}
