package webui

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/coding/piglogin"
	"github.com/Pi-in-Go/PiG/internal/configroot"
)

//go:embed dist
var assets embed.FS

// Serve owns rt through shutdown. A requested port of zero is temporary even
// though the listener already has a concrete address.
func Serve(ctx context.Context, listener net.Listener, rt *coding.Runtime, requestedPort int, requireToken bool, ready func(string)) error {
	a := newApp(ctx, rt)
	token, err := a.accessToken(requestedPort)
	if err != nil {
		return errors.Join(err, a.close())
	}
	a.stableLink = requestedPort != 0
	a.directAccess = a.stableLink && !requireToken
	if err := a.initTasks(); err != nil {
		a.queue.err = err
	} else {
		a.wg.Go(a.schedule)
	}
	server := &http.Server{
		Handler:           a.handler(token),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       time.Minute,
		BaseContext:       func(net.Listener) context.Context { return a.ctx },
	}
	if err := a.start("", "startup", a.bind); err != nil {
		return errors.Join(err, a.close())
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	url := "http://" + listener.Addr().String() + "/"
	if !a.directAccess {
		url += "#" + token
	}
	ready(url)
	select {
	case <-a.ctx.Done():
		// Browsers can preconnect without sending a request. Shutdown waits
		// for such connections to hit the header deadline before closing.
		shutdown, cancel := context.WithTimeout(context.Background(), server.ReadHeaderTimeout+time.Second)
		defer cancel()
		if err = server.Shutdown(shutdown); err != nil {
			_ = server.Close()
		}
		<-done
	case err = <-done:
	}
	return errors.Join(err, a.close())
}

func (a *app) handler(token string) http.Handler {
	static, err := fs.Sub(assets, "dist")
	if err != nil {
		panic(err)
	}
	files := http.FileServerFS(static)
	api := http.NewServeMux()
	api.HandleFunc("GET /api/events", a.events)
	api.HandleFunc("GET /api/messages", func(w http.ResponseWriter, r *http.Request) {
		state, _ := a.snapshot(&cursor{})
		writeJSON(w, state)
	})
	api.HandleFunc("GET /api/models", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		models := a.models
		a.mu.Unlock()
		writeJSON(w, models)
	})
	api.HandleFunc("GET /api/sessions", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		list, err := a.list(r.Context(), q.Get("workspace"), q.Get("ungrouped") == "true")
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, list)
	})
	api.HandleFunc("GET /api/branches", a.branches)
	api.HandleFunc("POST /api/branches", a.changeBranch)
	api.HandleFunc("GET /api/history", a.searchHistory)
	api.HandleFunc("POST /api/history", a.changeHistory)
	api.HandleFunc("GET /api/files", a.files)
	api.HandleFunc("GET /api/directories", a.directories)
	api.HandleFunc("POST /api/workspaces", a.changeWorkspace)
	api.HandleFunc("POST /api/sessions", a.changeSession)
	api.HandleFunc("POST /api/sessions/rename", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name string `json:"name"`
		}
		if !decode(w, r, &in) {
			return
		}
		a.renameSession(w, r, in.Name)
	})
	api.HandleFunc("POST /api/sessions/{id}/activate", a.changeSession)
	api.HandleFunc("POST /api/sessions/export", a.exportSession)
	api.HandleFunc("POST /api/sessions/import", a.importSession)
	api.HandleFunc("GET /api/images/{row}/{index}", a.attachmentImage)
	api.HandleFunc("POST /api/prompt", a.prompt)
	api.HandleFunc("POST /api/compact", a.compact)
	api.HandleFunc("POST /api/compact/abort", a.abortCompact)
	api.HandleFunc("GET /api/accounting", a.accounting)
	api.HandleFunc("POST /api/queue/withdraw", a.withdraw)
	api.HandleFunc("GET /api/tasks", a.listTasks)
	api.HandleFunc("POST /api/tasks", a.changeTask)
	api.HandleFunc("POST /api/abort", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			RunID string `json:"runId"`
		}
		if r.ContentLength != 0 && !decode(w, r, &in) {
			return
		}
		accepted(w, a.stop(r.Header.Get("X-Hiro-Session"), in.RunID))
	})
	api.HandleFunc("GET /api/plugins", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		catalog := a.plugins
		a.mu.Unlock()
		writeJSON(w, catalog)
	})
	api.HandleFunc("POST /api/plugins", a.changePlugin)
	api.HandleFunc("POST /api/plugins/complete", a.completeCommand)
	api.HandleFunc("GET /api/analysis", a.getAnalysis)
	api.HandleFunc("GET /api/analysis/skills", a.analysisSkills)
	api.HandleFunc("POST /api/analysis", a.changeAnalysis)
	api.HandleFunc("GET /api/coding-tools", a.getCodingTools)
	api.HandleFunc("POST /api/coding-tools", a.changeCodingTools)
	api.HandleFunc("GET /api/settings/deepseek", a.deepSeekOptions)
	api.HandleFunc("GET /api/trust", a.projectTrust)
	api.HandleFunc("POST /api/trust", a.saveProjectTrust)
	api.HandleFunc("GET /api/changelog", changelog)
	api.HandleFunc("GET /api/reports", a.reportOptions)
	api.HandleFunc("POST /api/reports", a.createReport)
	api.HandleFunc("GET /api/scoped-models", a.scopedModels)
	api.HandleFunc("POST /api/scoped-models", a.changeScopedModels)
	api.HandleFunc("POST /api/model/cycle", a.cycleModel)
	api.HandleFunc("GET /api/accounts", a.accounts)
	api.HandleFunc("POST /api/login", a.login)
	api.HandleFunc("POST /api/logout", a.logout)
	api.HandleFunc("POST /api/settings", a.changeSetting)
	api.HandleFunc("POST /api/model", func(w http.ResponseWriter, r *http.Request) {
		var selected model
		if !decode(w, r, &selected) {
			return
		}
		accepted(w, a.startRequest(r, "model", func(_ context.Context, s *coding.Session) error {
			return setModel(s, selected)
		}))
	})
	api.HandleFunc("POST /api/ui-response", func(w http.ResponseWriter, r *http.Request) {
		var in answer
		if !decode(w, r, &in) {
			return
		}
		if !a.respond(in) {
			http.Error(w, "invalid or expired dialog", http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; connect-src 'self'; img-src 'self' data: blob:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		// SSH/VS Code forwarding can change the port seen by the browser.
		origin := r.Header.Get("Origin")
		if !localHost(r.Host) ||
			(origin != "" && origin != "http://"+r.Host) || r.Header.Get("Sec-Fetch-Site") == "cross-site" && r.URL.Path != "/" {
			http.Error(w, "local access only", http.StatusForbidden)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			if !a.authorized(r, token) {
				http.Error(w, "invalid access token", http.StatusUnauthorized)
				return
			}
			api.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if r.URL.Path == "/hiro.png" {
			// Another terminal may have changed /sprite since the last page load.
			variant := piglogin.LoadVariant(configroot.Dir())
			png, err := piglogin.SpriteImagePNG(variant.ID)
			if err != nil {
				png, err = piglogin.SpriteImagePNG(piglogin.DefaultID)
			}
			if err != nil {
				http.NotFound(w, r)
				return
			}
			http.ServeContent(w, r, "hiro.png", time.Time{}, bytes.NewReader(png))
			return
		}
		files.ServeHTTP(w, r)
	})
}

func localHost(authority string) bool {
	switch authority {
	case "localhost", "127.0.0.1", "[::1]":
		return true // the browser omits the default port
	}
	host, port, err := net.SplitHostPort(authority)
	if err != nil || (host != "127.0.0.1" && host != "localhost" && host != "::1") {
		return false
	}
	n, err := strconv.ParseUint(port, 10, 16)
	return err == nil && n > 0
}

func (a *app) renameSession(w http.ResponseWriter, r *http.Request, name string) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 100 {
		http.Error(w, "会话名称应为 1 到 100 个字符", http.StatusBadRequest)
		return
	}
	accepted(w, a.startRequest(r, "rename", func(_ context.Context, s *coding.Session) error {
		if err := s.SetSessionName(name); err != nil {
			return err
		}
		a.mu.Lock()
		a.Modified = time.Now().UnixMilli()
		a.mu.Unlock()
		return nil
	}))
}

func (a *app) changeSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	accepted(w, a.startRequest(r, "session", func(ctx context.Context, _ *coding.Session) error {
		return a.switchTo(ctx, a.rt.CWD(), id)
	}))
}

