package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/internal/analysis"
	"github.com/Pi-in-Go/PiG/internal/analysis/runner"
)

func TestCodingToolsWeb(t *testing.T) {
	t.Setenv("ENABLE_TOOL_SEARCH", "true")
	cwd, dir := t.TempDir(), t.TempDir()
	manager, err := coding.NewInMemorySessionManager(cwd)
	if err != nil {
		t.Fatal(err)
	}
	factory := func(_ context.Context, opts coding.CreateAgentSessionRuntimeOptions) (coding.CreateAgentSessionRuntimeResult, error) {
		services, err := coding.CreateAgentSessionServices(coding.CreateAgentSessionServicesOptions{AgentDir: dir, CWD: opts.CWD})
		if err != nil {
			return coding.CreateAgentSessionRuntimeResult{}, err
		}
		t.Cleanup(func() { services.Close() })
		s, err := coding.NewSession(services, coding.SessionOptions{
			Model:          &ai.Model{ID: "test", ProviderMeta: ai.ProviderMetadata{ProviderID: "offline"}},
			SessionManager: opts.SessionManager, ResourceLoader: coding.NoResources,
		})
		return coding.CreateAgentSessionRuntimeResult{Session: s, Services: services}, err
	}
	rt, err := coding.CreateAgentSessionRuntime(t.Context(), factory, coding.CreateAgentSessionRuntimeOptions{CWD: cwd, AgentDir: dir, SessionManager: manager})
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(t.Context(), rt)
	defer a.close()
	if err := a.bind(t.Context(), rt.Session()); err != nil {
		t.Fatal(err)
	}
	handler := a.handler("private")
	request := func(id string, in codingToolsRequest, status int) codingToolsState {
		t.Helper()
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		method := http.MethodPost
		if in.Action == "" {
			method = http.MethodGet
		}
		req := httptest.NewRequest(method, "http://localhost/api/coding-tools", bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer private")
		req.Header.Set("X-Hiro-Session", id)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s: %d %s", in.Action, w.Code, w.Body)
		}
		var out codingToolsState
		if status == http.StatusOK {
			if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
		}
		return out
	}
	id := a.SessionID
	state := request(id, codingToolsRequest{}, 200)
	if !slices.Contains(state.Active.Tools, "spawn_agent") || !slices.Equal(state.Tools, analysis.CodingToolNames()) ||
		!slices.Equal(state.AgentTools, analysis.ChildToolNames()) || !slices.Contains(rt.Session().ActiveToolNames(), "spawn_agent") {
		t.Fatalf("missing coding tools: %+v", state)
	}
	if toggleTool(rt.Session(), "spawn_agent", false) == nil ||
		slices.ContainsFunc(describePlugins(rt.Session()).Tools, func(r resource) bool { return r.Name == "spawn_agent" }) {
		t.Fatal("managed tool leaked into the generic/plugin toggle path")
	}
	defaults := state.Defaults.Clone()
	defaults.Tools = []string{"update_plan"}
	defaults.ToolSearch = "false"
	state = request(id, codingToolsRequest{Action: "defaults", Config: defaults}, 200)
	if !slices.Equal(state.Defaults.Tools, defaults.Tools) || !slices.Contains(state.Active.Tools, "spawn_agent") {
		t.Fatalf("defaults affected the current session: %+v", state)
	}
	cfg := state.Active.Clone()
	cfg.Tools = []string{"exec_command"}
	request(id, codingToolsRequest{Action: "configure", Config: cfg}, 400)
	if !slices.Contains(rt.Session().ActiveToolNames(), "spawn_agent") {
		t.Fatal("invalid config replaced the current tools")
	}
	cfg.Tools = []string{"load_skill"}
	cfg.ToolSearch = "true"
	state = request(id, codingToolsRequest{Action: "configure", Config: cfg}, 200)
	if !slices.Equal(state.Active.Tools, cfg.Tools) || !slices.Equal(state.Defaults.Tools, defaults.Tools) ||
		slices.Contains(rt.Session().ActiveToolNames(), "spawn_agent") {
		t.Fatalf("session override: %+v", state)
	}
	if _, err := rt.Session().CodingSkillPrompt("builtin:code-scout", "inspect"); err != nil {
		t.Fatalf("manual skill unavailable before discovery: %v", err)
	}
	if slices.Contains(rt.Session().ActiveToolNames(), "tool_search") {
		if slices.Contains(rt.Session().ActiveToolNames(), "load_skill") || toggleTool(rt.Session(), "tool_search", false) == nil {
			t.Fatal("deferred skill leaked or managed discovery was disabled via plugins")
		}
	}
	if state.Active.ToolSearch != "true" || state.Defaults.ToolSearch != "false" {
		t.Fatal("loading mode override leaked into defaults")
	}
	if err := a.switchTo(t.Context(), cwd, ""); err != nil {
		t.Fatal(err)
	}
	request(id, codingToolsRequest{Action: "configure", Config: cfg}, 409)
	state = request(a.SessionID, codingToolsRequest{}, 200)
	if !slices.Equal(state.Active.Tools, defaults.Tools) || !slices.Contains(rt.Session().ActiveToolNames(), "update_plan") {
		t.Fatalf("new session failed to use global defaults: %+v", state)
	}
	request(a.SessionID, codingToolsRequest{Action: "skill", Skill: "builtin:code-scout"}, 202)
	a.wg.Wait()
	if a.Error == "" || len(a.history) != 0 {
		t.Fatalf("disabled skill reached the model: %q, %+v", a.Error, a.history)
	}
	defaults.AgentModel = "unavailable/model"
	request(a.SessionID, codingToolsRequest{Action: "defaults", Config: defaults}, 400)
	// Simulate a model that was available when the user saved this choice.
	sm := rt.Session().SettingsManager()
	if err := sm.SetCodingToolsConfig(defaults); err != nil {
		t.Fatal(err)
	}
	if err := sm.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := a.switchTo(t.Context(), cwd, ""); err != nil {
		t.Fatal(err)
	}
	state = request(a.SessionID, codingToolsRequest{}, 200)
	if len(state.Active.Tools) != 0 || a.NoticeKind != "warning" || state.Defaults.AgentModel != defaults.AgentModel {
		t.Fatalf("missing child model should leave the UI available for repair: %+v", state)
	}
}

func TestCodingAgentFeed(t *testing.T) {
	a := testApp(t)
	var c cursor
	a.setCodingAgents([]runner.MemberInfo{{ID: "agent-1", Task: "read files", Status: "running"}})
	first, _ := a.snapshot(&c)
	a.setCodingAgents([]runner.MemberInfo{{ID: "agent-1", Status: "completed", Result: "done"}})
	last, _ := a.snapshot(&c)
	refresh, _ := a.snapshot(&cursor{})
	if first.CodingAgents[0].Status != "running" || last.CodingAgents[0].Result != "done" || !slices.Equal(last.CodingAgents, refresh.CodingAgents) {
		t.Fatal("lost or mutated agent progress")
	}
	check := func(want bool) {
		t.Helper()
		f, _ := a.snapshot(&c)
		b, err := json.Marshal(f)
		if err != nil || bytes.Contains(b, []byte(`"codingAgents"`)) != want || len(f.CodingAgents) != 0 {
			t.Fatalf("agent delta: %s, %v", b, err)
		}
	}
	check(false)
	a.reset(nil)
	check(true)
}
