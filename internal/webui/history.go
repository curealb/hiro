package webui

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/internal/codingagent"
)

type historyItem struct {
	summary
	Version string `json:"version,omitempty"`
}

// Recheck the file the user confirmed, including changes that do not alter
// the last message timestamp. Never accept a file path from the browser.
func historyVersion(path string) string {
	stat, err := os.Lstat(path)
	if err != nil || !stat.Mode().IsRegular() {
		return ""
	}
	return fmt.Sprintf("%d-%d", stat.ModTime().UnixNano(), stat.Size())
}

func (a *app) searchHistory(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	cwd, workspaces := a.CWD, a.Workspaces
	a.mu.Unlock()
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	infos, err := a.sessionStore(cwd).ListAllSessions(codingagent.SessionListOptions{Context: r.Context()})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	items := []historyItem{}
	for _, info := range infos {
		if !hasWorkspace(workspaces, info.CWD) {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(info.Name), q) && !strings.Contains(strings.ToLower(info.ID), q) &&
			!strings.Contains(strings.ToLower(info.CWD), q) && !strings.Contains(strings.ToLower(info.AllMessagesText), q) {
			continue
		}
		name := info.Name
		if name == "" {
			name, _ = splitAttachments(strings.TrimSpace(info.FirstMessage))
		}
		items = append(items, historyItem{
			summary{info.CWD, info.ID, fmt.Sprintf("%.100s", name), info.Modified.UnixMilli()},
			historyVersion(info.Path),
		})
	}
	writeJSON(w, items)
}

func (a *app) deleteHistory(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID        string `json:"id"`
		CWD       string `json:"cwd"`
		Version   string `json:"version"`
		Confirmed bool   `json:"confirmed"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !in.Confirmed || in.Version == "" || in.ID == "" {
		http.Error(w, "请先确认删除所选会话", http.StatusBadRequest)
		return
	}
	id := r.Header.Get("X-Hiro-Session")
	if id == "" || id == in.ID {
		http.Error(w, errBusy.Error(), http.StatusConflict)
		return
	}
	done := make(chan error, 1)
	err := a.startOperation(id, "delete", func(ctx context.Context, s *coding.Session) error {
		a.mu.Lock()
		known := hasWorkspace(a.Workspaces, in.CWD)
		running := slices.ContainsFunc(a.queue.jobs, func(t task) bool { return t.State == "running" && t.SessionID == in.ID })
		a.mu.Unlock()
		if !known || running {
			return errBusy
		}
		store := a.sessionStore(in.CWD)
		infos, err := store.ListCurrentSessions(codingagent.SessionListOptions{Context: ctx})
		if err != nil {
			return err
		}
		var target string
		for _, info := range infos {
			if info.ID == in.ID {
				if target != "" || info.CWD != in.CWD {
					return errBusy
				}
				target = info.Path
			}
		}
		dir, err := os.Lstat(store.SessionDir())
		if err != nil || !dir.IsDir() || filepath.Dir(target) != store.SessionDir() || target == s.Path() || historyVersion(target) != in.Version {
			return errBusy
		}
		if err := store.DeleteSession(target); err != nil {
			return err
		}
		a.mu.Lock()
		delete(a.pausedDrafts, draftOwner{target, in.ID})
		a.HistoryRevision++
		a.mu.Unlock()
		return nil
	}, done)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	select {
	case err := <-done:
		if errors.Is(err, errBusy) {
			http.Error(w, err.Error(), http.StatusConflict)
		} else if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
		} else {
			w.WriteHeader(http.StatusNoContent)
		}
	case <-r.Context().Done():
	}
}
