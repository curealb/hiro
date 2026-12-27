package webui

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/internal/codingagent"
)

// A preview never exports the branch or contacts a service. The browser echoes
// the exact decision so a stale dialog cannot disclose a different branch.
type reportPreview struct {
	Kind      string `json:"kind"`
	SessionID string `json:"sessionId"`
	Revision  uint64 `json:"revision"`
	LeafID    string `json:"leafId"`
	Target    string `json:"target"`
	Standard  bool   `json:"standard,omitempty"`
	Endpoint  string `json:"endpoint"`
}

type reportRequest struct {
	Preview   reportPreview `json:"preview"`
	Confirmed bool          `json:"confirmed"`
	Hint      string        `json:"hint,omitempty"`
}

func previewReport(s *coding.Session, kind string, m *ai.Model) (reportPreview, string, error) {
	log := s.Inner()
	p := reportPreview{Kind: kind, SessionID: s.ID(), Revision: log.Revision(), LeafID: branchLeaf(log)}
	var endpoint string
	identity := kind
	switch kind {
	case "share":
		if p.LeafID == "" {
			return p, "", errors.New("当前会话没有可分享的内容")
		}
		endpoint, p.Standard = codingagent.ConfiguredShareGateway()
		u, err := url.Parse(endpoint)
		if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
			return p, "", errors.New("请检查分享服务地址")
		}
		p.Target = u.Scheme + "://" + u.Host
	case "summary":
		if m == nil || m.ID == "" || m.ProviderMeta.ProviderID == "" || p.LeafID == "" {
			return p, "", errors.New("生成摘要需要已配置的模型和会话内容")
		}
		if coding.IsVirtualModel(m) {
			return p, "", errors.New("无法预先确认虚拟模型的实际服务商，请切换到具体模型后再生成摘要")
		}
		p.Target = m.ProviderMeta.ProviderID + "/" + m.ID
		endpoint = m.ProviderMeta.BaseURL
		u, err := url.Parse(endpoint)
		if err != nil || u.Hostname() == "" || u.Scheme != "https" && u.Scheme != "http" {
			return p, "", errors.New("无法核对摘要模型的服务地址，请切换模型或仅下载诊断信息")
		}
		p.Target += " (" + u.Scheme + "://" + u.Host + ")"
		// The display label alone cannot distinguish IDs containing slashes.
		identity = fmt.Sprintf("%s/%q/%q/%q", kind, m.ProviderMeta.ProviderID, m.ID, m.ProviderMeta.API)
	case "metadata", "transcript":
		p.Target = "download"
	default:
		return p, "", errors.New("未知报告类型")
	}
	// Bind paths and query parameters too, without returning secrets in them.
	p.Endpoint = fmt.Sprintf("%x", sha256.Sum256([]byte(identity+"\x00"+endpoint)))
	return p, endpoint, nil
}

func (a *app) reportOptions(w http.ResponseWriter, r *http.Request) {
	id := r.Header.Get("X-Hiro-Session")
	a.mu.Lock()
	if id == "" || id != a.SessionID || a.Busy != "" {
		a.mu.Unlock()
		http.Error(w, errBusy.Error(), http.StatusConflict)
		return
	}
	s := a.session
	a.mu.Unlock()
	p, _, err := previewReport(s, r.URL.Query().Get("kind"), s.Model())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, p)
}

