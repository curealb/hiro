package webui

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
)

func reportHTTP(t *testing.T, a *app, kind string, in *reportRequest, want int) *httptest.ResponseRecorder {
	t.Helper()
	path, method := "http://localhost/api/reports", http.MethodPost
	if in == nil {
		method, path = http.MethodGet, path+"?kind="+kind
	}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer private")
	req.Header.Set("X-Hiro-Session", a.SessionID)
	w := httptest.NewRecorder()
	a.handler("private").ServeHTTP(w, req)
	if w.Code != want {
		t.Fatalf("report %s returned %d, want %d: %.180s", kind, w.Code, want, w.Body)
	}
	return w
}

func reportChoice(t *testing.T, a *app, kind string) reportRequest {
	t.Helper()
	r := reportHTTP(t, a, kind, nil, http.StatusOK)
	in := reportRequest{Confirmed: true}
	if err := json.Unmarshal(r.Body.Bytes(), &in.Preview); err != nil {
		t.Fatal(err)
	}
	return in
}

func TestReportShareConsent(t *testing.T) {
	a, s := analysisTestApp(t)
	var uploads atomic.Int32
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uploads.Add(1)
		body, err := io.ReadAll(r.Body)
		if err != nil || !bytes.Contains(body, []byte("private example")) || !bytes.Contains(body, []byte("pi.share")) {
			t.Errorf("missing branch or presentation data: %v", err)
		}
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
		case "/upload":
			fmt.Fprintf(w, `{"artifact":{"canonical_url":"http://%s/view/secret"}}`, r.Host)
		default:
			t.Error("followed a redirect")
		}
	}))
	defer gateway.Close()
	t.Setenv("PI_SHARE_GATEWAY_URL", gateway.URL+"/upload?credential=hidden")
	if _, err := s.Inner().AppendMessage(agent.AgentMessage{User: &agent.UserMessage{Content: ai.UserText("private example")}}); err != nil {
		t.Fatal(err)
	}
	in := reportChoice(t, a, "share")
	if in.Preview.Target != gateway.URL || in.Preview.Standard {
		t.Fatalf("unexpected share target %q", in.Preview.Target)
	}
	for _, mutate := range []func(*reportRequest){
		func(in *reportRequest) { in.Confirmed = false },
		func(in *reportRequest) { in.Preview.SessionID = "wrong" },
		func(in *reportRequest) { in.Preview.Target += "/other" },
		func(in *reportRequest) { in.Preview.LeafID += "-old" },
		func(in *reportRequest) { in.Preview.Revision++ },
	} {
		stale := in
		mutate(&stale)
		want := http.StatusConflict
		if !stale.Confirmed {
			want = http.StatusBadRequest
		}
		reportHTTP(t, a, "", &stale, want)
	}
	t.Setenv("PI_SHARE_GATEWAY_URL", gateway.URL+"/redirect")
	reportHTTP(t, a, "", &in, http.StatusConflict)
	if uploads.Load() != 0 {
		t.Fatal("uploaded without consent to the current target")
	}
	redirect := reportChoice(t, a, "share")
	reportHTTP(t, a, "", &redirect, http.StatusBadRequest)
	t.Setenv("PI_SHARE_GATEWAY_URL", gateway.URL+"/upload?credential=hidden")
	w := reportHTTP(t, a, "", &in, http.StatusOK)
	if uploads.Load() != 2 || !strings.Contains(w.Body.String(), gateway.URL+"/view/secret") || a.Notice != "" || a.Error != "" {
		t.Fatal("unexpected upload count, link or public status")
	}
}

