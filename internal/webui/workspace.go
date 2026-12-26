package webui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/internal/atomicfile"
	"github.com/Pi-in-Go/PiG/internal/codingagent"
	"github.com/Pi-in-Go/PiG/internal/configroot"
)

type workspace struct {
	Path string `json:"path"`
	Name string `json:"name,omitempty"`
}

func hasWorkspace(items []workspace, path string) bool {
	return slices.ContainsFunc(items, func(w workspace) bool { return w.Path == path })
}

// Opening the CLI's initial cwd is always possible, even when a bookmarked
// directory is offline. Only check its existence when switching to it.
func (a *app) loadWorkspaces() []workspace {
	items := []workspace{{Path: a.CWD}}
	data, err := os.ReadFile(filepath.Join(a.agentDir, "web", "workspaces.json"))
	var saved []workspace
	if err == nil && json.Unmarshal(data, &saved) == nil {
		for _, w := range saved {
			if w.Path == a.CWD {
				items[0] = w
			} else if filepath.IsAbs(w.Path) && !hasWorkspace(items, w.Path) {
				items = append(items, w)
			}
		}
	}
	return items
}

func (a *app) saveWebData(name string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Join(a.agentDir, "web")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	return atomicfile.WriteFile(filepath.Join(dir, name), append(data, '\n'), 0600)
}

func workspacePath(path string) (string, error) {
	// Explorer's Copy as path includes surrounding quotes.
	if len(path) >= 2 && path[0] == '"' && path[len(path)-1] == '"' {
		path = path[1 : len(path)-1]
	}
	path = configroot.ExpandTilde(path)
	if filepath.Separator == '/' && strings.HasPrefix(path, "\\\\") {
		parts := strings.SplitN(strings.ReplaceAll(path[2:], "\\", "/"), "/", 3)
		if len(parts) >= 2 && (strings.EqualFold(parts[0], "wsl.localhost") || strings.EqualFold(parts[0], "wsl$")) {
			if parts[1] == "" || !strings.EqualFold(parts[1], os.Getenv("WSL_DISTRO_NAME")) {
				return "", errors.New("请选择正在运行 Hiro 的 WSL 发行版中的目录")
			}
			path = "/"
			if len(parts) == 3 {
				path += parts[2]
			}
		}
	}
	if len(path) >= 3 && path[1] == ':' && (path[2] == '\\' || path[2] == '/') &&
		(filepath.Separator == '/') && codingagent.IsWSL(os.Getenv, os.ReadFile) {
		drive := strings.ToLower(path[:1])
		if drive >= "a" && drive <= "z" {
			path = filepath.Join("/mnt", drive, strings.ReplaceAll(path[3:], "\\", "/"))
		}
	}
	if !filepath.IsAbs(path) {
		return "", errors.New("请输入服务器上的绝对目录路径")
	}
	path = filepath.Clean(path)
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return "", errors.New("目录不存在或无法访问")
	}
	return path, nil
}

// Directory browsing is authenticated just like the session API. Only return
// folder names, never a handler for serving arbitrary local files.
func (a *app) directories(w http.ResponseWriter, r *http.Request) {
	path, err := workspacePath(r.URL.Query().Get("path"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	files, err := os.ReadDir(path)
	if err != nil {
		http.Error(w, "无法读取目录", http.StatusBadRequest)
		return
	}
	entries := []string{}
	for _, f := range files {
		if f.IsDir() {
			entries = append(entries, f.Name())
		} else if f.Type()&os.ModeSymlink != 0 {
			if fi, err := os.Stat(filepath.Join(path, f.Name())); err == nil && fi.IsDir() {
				entries = append(entries, f.Name())
			}
		}
	}
	writeJSON(w, map[string]any{"path": path, "parent": filepath.Dir(path), "entries": entries, "separator": string(filepath.Separator)})
}

type workspaceChange struct {
	workspace
	Action    string `json:"action"`
	SessionID string `json:"sessionId"`
}

func (a *app) changeWorkspace(w http.ResponseWriter, r *http.Request) {
	var in workspaceChange
	if !decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if utf8.RuneCountInString(in.Name) > 80 {
		http.Error(w, "工作区名称最多 80 个字符", http.StatusBadRequest)
		return
	}
	switch in.Action {
	case "add", "activate":
		path, err := workspacePath(in.Path)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		in.Path = path
	case "rename", "remove":
	default:
		http.Error(w, "unknown workspace action", http.StatusBadRequest)
		return
	}
	accepted(w, a.start(r.Header.Get("X-Hiro-Session"), "workspace", func(ctx context.Context, s *coding.Session) error {
		a.mu.Lock()
		items := slices.Clone(a.Workspaces)
		a.mu.Unlock()
		index := slices.IndexFunc(items, func(item workspace) bool { return item.Path == in.Path })
		if index < 0 && in.Action != "add" {
			return errors.New("工作区不存在")
		}
		switch in.Action {
		case "remove":
			if in.Path == s.CWD() {
				return errors.New("请先切换到其他工作区")
			}
			items = slices.Delete(items, index, index+1)
		case "rename":
			items[index].Name = in.Name
		case "add", "activate":
			if err := a.switchTo(ctx, in.Path, in.SessionID); err != nil {
				return err
			}
			if index < 0 {
				items = append(items, in.workspace)
			} else if in.Action == "add" && in.Name != "" {
				items[index].Name = in.Name
			} else {
				return nil
			}
		}
		if err := a.saveWebData("workspaces.json", items); err != nil {
			return err
		}
		a.mu.Lock()
		a.Workspaces = items
		a.mu.Unlock()
		return nil
	}))
}
