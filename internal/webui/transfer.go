package webui

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/internal/codingagent"
	"github.com/Pi-in-Go/PiG/internal/sessionentry"
)

// Export a consistent snapshot to a private file. The browser chooses the format,
// never a destination on the host. Release the session before streaming the file.
func (a *app) exportSession(w http.ResponseWriter, r *http.Request) {
	id := r.Header.Get("X-Hiro-Session")
	format := r.URL.Query().Get("format")
	if format != "html" && format != "jsonl" {
		http.Error(w, "仅支持 HTML 或 JSONL", http.StatusBadRequest)
		return
	}
	if id == "" {
		http.Error(w, errBusy.Error(), http.StatusConflict)
		return
	}
	dir, err := os.MkdirTemp("", "hiro-export-")
	if err != nil {
		http.Error(w, "无法创建临时文件", http.StatusInternalServerError)
		return
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "session."+format)
	done := make(chan error, 1)
	err = a.startOnTranscript(id, r.Header.Get("X-Hiro-Transcript"), "export", func(_ context.Context, s *coding.Session) error {
		// The on-disk log also contains abandoned branches. Render both
		// formats from the same active path, including its selected leaf.
		branch, err := s.ExportToJsonl(filepath.Join(dir, "session.jsonl"))
		if err != nil || format == "jsonl" {
			return err
		}
		// Don't add the runtime's private instructions and tool definitions.
		_, err = codingagent.ExportSessionToHTML(branch, path, nil, s.CWD(), codingagent.ShareState{}, "")
		return err
	}, done)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if err := <-done; err != nil {
		http.Error(w, "导出失败，请确认当前会话已保存", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", "attachment; filename=hiro-session."+format)
	http.ServeFile(w, r, path)
}

const maxImportSize = 64 << 20

// Never trust a log's workspace, session ID, parent session path or file name.
// Import as a new session here, preserving entry IDs and the branch structure.
func (a *app) importSession(w http.ResponseWriter, r *http.Request) {
	id := r.Header.Get("X-Hiro-Session")
	a.mu.Lock()
	cwd, current := a.CWD, a.SessionID
	a.mu.Unlock()
	if id == "" || id != current {
		http.Error(w, errBusy.Error(), http.StatusConflict)
		return
	}
	newID, err := codingagent.GenerateSessionID()
	if err != nil {
		http.Error(w, "无法分配会话标识", http.StatusInternalServerError)
		return
	}
	dir, err := os.MkdirTemp("", "hiro-import-")
	if err != nil {
		http.Error(w, "无法创建临时目录", http.StatusInternalServerError)
		return
	}
	path := filepath.Join(dir, newID+".jsonl")
	if err := stageSession(http.MaxBytesReader(w, r.Body, maxImportSize), path, newID, cwd); err != nil {
		_ = os.RemoveAll(dir)
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	err = a.start(id, "import", func(ctx context.Context, s *coding.Session) error {
		defer os.RemoveAll(dir)
		if s.CWD() != cwd {
			return errBusy
		}
		result, err := a.rt.ImportFromJsonl(ctx, path, cwd)
		if err != nil {
			return err
		}
		if result.Cancelled {
			return errors.New("已取消导入")
		}
		return nil
	})
	if err != nil {
		_ = os.RemoveAll(dir)
	}
	accepted(w, err)
}

// The CLI loader tolerates partial log writes. Reject an incomplete upload
// before handing it to the runtime, which would otherwise persist a partial log.
func stageSession(reader io.Reader, path, id, cwd string) (err error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	out := bufio.NewWriter(file)
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(nil, maxImportSize)
	seen := make(map[string]bool)
	header := false
	line := 0
	for scanner.Scan() {
		line++
		data := bytes.TrimSpace(scanner.Bytes())
		if len(data) == 0 {
			continue
		}
		if !header {
			var original codingagent.SessionHeader
			if json.Unmarshal(data, &original) != nil || original.Type != "session" || original.ID == "" || original.Version != codingagent.CurrentSessionVersion {
				return errors.New("请选择当前版本 hiro 导出的 JSONL 会话文件")
			}
			header = true
			if err := json.NewEncoder(out).Encode(codingagent.NewSession(id, cwd).GetHeader()); err != nil {
				return err
			}
			continue
		}
		entry := sessionentry.DecodeSessionEntry(data)
		base := entry.Base()
		_, unknown := entry.(sessionentry.RawEntry)
		msg, isMessage := entry.(sessionentry.MessageEntry)
		if unknown || base.ID == "" || sessionentry.IsJSValue(base.ID) || seen[base.ID] ||
			base.ParentID != nil && !seen[*base.ParentID] || isMessage && msg.Message.Role() == "" {
			return fmt.Errorf("第 %d 行的会话记录无效或父节点缺失", line)
		}
		seen[base.ID] = true
		if _, err := out.Write(data); err != nil {
			return err
		}
		if err := out.WriteByte('\n'); err != nil {
			return err
		}
	}
	if scanner.Err() != nil {
		return errors.New("无法读取会话，请检查文件是否完整且不超过 64 MiB")
	}
	if len(seen) == 0 {
		return errors.New("会话中没有记录")
	}
	return out.Flush()
}
