package webui

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/internal/analysis"
)

func analysisTestApp(t *testing.T) (*app, *coding.Session) {
	t.Helper()
	cwd, dir := t.TempDir(), t.TempDir()
	services, err := coding.CreateAgentSessionServices(coding.CreateAgentSessionServicesOptions{AgentDir: dir, CWD: cwd})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(services.Close)
	manager, err := coding.NewInMemorySessionManager(cwd)
	if err != nil {
		t.Fatal(err)
	}
	session, err := coding.NewSession(services, coding.SessionOptions{
		Model:          &ai.Model{ID: "test", ProviderMeta: ai.ProviderMetadata{ProviderID: "offline"}},
		SessionManager: manager, ResourceLoader: coding.NoResources,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	a := testApp(t)
	a.session, a.agentDir, a.CWD, a.SessionID = session, dir, cwd, session.ID()
	t.Cleanup(func() {
		a.mu.Lock()
		if a.abort != nil {
			a.abort()
		}
		a.cancelDialogs()
		a.mu.Unlock()
		a.wg.Wait()
		a.endAnalysis()
	})
	return a, session
}

func analysisHTTP(handler http.Handler, id string, in analysisRequest) *httptest.ResponseRecorder {
	method := http.MethodPost
	if in.Action == "" {
		method = http.MethodGet
	}
	raw, _ := json.Marshal(in)
	req := httptest.NewRequest(method, "http://localhost/api/analysis", bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer private")
	req.Header.Set("X-Hiro-Session", id)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	return w
}

func TestAnalysisDefaultsRepair(t *testing.T) {
	a, session := analysisTestApp(t)
	handler := a.handler("private")
	call := func(in analysisRequest, want int) analysisSnapshot {
		t.Helper()
		w := analysisHTTP(handler, session.ID(), in)
		if w.Code != want {
			t.Fatalf("%s: %d %s", in.Action, w.Code, w.Body)
		}
		var state analysisSnapshot
		if want == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &state); err != nil {
				t.Fatal(err)
			}
		}
		return state
	}
	sm := session.SettingsManager()
	malformed := []byte(`{"keep":42,"analysis":{"tools":"invalid","future":true}}`)
	damage := func() {
		if err := os.WriteFile(sm.GlobalPath(), malformed, 0600); err != nil {
			t.Fatal(err)
		}
		sm.Reload()
	}
	damage()
	start := analysisRequest{Action: "start", Root: a.CWD}
	call(start, 400)
	recovery := call(analysisRequest{}, 200)
	if !recovery.DefaultsInvalid || !reflect.DeepEqual(recovery.Defaults, analysis.DefaultConfig()) || recovery.Active != nil {
		t.Fatalf("unexpected recovery: %+v", recovery)
	}
	call(analysisRequest{Action: "defaults"}, 400)
	if raw, err := os.ReadFile(sm.GlobalPath()); err != nil || !bytes.Equal(raw, malformed) {
		t.Fatalf("overwrote settings before repair: %s %v", raw, err)
	}
	recovery.Defaults.Tools = []string{"read"}
	repaired := call(analysisRequest{Action: "defaults", Config: recovery.Defaults}, 200)
	if repaired.DefaultsInvalid || !reflect.DeepEqual(repaired.Defaults, recovery.Defaults) {
		t.Fatalf("unexpected repair: %+v", repaired)
	}
	sm.Reload()
	s := call(start, 200)
	damage()
	snapshot := call(analysisRequest{}, 200)
	if !snapshot.DefaultsInvalid || snapshot.Active == nil || s.Active == nil || !reflect.DeepEqual(snapshot.Active, s.Active) {
		t.Fatalf("live session lost: %+v", snapshot)
	}
	call(analysisRequest{Action: "close", ID: s.Active.ID}, 200)
}

// Exercise admission and cancellation at the HTTP boundary with no model
// credentials. A pending analysis decision must never leak to a later turn.
func TestAnalysisAbort(t *testing.T) {
	a, session := analysisTestApp(t)
	cwd := a.CWD
	a.Notice = "keep the existing coding notice"
	handler := a.handler("private")
	post := func(id string, in analysisRequest) *httptest.ResponseRecorder {
		return analysisHTTP(handler, id, in)
	}
	start := analysisRequest{Action: "start", Root: cwd}
	if w := post("stale", start); w.Code != http.StatusConflict {
		t.Fatalf("stale: %d", w.Code)
	}
	if w := post(session.ID(), start); w.Code != 200 {
		t.Fatalf("start: %s", w.Body)
	}
	if w := post(session.ID(), analysisRequest{Action: "close", ID: "stale"}); w.Code != 400 {
		t.Fatal("accepted stale ID")
	}
	id := a.analysisState.ID
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- post(session.ID(), analysisRequest{Action: "prompt", ID: id, Text: "inspect"}) }()
	timeout := time.After(5 * time.Second)
	var dialogID string
	for dialogID == "" {
		a.mu.Lock()
		changed := a.changed
		if len(a.pending) > 0 {
			dialogID = a.pending[0].ID
		}
		a.mu.Unlock()
		if dialogID != "" {
			break
		}
		select {
		case <-changed:
		case w := <-done:
			t.Fatalf("prompt ended before confirmation: %s", w.Body)
		case <-timeout:
			t.Fatal("no confirmation")
		}
	}
	if err := a.stop(session.ID(), ""); err != nil {
		t.Fatal(err)
	}
	if w := <-done; w.Code != http.StatusBadRequest {
		t.Fatalf("cancelled prompt: %d", w.Code)
	}
	if a.respond(answer{ID: dialogID, Confirmed: true}) || len(a.analysisState.Messages) != 0 ||
		a.Notice != "keep the existing coding notice" || a.PluginRevision != 0 || len(a.history) != 0 {
		t.Fatal("cancelled dialog or analysis leaked into the coding session")
	}
	if w := post(session.ID(), analysisRequest{Action: "close", ID: id}); w.Code != 200 || a.analysisState != nil {
		t.Fatalf("close: %s", w.Body)
	}
}
