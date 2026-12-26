package webui

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/coding/extension"
	"github.com/Pi-in-Go/PiG/coding/piglogin"
	"github.com/Pi-in-Go/PiG/internal/codingagent/permissions"
)

func testApp(t *testing.T) *app {
	a := &app{ctx: t.Context()}
	a.changed = make(chan struct{})
	a.reset([]message{})
	return a
}

func TestCommandCompletionUsesCurrentCatalog(t *testing.T) {
	a := testApp(t)
	a.PluginRevision = 2
	var prefixes []string
	a.plugins.completions = map[string]extension.ArgumentCompletionsFunc{
		"project": func(prefix string) ([]extension.AutocompleteItem, error) {
			prefixes = append(prefixes, prefix)
			return []extension.AutocompleteItem{{Value: prefix + "one", Label: "First"}}, nil
		},
	}
	handler := a.handler("private")
	for _, tc := range []struct{ body, want string }{
		{`{"name":"project","prefix":"open ","revision":2}`, `[{"value":"open one","label":"First"}]`},
		{`{"name":"project","prefix":"old","revision":1}`, "[]"},
		{`{"name":"unknown","prefix":"","revision":2}`, "[]"},
	} {
		req := httptest.NewRequest(http.MethodPost, "http://localhost/api/plugins/complete", strings.NewReader(tc.body))
		req.Header.Set("Authorization", "Bearer private")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != tc.want {
			t.Errorf("%s: %d %s", tc.body, w.Code, w.Body)
		}
	}
	if len(prefixes) != 1 || prefixes[0] != "open " {
		t.Fatalf("unexpected completion calls %q", prefixes)
	}
}

func TestWebLogoFollowsTerminalSprite(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HIRO_HOME", home)
	handler := testApp(t).handler("private")
	for _, id := range []string{"", "hiro-wave", "unknown"} {
		if id != "" {
			if err := piglogin.SaveVariant(home, id); err != nil {
				t.Fatal(err)
			}
		}
		req := httptest.NewRequest(http.MethodGet, "http://localhost:3080/hiro.png", nil)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		want, _, ok := piglogin.SpriteImageBase64(piglogin.FindVariant(id))
		if !ok || w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/png" ||
			base64.StdEncoding.EncodeToString(w.Body.Bytes()) != want {
			t.Errorf("logo differs from terminal sprite for selection %q", id)
		}
	}
}

func TestWebLocalAccess(t *testing.T) {
	handler := testApp(t).handler("private")
	for _, tc := range []struct {
		path, host, origin, token string
		want                      int
	}{
		{"/", "localhost:3080", "", "", 200},
		{"/api/messages", "localhost", "http://localhost", "private", 200},
		{"/api/messages", "localhost:88888", "", "private", 403},
		{"/api/messages", "127.0.0.1:3080", "", "", 401},
		{"/api/messages?token=private", "127.0.0.1:3080", "", "other", 401},
		{"/api/messages", "example.com:3080", "", "private", 403},
		{"/api/messages", "localhost:3080", "http://localhost:3081", "private", 403},
		{"/api/messages", "127.0.0.1:3080", "null", "private", 403},
		{"/api/messages", "localhost:8844", "http://localhost:8844", "private", 200},
		{"/api/messages", "[::1]:9988", "", "private", 200},
	} {
		r := httptest.NewRequest(http.MethodGet, "http://"+tc.host+tc.path, nil)
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		if tc.token != "" {
			r.Header.Set("Authorization", "Bearer "+tc.token)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != tc.want || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%s %s: got %d, want %d", tc.host, tc.path, w.Code, tc.want)
		}
	}
	for _, body := range []string{"{}", "{", `{"message":" "}`, `{"message":"hi"}{}`, `{"command":"bash"}`} {
		r := httptest.NewRequest(http.MethodPost, "http://localhost:3080/api/prompt", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer private")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 400 {
			t.Errorf("invalid prompt %s: got %d", body, w.Code)
		}
	}
}

func TestWebDirectAccess(t *testing.T) {
	const origin = "http://127.0.0.1:9080"
	a := testApp(t)
	a.directAccess = true
	direct := a.handler("private")
	protected := testApp(t).handler("private")
	for _, tc := range []struct {
		handler                      http.Handler
		method, site, origin, marker string
		auth                         string
		want                         int
	}{
		{direct, "GET", "same-origin", "", "1", "", 200},
		{direct, "GET", "same-origin", "", "", "", 401},
		{direct, "GET", "", "", "1", "", 401},
		{direct, "GET", "same-site", "", "1", "", 401},
		{direct, "GET", "cross-site", "", "1", "", 403},
		{direct, "GET", "same-origin", "", "1", "Bearer wrong", 401},
		{direct, "GET", "", "", "", "Bearer private", 200},
		{direct, "POST", "same-origin", "", "1", "", 401},
		{direct, "POST", "same-origin", "http://127.0.0.1:9081", "1", "", 403},
		{direct, "POST", "same-origin", origin, "1", "", 400}, // authenticated, empty prompt
		{protected, "GET", "same-origin", "", "1", "", 401},
		{protected, "POST", "same-origin", origin, "1", "", 401},
	} {
		path := "/api/messages"
		if tc.method == "POST" {
			path = "/api/prompt"
		}
		r := httptest.NewRequest(tc.method, origin+path, nil)
		r.Header.Set("Sec-Fetch-Site", tc.site)
		r.Header.Set("Origin", tc.origin)
		r.Header.Set("X-Hiro-Web", tc.marker)
		r.Header.Set("Authorization", tc.auth)
		w := httptest.NewRecorder()
		tc.handler.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("%s site=%q origin=%q marker=%q auth=%q: got %d, want %d", tc.method, tc.site, tc.origin, tc.marker, tc.auth, w.Code, tc.want)
		}
	}
}

