package webui

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/coding"
)

// Exercise admission and cancellation at the HTTP boundary with no model
// credentials. A pending analysis decision must never leak to a later turn.
func TestAnalysisAbort(t *testing.T) {
	cwd, dir := t.TempDir(), t.TempDir()
	services, err := coding.CreateAgentSessionServices(coding.CreateAgentSessionServicesOptions{AgentDir: dir, CWD: cwd})
	if err != nil {
		t.Fatal(err)
	}
	defer services.Close()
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
	defer session.Close()
	a := testApp(t)
	a.session, a.agentDir, a.CWD, a.SessionID = session, dir, cwd, session.ID()
	a.Notice = "keep the existing coding notice"
	handler := a.handler("private")
	post := func(id string, in analysisRequest) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(in)
		req := httptest.NewRequest(http.MethodPost, "http://localhost/api/analysis", bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer private")
		req.Header.Set("X-Hiro-Session", id)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}
	start := analysisRequest{Action: "start", Root: cwd}
	if w := post("stale", start); w.Code != http.StatusConflict {
		t.Fatalf("stale: %d", w.Code)
	}
	if w := post(session.ID(), start); w.Code != 200 {
		t.Fatalf("start: %s", w.Body)
	}
	defer func() {
		a.mu.Lock()
		if a.abort != nil {
			a.abort()
		}
		a.cancelDialogs()
		a.mu.Unlock()
		a.wg.Wait()
		a.endAnalysis()
	}()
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
	if err := a.stop(session.ID()); err != nil {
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