func TestReportZipContents(t *testing.T) {
	a, s := analysisTestApp(t)
	if err := s.SettingsManager().SetShellCommandPrefix("export TOKEN=private-setup"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Inner().AppendMessage(agent.AgentMessage{User: &agent.UserMessage{Content: ai.UserText("sensitive message")}}); err != nil {
		t.Fatal(err)
	}
	rev := s.Inner().Revision()
	for _, kind := range []string{"metadata", "transcript"} {
		in := reportChoice(t, a, kind)
		in.Hint = "test description"
		w := reportHTTP(t, a, "", &in, http.StatusOK)
		zipFile, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
		if err != nil {
			t.Fatal(err)
		}
		files := make(map[string]string)
		for _, file := range zipFile.File {
			r, err := file.Open()
			if err != nil {
				t.Fatal(err)
			}
			data, err := io.ReadAll(r)
			_ = r.Close()
			if err != nil {
				t.Fatal(err)
			}
			files[file.Name] = string(data)
		}
		if !strings.Contains(files["report.json"], in.Hint) || files["diagnostics.json"] == "" ||
			strings.Contains(files["report.json"]+files["diagnostics.json"], "sensitive message") || files["summary.md"] != "" {
			t.Fatalf("unexpected %s metadata or diagnostics", kind)
		}
		if !strings.Contains(files["report.json"], "shellCommandPrefix") || strings.Contains(files["report.json"], "private-setup") {
			t.Fatalf("shell setup was not redacted from %s", kind)
		}
		if (kind == "transcript") != strings.Contains(files["session.jsonl"], "sensitive message") {
			t.Fatalf("incorrect transcript for %s", kind)
		}
		if s.Inner().Revision() != rev {
			t.Fatal("downloading a report changed durable history")
		}
	}
}

type reportProvider struct {
	endpoint string
	calls    atomic.Int32
}

func (*reportProvider) ID() string   { return "report-provider" }
func (*reportProvider) Close() error { return nil }
func (p *reportProvider) Auth() ai.ProviderAuth {
	return ai.ProviderAuth{APIKey: &ai.APIKeyAuth{Resolve: func(context.Context, ai.APIKeyAuthInput) (*ai.AuthResult, error) {
		return &ai.AuthResult{Auth: ai.ModelAuth{APIKey: "test", BaseURL: p.endpoint}}, nil
	}}}
}

func (p *reportProvider) Stream(context.Context, ai.TranscriptContext, ai.StreamOptions) (*ai.AssistantMessageEventStream, error) {
	p.calls.Add(1)
	msg := &ai.AssistantMessage{Content: []ai.AssistantContentBlock{ai.TextContent{Text: "test summary"}}, StopReason: ai.StopReasonStop}
	stream := ai.NewAssistantMessageEventStream()
	_ = stream.Push(ai.DoneEvent{Message: msg, Reason: msg.StopReason})
	return stream, nil
}

func TestReportSummaryDestination(t *testing.T) {
	a, s := analysisTestApp(t)
	if _, err := s.Inner().AppendMessage(agent.AgentMessage{User: &agent.UserMessage{Content: ai.UserText("private turn")}}); err != nil {
		t.Fatal(err)
	}
	const approved = "https://approved.invalid/chat?key=secret"
	p := &reportProvider{endpoint: "https://other.invalid/chat"}
	model := &ai.Model{ID: "test", Provider: p, ProviderMeta: ai.ProviderMetadata{ProviderID: p.ID(), BaseURL: approved}}
	s.Agent().SetStreamFunction(func(ctx context.Context, m *ai.Model, transcript ai.TranscriptContext, opts ai.StreamOptions) (*ai.AssistantMessageEventStream, error) {
		return p.Stream(ctx, transcript, opts)
	})
	unknown := *model
	unknown.ProviderMeta.BaseURL = ""
	s.Agent().SetModel(&unknown)
	reportHTTP(t, a, "summary", nil, http.StatusBadRequest)
	s.Agent().SetModel(model)
	in := reportChoice(t, a, "summary")
	in.Hint = "private hint"
	if in.Preview.Target != "report-provider/test (https://approved.invalid)" {
		t.Fatal("incorrect preview destination")
	}
	for _, endpoint := range []string{"https://other.invalid/chat", "https://approved.invalid/other?key=secret"} {
		p.endpoint = endpoint
		reportHTTP(t, a, "", &in, http.StatusBadRequest)
		if p.calls.Load() != 0 {
			t.Fatal("auth rerouted the summary to an unapproved destination")
		}
	}
	p.endpoint = approved
	reportHTTP(t, a, "", &in, http.StatusOK)
	if p.calls.Load() != 1 {
		t.Fatal("confirmed summary was not sent exactly once")
	}
}

// Default streams can resolve the endpoint lazily, after the session has
// prepared the summary. Cover both backends of ModelRuntime.StreamSimple.
func TestReportSummaryRuntimeDestination(t *testing.T) {
	_, s := analysisTestApp(t)
	const approved = "https://approved.invalid/v1"
	p := &reportProvider{}
	model := &ai.Model{ID: "test", Provider: p, ProviderMeta: ai.ProviderMetadata{ProviderID: p.ID(), BaseURL: approved}}
	models := ai.CreateModels()
	models.SetProvider(&ai.ModelsProvider{
		ID: p.ID(), Auth: p.Auth(),
		StreamSimple: func(ctx context.Context, m *ai.Model, transcript ai.TranscriptContext, opts ai.StreamOptions) (*ai.AssistantMessageEventStream, error) {
			return p.Stream(ctx, transcript, opts)
		},
	})
	ctx := ai.WithModelTarget(t.Context(), model)
	for _, backend := range []struct {
		name string
		call func(context.Context, *ai.Model, ai.Context, ...ai.StreamOptions) *ai.AssistantMessage
	}{{"runtime", s.ModelRuntime().CompleteSimple}, {"registry", models.CompleteSimple}} {
		before := p.calls.Load()
		p.endpoint = "https://other.invalid/v1"
		if msg := backend.call(ctx, model, ai.Context{}); msg.StopReason != ai.StopReasonError || p.calls.Load() != before {
			t.Fatalf("%s accepted changed destination", backend.name)
		}
		p.endpoint = approved
		if msg := backend.call(ctx, model, ai.Context{}); msg.StopReason != ai.StopReasonStop || p.calls.Load() != before+1 {
			t.Fatalf("%s rejected approved destination: %s", backend.name, msg.ErrorMessage)
		}
	}
}
