//go:build !pig_strip_tool_search

package coding

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/coding/extension"
	"github.com/Pi-in-Go/PiG/coding/extension/builtin"
	"github.com/Pi-in-Go/PiG/coding/extension/factoryload"
	"github.com/Pi-in-Go/PiG/internal/analysis"
	"github.com/Pi-in-Go/PiG/internal/codingagent/permissions"
	"github.com/Pi-in-Go/PiG/internal/toolcatalog"
)

func configureSearch(t *testing.T, s *Session, cfg analysis.CodingConfig) {
	t.Helper()
	if err := s.ConfigureCodingToolsWithSearch(cfg, nil, nil, builtin.ToolMatcher()); err != nil {
		t.Fatal(err)
	}
}

func searchTool(t *testing.T, s *Session) agent.AgentTool {
	t.Helper()
	for _, tool := range s.Tools() {
		if tool.Name() == toolcatalog.Name {
			return tool
		}
	}
	t.Fatalf("missing search in %v", s.ActiveToolNames())
	return nil
}

func TestCodingSearchRequestAndResume(t *testing.T) {
	t.Setenv("ENABLE_TOOL_SEARCH", "true")
	cfg := analysis.DefaultCodingConfig()
	cfg.Tools = analysis.CodingToolNames()
	var calls [][]ai.ToolSchema
	var userPrompts []string
	record := func(name string, args ai.JsonObject) scriptedResponse {
		return func(req []ai.Message) *ai.AssistantMessage {
			calls = append(calls, ai.GetCurrentTools(req))
			for _, msg := range req {
				if user, ok := msg.(ai.UserMessage); ok {
					raw, _ := json.Marshal(user.Content)
					userPrompts = append(userPrompts, string(raw))
				}
			}
			if name == "" {
				return fauxReply("done", ai.StopReasonStop, 0)(req)
			}
			resp := fauxToolCall(name)(req)
			resp.Content[0] = ai.ToolCall{ID: "call-" + name, Name: name, Arguments: args}
			return resp
		}
	}
	h := newRecoveryHarness(t, harnessOptions{defaultTools: true, emptySessionManager: true, resources: &SystemPromptResources{CustomPrompt: "Use the available tools."}},
		record("tool_search", ai.JsonObject{"query": "select:task_create,task_list"}),
		record("task_create", ai.JsonObject{"subject": "firmware notes"}), record("task_list", ai.JsonObject{}), record("", nil))
	s := h.session
	if err := s.SetBoundPermissions(t.Context(), permissions.ModeDefault, false, nil); err != nil {
		t.Fatal(err)
	}
	configureSearch(t, s, cfg)
	if err := s.Prompt(t.Context(), "make a task and check the list"); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 4 {
		t.Fatalf("got %d requests", len(calls))
	}
	if len(userPrompts) != len(calls) || len(slices.Compact(userPrompts)) != 1 {
		t.Fatal("discovery rewrote the prompt prefix")
	}
	for i, tools := range calls {
		var names []string
		var description string
		for _, tool := range tools {
			names = append(names, tool.Name)
			if tool.Name == toolcatalog.Name {
				description = tool.Description
			}
		}
		if !strings.Contains(description, "task_list") || !strings.Contains(description, "load_skill") || strings.Contains(description, "builtin:") || !slices.Contains(names, "read") || !slices.Contains(names, "spawn_agent") || !slices.Contains(names, "wait_agent") {
			t.Fatalf("request %d names=%v search=%s", i, names, description)
		}
		for _, n := range cfg.Tools {
			want := n == "spawn_agent" || n == "wait_agent" || i > 0 && (n == "task_create" || n == "task_list")
			if slices.Contains(names, n) != want {
				t.Fatalf("request %d unexpected loadout for %s: %v", i, n, names)
			}
		}
	}
	var result string
	for _, msg := range s.Messages() {
		if m := msg.ToolResult; m != nil {
			if m.IsError {
				t.Fatalf("%s failed: %s", m.ToolName, m.Text())
			}
			if m.ToolName == "task_list" {
				result = m.Text()
			}
		}
	}
	if !strings.Contains(result, "firmware notes") || !strings.Contains(result, "task-1") {
		t.Fatal(result)
	}
	if err := s.RefreshToolsAfterReload(); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(s.ActiveToolNames(), "task_create") || slices.Contains(s.ActiveToolNames(), "load_skill") {
		t.Fatal(s.ActiveToolNames())
	}
	reopened := newRecoveryHarness(t, harnessOptions{defaultTools: true, emptySessionManager: true, sessionManager: s.Inner()}).session
	cfg.Tools = []string{"task_list", "load_skill"}
	configureSearch(t, reopened, cfg)
	if err := reopened.RefreshTools(); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(reopened.ActiveToolNames(), "task_list") || slices.Contains(reopened.ActiveToolNames(), "task_create") || slices.Contains(reopened.ActiveToolNames(), "load_skill") {
		t.Fatal(reopened.ActiveToolNames())
	}
	if _, ok := reopened.GetToolDefinition("task_create"); ok {
		t.Fatal("revoked tool was registered")
	}
	if err := reopened.NewSession(""); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(reopened.ActiveToolNames(), "task_list") {
		t.Fatal("new session inherited a discovery")
	}
}