func accepted(w http.ResponseWriter, err error) {
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	return decodeLimited(w, r, v, 2)
}

func decodeLimited(w http.ResponseWriter, r *http.Request, v any, mib int64) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, mib<<20))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		http.Error(w, fmt.Sprintf("invalid JSON (%d MiB limit)", mib), http.StatusBadRequest)
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}

func writeEvent(w http.ResponseWriter, value any) bool {
	data, err := json.Marshal(value)
	if err != nil {
		return false
	}
	controller := http.NewResponseController(w)
	_ = controller.SetWriteDeadline(time.Now().Add(30 * time.Second))
	_, err = fmt.Fprintf(w, "data: %s\n\n", data)
	return err == nil && controller.Flush() == nil
}

// A closed change channel wakes all subscribers. Each writes its own latest
// frame at most 30 times per second; no browser can stall agent delivery.
func (a *app) events(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	if a.stableLink {
		w.Header().Set("X-Hiro-Stable-Link", "1")
	}
	if r.Method == http.MethodHead {
		return
	}
	var c cursor
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	for {
		update, changed := a.snapshot(&c)
		if !writeEvent(w, update) {
			return
		}
		// Summary chunks are counted by the session, not emitted as chat
		// deltas. Only sample that counter during an active compaction.
		var progress <-chan time.Time
		if update.Compaction != nil {
			progress = time.After(500 * time.Millisecond)
		}
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
		case <-progress:
		case <-changed:
			select {
			case <-r.Context().Done():
				return
			case <-time.After(time.Second / 30):
			}
		}
	}
}
