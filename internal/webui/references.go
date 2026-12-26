package webui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/Pi-in-Go/PiG/internal/codingagent"
)

type reference struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// Name completion is bounded, ignores dependency trees and never sends
// file contents. Explicit references are resolved again at submission time.
func (a *app) files(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	cwd := a.CWD
	a.mu.Unlock()
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	root, err := os.OpenRoot(cwd)
	if err != nil {
		http.Error(w, "无法读取工作区", http.StatusBadRequest)
		return
	}
	defer root.Close()
	matches := []string{}
	count := 0
	err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		count++
		if count > 25000 || len(matches) >= 32 {
			return fs.SkipAll
		}
		if err := r.Context().Err(); err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", ".venv", "__pycache__":
				return fs.SkipDir
			}
		} else if d.Type().IsRegular() && strings.Contains(strings.ToLower(name), q) {
			matches = append(matches, name)
		}
		return nil
	})
	if err == nil {
		writeJSON(w, matches)
	}
}

func readWorkspaceFile(cwd, name string) (upload, error) {
	var empty upload
	if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\\n\r\x00") {
		return empty, errors.New("无效的工作区文件名")
	}
	root, err := os.OpenRoot(cwd)
	if err != nil {
		return empty, err
	}
	defer root.Close()
	local, err := filepath.Localize(name)
	if err != nil {
		return empty, err
	}
	info, err := root.Lstat(local)
	if err != nil || !info.Mode().IsRegular() {
		return empty, errors.New("只能引用当前工作区内的普通文件")
	}
	f, err := root.Open(local)
	if err != nil {
		return empty, err
	}
	defer f.Close()
	body, err := io.ReadAll(io.LimitReader(f, (8<<20)+1))
	if err != nil {
		return empty, err
	}
	return upload{Name: filepath.Base(local), Data: body, relative: name}, nil
}

func conversationAttachment(ctx context.Context, h *codingagent.HistoryService, id string) (upload, error) {
	const limit = 20
	var recent []string
	truncated := false
	err := h.WalkConversation(ctx, id, func(record codingagent.HistoryRecord) {
		text, _ := splitAttachments(record.Content)
		if text == "" {
			return
		}
		if len(recent) == limit {
			recent = recent[1:]
			truncated = true
		}
		clip := fmt.Sprintf("%.2048s", text)
		if clip != text {
			clip += "…"
		}
		recent = append(recent, record.Role+": "+clip)
	})
	if err != nil || len(recent) == 0 {
		return upload{}, errors.New("找不到当前工作区内可引用的历史对话")
	}
	if truncated {
		recent = append([]string{"[仅展示最近 20 条对话消息]"}, recent...)
	}
	return upload{Name: "conversation-" + id + ".txt", Data: []byte(strings.Join(recent, "\n\n"))}, nil
}

func (a *app) resolveReferences(ctx context.Context, in *promptInput) error {
	if len(in.References) == 0 {
		return nil
	}
	if len(in.Attachments)+len(in.References) > 8 {
		return errors.New("附件和引用合计不能超过 8 个")
	}
	a.mu.Lock()
	cwd, log := a.CWD, a.session.Inner()
	a.mu.Unlock()
	h := codingagent.NewHistoryService(log, cwd)
	total := 0
	for _, file := range in.Attachments {
		total += len(file.Data)
	}
	for _, ref := range in.References {
		var file upload
		var err error
		switch ref.Kind {
		case "file":
			file, err = readWorkspaceFile(cwd, ref.Value)
		case "session":
			file, err = conversationAttachment(ctx, h, ref.Value)
		default:
			return errors.New("无法识别的引用类型")
		}
		if err != nil {
			return err
		}
		total += len(file.Data)
		if total > 8<<20 {
			return errors.New("附件合计不能超过 8 MiB")
		}
		in.Attachments = append(in.Attachments, file)
	}
	return nil
}