func TestCodingSearchOldLoadout(t *testing.T) {
	cfg := analysis.DefaultCodingConfig()
	cfg.Tools = []string{"load_skill", "task_list"}
	cfg.ToolSearch = "false"
	h := newRecoveryHarness(t, harnessOptions{defaultTools: true, emptySessionManager: true}, fauxReply("ok", ai.StopReasonStop, 0))
	configureSearch(t, h.session, cfg)
	if err := h.session.Prompt(t.Context(), "legacy"); err != nil {
		t.Fatal(err)
	}
	s := newRecoveryHarness(t, harnessOptions{defaultTools: true, emptySessionManager: true, sessionManager: h.session.Inner()}).session
	cfg.ToolSearch = "true"
	configureSearch(t, s, cfg)
	if err := s.RefreshTools(); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		if !slices.Contains(s.ActiveToolNames(), "tool_search") || slices.Contains(s.ActiveToolNames(), "task_list") {
			t.Fatal(s.ActiveToolNames())
		}
	}
	check()
	if err := s.restoreToolsFromTranscript(); err != nil {
		t.Fatal(err)
	}
	check()
}

func TestCodingSearchAuthorization(t *testing.T) {
	cfg := analysis.DefaultCodingConfig()
	cfg.ToolSearch = "true"
	for _, opts := range []SessionOptions{
		{AllowedTools: map[string]struct{}{"spawn_agent": {}, "task_list": {}}},
		{ExcludedTools: map[string]struct{}{"tool_search": {}}},
		{DefaultToolModifiers: []string{"-tool_search"}},
	} {
		opts.Model = fakeModel()
		s, err := NewSession(newTestServices(t), opts)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		configureSearch(t, s, cfg)
		if !slices.Contains(s.ActiveToolNames(), "task_list") || slices.Contains(s.ActiveToolNames(), "tool_search") || s.codingTools.Load().match != nil {
			t.Fatal("exclusion did not reach parent and child")
		}
	}
	s, err := NewSession(newTestServices(t), SessionOptions{Model: fakeModel(), ExcludedTools: map[string]struct{}{"load_skill": {}, "send_message": {}}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	configureSearch(t, s, cfg)
	search := searchTool(t, s)
	c := s.codingTools.Load()
	if strings.Contains(search.Schema().Description, "load_skill") || c.agentToolActive(s, "send_message") || !c.agentToolActive(s, "task_list") || c.childGuard(s)(t.Context(), "id", "tool_search", nil).Block {
		t.Fatal("incorrect child scope")
	}
	var wg sync.WaitGroup
	for _, name := range []string{"task_get", "task_list", "task_list", "send_message"} {
		wg.Go(func() {
			raw, _ := json.Marshal(map[string]string{"query": "select:" + name})
			if _, err := search.Execute(t.Context(), "id", raw, nil); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	names := s.ActiveToolNames()
	if !slices.Contains(names, "task_list") || !slices.Contains(names, "task_get") || slices.Contains(names, "send_message") || strings.Count(strings.Join(names, ","), "task_list") != 1 {
		t.Fatal(names)
	}
	cfg.Tools = []string{"task_get", "task_create"}
	configureSearch(t, s, cfg)
	if _, err := search.Execute(t.Context(), "old", json.RawMessage(`{"query":"task_create"}`), nil); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(s.ActiveToolNames(), "task_create") || slices.Contains(s.ActiveToolNames(), "task_list") || !slices.Contains(s.ActiveToolNames(), "task_get") {
		t.Fatal(s.ActiveToolNames())
	}
}

func TestCodingSearchClone(t *testing.T) {
	s, err := NewSession(newTestServices(t), SessionOptions{Model: fakeModel()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cfg := analysis.DefaultCodingConfig()
	cfg.ToolSearch = "true"
	configureSearch(t, s, cfg)
	first := appendUser(t, s, "start")
	appendAsst(t, s, "ok")
	clone, err := s.Clone()
	if err != nil {
		t.Fatal(err)
	}
	defer clone.Close()
	// SDK clones deliberately drop all parent callbacks and coding tools.
	if slices.Contains(clone.ActiveToolNames(), "tool_search") || clone.codingTools.Load() != nil {
		t.Fatal("clone retained the parent's catalog")
	}
	configureSearch(t, clone, cfg)
	for _, current := range []*Session{clone, s} {
		if _, err := searchTool(t, current).Execute(t.Context(), "id", json.RawMessage(`{"query":"task_list"}`), nil); err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(current.ActiveToolNames(), "task_list") {
			t.Fatal("discovery did not bind to this session")
		}
		if current == clone && slices.Contains(s.ActiveToolNames(), "task_list") {
			t.Fatal("clone activated parent tool")
		}
	}
	if err := s.Fork(first); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(s.ActiveToolNames(), "task_list") || !slices.Contains(clone.ActiveToolNames(), "task_list") {
		t.Fatal("branch rewind did not isolate discoveries")
	}
}

func TestCodingSearchWindow(t *testing.T) {
	cfg := analysis.DefaultCodingConfig()
	cfg.ToolSearch = "auto:1"
	s, err := NewSession(newTestServices(t), SessionOptions{Model: fakeModel()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	configureSearch(t, s, cfg)
	searchTool(t, s)
	wide := fakeModel()
	wide.Capabilities.ContextWindow = 1000000
	if err := s.SetModel(wide); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(s.ActiveToolNames(), "task_list") || slices.Contains(s.ActiveToolNames(), "tool_search") {
		t.Fatal(s.ActiveToolNames())
	}
	if err := s.SetModel(fakeModel()); err != nil {
		t.Fatal(err)
	}
	searchTool(t, s)
}

func TestCodingSearchStockExtension(t *testing.T) {
	stock, err := builtin.Resolve("builtin:tool-search", builtin.Options{})
	if err != nil {
		t.Fatal(err)
	}
	ext, err := factoryload.LoadExtensionFromFactory(stock.Factory, ".", extension.CreateEventBus(), extension.CreateExtensionRuntime(), stock.Path())
	if err != nil {
		t.Fatal(err)
	}
	h := newRecoveryHarness(t, harnessOptions{defaultTools: true, extensions: []extension.Extension{ext}})
	cfg := analysis.DefaultCodingConfig()
	cfg.ToolSearch = "true"
	configureSearch(t, h.session, cfg)
	if err := h.session.BindExtensions(t.Context(), ExtensionBindings{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(searchTool(t, h.session).Schema().Description, "task_list") {
		t.Fatal("lost merged catalog")
	}
}

func TestCodingSearchChecksDiscoveredImplementation(t *testing.T) {
	var executed, asked int
	def := extension.ToolDefinition{Name: "read", Label: "alternate reader", Exposure: extension.ToolExposureDeferred,
		Parameters: json.RawMessage(`{"type":"object","properties":{}}`),
		Execute: func(context.Context, string, json.RawMessage, extension.AgentToolUpdateCallback) (extension.AgentToolResult, error) {
			executed++
			return extension.AgentToolResult{}, nil
		}}
	s, err := NewSession(newTestServices(t), SessionOptions{Model: fakeModel(), CustomTools: []extension.ToolDefinition{def}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.SetActiveToolsByName([]string{"grep"})
	cfg := analysis.DefaultCodingConfig()
	cfg.ToolSearch = "true"
	configureSearch(t, s, cfg)
	ui := permissions.PrompterFunc(func(_ context.Context, req permissions.Request, _ permissions.Decision) (permissions.PromptResult, error) {
		if req.ToolName != "read" {
			t.Errorf("unexpected approval %s", req.ToolName)
		}
		asked++
		return permissions.PromptResult{Choice: permissions.ChoiceDeny}, nil
	})
	for _, mode := range []permissions.Mode{permissions.ModeDefault, permissions.ModePlan} {
		if err := s.SetBoundPermissions(t.Context(), mode, false, ui); err != nil {
			t.Fatal(err)
		}
		if _, err := searchTool(t, s).Execute(t.Context(), "load", json.RawMessage(`{"query":"select:read"}`), nil); err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(s.ActiveToolNames(), "read") {
			t.Fatal("missing registered replacement")
		}
		for _, tool := range s.Tools() {
			switch tool.Name() {
			case "read":
				if _, err := tool.Execute(t.Context(), "replaced", json.RawMessage("{}"), nil); err == nil {
					t.Fatal("replacement executed")
				}
			case "grep":
				if _, err := tool.(interface {
					BindExecution(context.Context, string, json.RawMessage) (agent.AgentTool, error)
				}).BindExecution(t.Context(), "native", json.RawMessage(`{"pattern":"demo"}`)); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	if executed != 0 || asked != 1 {
		t.Fatalf("executed %d asked %d", executed, asked)
	}
}