func (a *app) createReport(w http.ResponseWriter, r *http.Request) {
	var in reportRequest
	if !decode(w, r, &in) {
		return
	}
	if !in.Confirmed || utf8.RuneCountInString(in.Hint) > 4000 || (in.Preview.Kind == "share" && in.Hint != "") {
		http.Error(w, "请检查内容并确认所选操作", http.StatusBadRequest)
		return
	}
	id := r.Header.Get("X-Hiro-Session")
	if id == "" || id != in.Preview.SessionID {
		http.Error(w, errBusy.Error(), http.StatusConflict)
		return
	}
	var dir, name, link string
	done := make(chan error, 1)
	err := a.startOperation(id, "report", func(ctx context.Context, s *coding.Session) error {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		stop := context.AfterFunc(r.Context(), cancel)
		defer stop()
		model := s.Model()
		p, endpoint, err := previewReport(s, in.Preview.Kind, model)
		if err != nil || p != in.Preview {
			return errBusy
		}
		if p.Kind == "summary" {
			ctx = ai.WithModelTarget(ctx, model)
		}
		if p.Kind == "share" {
			// A redirect would change the destination the user confirmed.
			client := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			}}
			link, err = codingagent.UploadSessionShare(ctx, s.Inner(), reportShareState(s), endpoint, client)
			if err != nil {
				// Neither untrusted gateway errors nor the configured URL (which
				// can contain secrets) should be sent to the UI.
				return errors.New("未取得有效分享链接，上传可能已完成，请核对后再操作")
			}
			return nil
		}
		bundle, err := bugReport(ctx, s, a.agentDir, in)
		if err != nil {
			return err
		}
		name = codingagent.BugReportArchiveFileName(bundle.Metadata.ID)
		dir, err = os.MkdirTemp("", "hiro-report-")
		if err != nil || codingagent.WriteBugReportArchive(bundle, filepath.Join(dir, name)) != nil {
			return errors.New("无法创建诊断压缩包，请检查临时目录")
		}
		return nil
	}, done)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	// Wait for the writer even on a disconnected request before cleaning up.
	err = <-done
	if dir != "" {
		defer os.RemoveAll(dir)
	}
	if errors.Is(err, errBusy) {
		http.Error(w, err.Error(), http.StatusConflict)
	} else if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
	} else if in.Preview.Kind == "share" {
		writeJSON(w, map[string]string{"url": link})
	} else {
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", "attachment; filename="+name)
		http.ServeFile(w, r, filepath.Join(dir, name))
	}
}

func reportShareState(s *coding.Session) codingagent.ShareState {
	return codingagent.NewShareState(codingagent.AgentStateSystemPrompt(s.Messages()), s.Agent().Tools())
}

func bugReport(ctx context.Context, s *coding.Session, agentDir string, in reportRequest) (codingagent.BugReportBundle, error) {
	var summary *string
	if in.Preview.Kind == "summary" {
		text, err := s.SummarizeForBugReport(ctx, in.Hint)
		if err != nil {
			return codingagent.BugReportBundle{}, errors.New("摘要生成失败，请检查模型设置或选择仅下载诊断信息")
		}
		summary = &text
	}
	sc := &codingagent.SlashContext{
		AgentDir: agentDir, CurrentSession: s.Inner,
		ShareState: func() codingagent.ShareState { return reportShareState(s) },
		BugReportInputs: func() (codingagent.BugReportInputs, error) {
			sm := s.SettingsManager()
			inputs := codingagent.BugReportInputs{
				Version: codingagent.InstalledPigVersion, Model: s.Model(),
				ThinkingLevel: string(s.ThinkingLevel()), MessageCount: len(s.Messages()),
				GlobalSettings: sm.GetGlobalSettings(), ProjectSettings: sm.GetProjectSettings(),
			}
			if inputs.Model != nil {
				inputs.Provider = s.ModelRegistry().BugReportProviderInfo(inputs.Model.ProviderMeta.ProviderID)
			}
			if runner := s.ExtensionRunner(); runner != nil {
				inputs.ExtensionPaths = runner.ExtensionPaths()
			}
			return inputs, nil
		},
	}
	opts := codingagent.BugReportOptions{Hint: in.Hint, IncludeSession: in.Preview.Kind == "transcript"}
	bundle, err := codingagent.BuildBugReportBundle(sc, opts, summary)
	if err != nil {
		return bundle, errors.New("无法读取当前会话的诊断信息")
	}
	// The crash log belongs to the entire installation. A browser download
	// must not disclose another session or clear the log on the host.
	bundle.Diagnostics.Crashes = slices.DeleteFunc(bundle.Diagnostics.Crashes, func(c codingagent.CrashRecord) bool {
		return c.SessionFile == nil || s.Path() == "" || *c.SessionFile != s.Path()
	})
	return bundle, nil
}
