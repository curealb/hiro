package coding

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/internal/codingagent"
	"github.com/Pi-in-Go/PiG/internal/codingagent/permissions"
)

func TestHistoryToolSelection(t *testing.T) {
	mods := []string{"+history_search", "+history_read"}
	for _, tc := range []struct {
		name         string
		options      SessionOptions
		defaults     []string
		search, read bool
	}{
		{"default", SessionOptions{}, nil, false, false},
		{"wildcard", SessionOptions{AllowedTools: map[string]struct{}{"*": {}}}, nil, false, false},
		{"mods", SessionOptions{DefaultToolModifiers: mods}, nil, true, true},
		{"settings", SessionOptions{}, mods, true, true},
		{"exclude", SessionOptions{DefaultToolModifiers: mods, ExcludedTools: map[string]struct{}{"history_read": {}}}, nil, true, false},
		{"allowed", SessionOptions{AllowedTools: map[string]struct{}{"history_read": {}}}, nil, false, true},
		{"memory", SessionOptions{NoSession: true, DefaultToolModifiers: mods}, nil, false, false},
		{"disabled", SessionOptions{NoTools: "all"}, mods, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := newTestServicesWithSettings(t, codingagent.Settings{DefaultTools: tc.defaults})
			tc.options.Model = fakeModel()
			s, err := NewSession(svc, tc.options)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			names := s.ActiveToolNames()
			wantGuidance := 0
			if tc.search || tc.read {
				wantGuidance = 1
			}
			if slices.Contains(names, "history_search") != tc.search || slices.Contains(names, "history_read") != tc.read || strings.Count(s.SystemPrompt(), historyGuidance) != wantGuidance {
				t.Fatalf("names=%v prompt=%s", names, s.SystemPrompt())
			}
		})
	}
}

func TestHistoryToolsAgentLoop(t *testing.T) {
	svc := newTestServices(t)
	dir := t.TempDir()
	old, err := codingagent.NewSessionManagerWithDir(svc.CWD(), dir).Create("old", "")
	if err != nil {
		t.Fatal(err)
	}
	id, err := old.AppendMessage(agent.AgentMessage{User: &agent.UserMessage{Role: "user", Content: ai.UserText("历史内存泄漏")}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = old.AppendBashExecution(codingagent.BashExecutionMessage{Command: "go test -run TestLeak", Output: "stable-repro TOKEN=myfakevalue", ExitCode: new(1)}); err != nil {
		t.Fatal(err)
	}
	provider := &scriptedProvider{responses: []scriptedResponse{
		admissionResponse("history_search", "query", "历史内存泄漏"),
		func(msgs []ai.Message) *ai.AssistantMessage {
			msg := fauxToolCall("history_read")(msgs)
			msg.Content = []ai.AssistantContentBlock{ai.ToolCall{ID: "read-old", Name: "history_read", Arguments: ai.JsonObject{"sessionId": "old", "entryIds": []string{id}}}}
			return msg
		},
		fauxReply("done", ai.StopReasonStop, 0),
	}}
	s, err := NewSession(svc, SessionOptions{SessionDir: dir, Model: fakeModelWithProvider(provider), DefaultToolModifiers: []string{"+history_search", "+history_read"}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.EnablePermissions(permissions.Policy{Mode: permissions.ModePlan}, nil)
	messages, err := s.Send(t.Context(), "复现命令是什么？")
	if err != nil {
		t.Fatal(err)
	}
	results := toolResultMessages(messages)
	if len(results) != 2 {
		t.Fatalf("results=%v, calls=%d", results, provider.callCount())
	}
	var search codingagent.HistorySearchResult
	if json.Unmarshal([]byte(results[0].Text()), &search) != nil || len(search.Matches) != 1 || search.Matches[0].EntryID != id {
		t.Fatal(results[0].Text())
	}
	s.historyBuilder.Wait()
	if files, err := filepath.Glob(filepath.Join(dir, ".hiro-history", "*.sqlite")); err != nil || len(files) != 1 {
		t.Fatalf("missing project history index: %v %v", files, err)
	}
	text := results[1].Text()
	if !strings.Contains(text, "stable-repro") || !strings.Contains(text, "go test -run TestLeak") || strings.Contains(text, "myfakevalue") || results[1].IsError {
		t.Fatal(text)
	}
	rule, err := permissions.ParseRule("history_read")
	if err != nil {
		t.Fatal(err)
	}
	s.EnablePermissions(permissions.Policy{DenyRules: []permissions.Rule{rule}}, nil)
	if !s.permissionBeforeToolCallHook(t.Context(), "", "history_read", nil).Block {
		t.Fatal("deny rule ignored")
	}
}

func TestHistoryToolsBindCloneAndReload(t *testing.T) {
	svc := newTestServices(t)
	s, err := NewSession(svc, SessionOptions{Model: fakeModel(), DefaultToolModifiers: []string{"+history_search"}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Inner().AppendMessage(agent.AgentMessage{User: &agent.UserMessage{Role: "user", Content: ai.UserText("original")}}); err != nil {
		t.Fatal(err)
	}
	clone, err := s.Clone()
	if err != nil {
		t.Fatal(err)
	}
	defer clone.Close()
	for _, owner := range []*Session{s, clone} {
		if err := owner.RefreshTools(); err != nil {
			t.Fatal(err)
		}
		item, ok := owner.toolRegistry.entry("history_search")
		if !ok || item.tool.(historyAgentTool).session != owner {
			t.Fatal("incorrect session binding")
		}
	}
}