func TestWebFeedCursors(t *testing.T) {
	a := testApp(t)
	var fast, slow cursor
	a.observe(agent.MessageEndEvent{Message: agent.AgentMessage{User: &agent.UserMessage{Content: ai.UserText("hello")}}})
	first, changed := a.snapshot(&fast)
	if len(first.Messages) != 1 || first.Messages[0].Text != "hello" || first.Modified == 0 {
		t.Fatal(first)
	}
	a.observe(agent.MessageUpdateEvent{AssistantMessageEvent: ai.TextDeltaEvent{Delta: "你"}})
	a.observe(agent.MessageUpdateEvent{AssistantMessageEvent: ai.TextDeltaEvent{Delta: "好"}})
	select {
	case <-changed:
	default:
		t.Fatal("subscriber not woken")
	}
	live, _ := a.snapshot(&fast)
	if live.From != 1 || len(live.Messages) != 0 || live.Partial.Text != "你好" {
		t.Fatal(live)
	}
	a.observe(agent.MessageEndEvent{Message: agent.AgentMessage{Assistant: &agent.AssistantMessage{Content: []ai.AssistantContentBlock{
		ai.ThinkingContent{Thinking: "private", Redacted: true}, ai.TextContent{Text: "你好"}, ai.ToolCall{ID: "call-1", Name: "read"},
	}}}})
	a.observe(agent.ToolExecutionStartEvent{ToolCallID: "call-1", ToolName: "read"})
	tail, _ := a.snapshot(&fast)
	if tail.From != 1 || len(tail.Messages) != 1 || tail.Partial != nil || !tail.Tools["call-1"].Running {
		t.Fatal(tail)
	}
	a.observe(agent.MessageEndEvent{Message: agent.AgentMessage{ToolResult: &agent.ToolResultMessage{
		ToolCallID: "call-1", ToolName: "read", Content: []ai.ToolResultMessageContent{ai.TextContent{Text: "output"}}, Details: "private",
	}}})
	full, _ := a.snapshot(&slow)
	raw, err := json.Marshal(full)
	if err != nil || strings.Contains(string(raw), "private") || len(full.Messages) != 3 || full.Messages[2].Result.Output != "output" || len(full.Tools) != 0 {
		t.Fatalf("snapshot: %s, %v", raw, err)
	}
	a.reset([]message{{Role: "user", Text: "new"}})
	for _, c := range []*cursor{&fast, &slow} {
		f, _ := a.snapshot(c)
		if f.From != 0 || len(f.Messages) != 1 || f.Messages[0].Text != "new" || f.Modified != 0 {
			t.Fatal(f)
		}
	}
}

func TestWebDialogOrderingAndCancellation(t *testing.T) {
	a := testApp(t)
	ui := &browserUI{UIContext: extension.NoopUIContext, app: a}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	started := make(chan struct{}, 2)
	ctx = extension.WithCallInitiation(ctx, func() { started <- struct{}{} })
	wait := func() {
		t.Helper()
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal("dialog not published")
		}
	}
	choices := make(chan permissions.ApprovalChoice, 2)
	ask := func(id string) {
		r, _ := ui.Prompt(ctx, permissions.Request{ToolCallID: id, ToolName: "write"}, permissions.Decision{})
		choices <- r.Choice
	}
	go ask("one")
	wait()
	go ask("two")
	wait()
	first, _ := a.snapshot(&cursor{})
	if first.Dialog.CallID != "one" || a.respond(answer{ID: "other", Confirmed: true}) {
		t.Fatal("wrong request accepted")
	}
	if !a.respond(answer{ID: first.Dialog.ID, Confirmed: true}) || a.respond(answer{ID: first.Dialog.ID, Confirmed: true}) {
		t.Fatal("decision was not single-use")
	}
	if <-choices != permissions.ChoiceAllowOnce {
		t.Fatal("unexpected approval result")
	}
	second, _ := a.snapshot(&cursor{})
	if second.Dialog.CallID != "two" {
		t.Fatal("lost concurrent dialog")
	}
	cancel()
	if <-choices != permissions.ChoiceDeny {
		t.Fatal("cancellation allowed a tool")
	}
	if a.respond(answer{ID: second.Dialog.ID, Confirmed: true}) {
		t.Fatal("stale response accepted")
	}
	timeout := float64(5)
	if ok, err := ui.Confirm(t.Context(), "confirm", "", extension.ExtensionUIDialogOptions{Timeout: &timeout}); ok || !errors.Is(err, context.Canceled) {
		t.Fatalf("timeout: %v, %v", ok, err)
	}
}
