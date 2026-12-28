package webui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/internal/codingagent"
	"github.com/Pi-in-Go/PiG/internal/filelock"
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

// Archiving is local to the Web UI. Never move a session file or take a
// target path from the index. A replaced log must not inherit its marker.
func (a *app) readArchives() (map[string]string, error) {
	data, err := os.ReadFile(filepath.Join(a.agentDir, "web", "archives.json"))
	items := make(map[string]string)
	if errors.Is(err, os.ErrNotExist) {
		return items, nil
	}
	if err != nil || json.Unmarshal(data, &items) != nil || items == nil {
		return nil, errors.New("无法读取会话归档记录")
	}
	return items, nil
}

func (a *app) searchHistory(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	cwd, workspaces := a.CWD, a.Workspaces
	a.mu.Unlock()
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	archived := r.URL.Query().Get("archived") == "true"
	load := a.sessionStore(cwd).ListAllSessions
	if workspace := r.URL.Query().Get("workspace"); workspace != "" {
		if !hasWorkspace(workspaces, workspace) {
			http.Error(w, "工作区不存在", http.StatusBadRequest)
			return
		}
		load = a.sessionStore(workspace).ListCurrentSessions
	}
	archives, err := a.readArchives()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	infos, err := load(codingagent.SessionListOptions{Context: r.Context()})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	items := []historyItem{}
	for _, info := range infos {
		if !hasWorkspace(workspaces, info.CWD) || (archives[info.Path] == info.ID) != archived {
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

func (a *app) changeHistory(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Action       string `json:"action"`
		LeaveCurrent bool   `json:"leaveCurrent"`
		ID           string `json:"id"`
		CWD          string `json:"cwd"`
		Version      string `json:"version"`
		Confirmed    bool   `json:"confirmed"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Action == "" {
		in.Action = "delete" // legacy confirmed deletion of inactive history
	}
	if in.Action != "archive" && in.Action != "restore" && in.Action != "delete" {
		http.Error(w, "未知历史操作", http.StatusBadRequest)
		return
	}
	if in.Version == "" || in.ID == "" {
		http.Error(w, "缺少会话标识或版本", http.StatusBadRequest)
		return
	}
	if in.Action == "delete" && !in.Confirmed {
		http.Error(w, "请先确认删除所选会话", http.StatusBadRequest)
		return
	}
	id := r.Header.Get("X-Hiro-Session")
	transcript := r.Header.Get("X-Hiro-Transcript")
	leaving := id == in.ID && in.Action != "restore"
	if id == "" || in.LeaveCurrent != leaving || (leaving && transcript == "") {
		http.Error(w, errBusy.Error(), http.StatusConflict)
		return
	}
	done := make(chan error, 1)
	err := a.startOnTranscript(id, transcript, "history", func(ctx context.Context, s *coding.Session) error {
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
		if err != nil || !dir.IsDir() || filepath.Dir(target) != store.SessionDir() || historyVersion(target) != in.Version {
			return errBusy
		}
		lock := filelock.New(filepath.Join(a.agentDir, "web", "archives.lock"))
		ok, err := lock.TryLock()
		if err != nil {
			return err
		}
		if !ok {
			return errBusy
		}
		defer lock.Unlock()
		archives, err := a.readArchives()
		if err != nil {
			return err
		}
		archived := archives[target] == in.ID
		if in.Action == "archive" && archived || in.Action == "restore" && !archived {
			return errBusy
		}
		if in.LeaveCurrent {
			if target != s.Path() || in.CWD != s.CWD() {
				return errBusy
			}
			if err := a.switchTo(ctx, in.CWD, ""); err != nil {
				return err
			}
			// This operation replies synchronously. Refresh the catalog here
			// just as the normal asynchronous workspace switch does.
			plugins := describePlugins(a.rt.Session())
			a.mu.Lock()
			a.plugins = plugins
			a.PluginRevision++
			a.mu.Unlock()
		}
		// Recheck after extension shutdown and startup, which can touch the log.
		dir, err = os.Lstat(store.SessionDir())
		if err != nil || !dir.IsDir() || (in.Action != "restore" && target == a.rt.Session().Path()) || historyVersion(target) != in.Version {
			return errBusy
		}
		if in.Action == "delete" {
			if err := store.DeleteSession(target); err != nil {
				return err
			}
		}
		var warning string
		if archived || in.Action == "archive" {
			if in.Action == "archive" {
				archives[target] = in.ID
			} else {
				delete(archives, target)
			}
			if err := a.saveWebData("archives.json", archives); err != nil {
				if in.Action != "delete" {
					return err
				}
				warning = "会话已删除，但归档记录清理失败"
			}
		}
		a.mu.Lock()
		if warning != "" {
			a.Notice, a.NoticeKind = warning, "warning"
		}
		if in.Action == "delete" {
			delete(a.pausedDrafts, draftOwner{target, in.ID})
			delete(a.controls, sessionOwner{in.CWD, target, in.ID})
		}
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
