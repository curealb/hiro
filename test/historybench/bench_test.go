package historybench

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/internal/codingagent"
)

// Follow IDs from actual search results and extract the value from history.
func scripted(tc task, tr ai.TranscriptContext) *ai.AssistantMessage {
	msg := &ai.AssistantMessage{Model: "faux-1", Provider: "test-faux", StopReason: ai.StopReasonStop, Timestamp: time.Now().UnixMilli()}
	answer := func(text string) *ai.AssistantMessage {
		msg.Content = []ai.AssistantContentBlock{ai.TextContent{Text: text}}
		return msg
	}
	call := func(name string, args ai.JsonObject) *ai.AssistantMessage {
		msg.StopReason = ai.StopReasonToolUse
		msg.Content = []ai.AssistantContentBlock{ai.ToolCall{ID: "call-" + name, Name: name, Arguments: args}}
		return msg
	}
	if tc.kind == "unrelated" {
		var a, b int
		fmt.Sscanf(tc.question, "直接计算 %d + %d。", &a, &b)
		return answer(fmt.Sprint(a + b))
	}
	result, ok := tr.At(tr.Len() - 1).(ai.ToolResultMessage)
	if !ok {
		return call("history_search", ai.JsonObject{"query": tc.topic, "role": "user"})
	}
	data := []byte(ai.ContentText(result.Content))
	if result.ToolName == "history_search" {
		var hits codingagent.HistorySearchResult
		if json.Unmarshal(data, &hits) != nil {
			return answer("invalid search")
		}
		for _, hit := range hits.Matches {
			if hit.SessionID == "past" {
				return call("history_read", ai.JsonObject{"sessionId": hit.SessionID, "entryIds": []string{hit.EntryID}})
			}
		}
		return answer("UNKNOWN")
	}
	var read codingagent.HistoryReadResult
	if json.Unmarshal(data, &read) != nil {
		return answer("invalid read")
	}
	value := "UNKNOWN"
	for _, r := range read.Entries {
		switch {
		case tc.kind == "command" && r.Role == "toolCall":
			value = r.Content
		case tc.kind == "result" && r.Role == "toolResult":
			value = strings.TrimPrefix(r.Content, "FAIL: ")
		case (tc.kind == "branch" || tc.kind == "update") && r.Role == "user":
			if _, v, ok := strings.Cut(r.Content, " = "); ok {
				value = v
			}
		}
	}
	return answer(value)
}

func TestHistoryToolRoundTrip(t *testing.T) {
	t.Setenv("PIG_TEST_FAUX", "1")
	coding.EnableTestFauxProvider()
	for _, tc := range tasks() {
		t.Run(tc.kind+"/"+tc.question, func(t *testing.T) {
			checkHistoryTools(t, tc)
		})
	}
}

func checkHistoryTools(t *testing.T, tc task) {
	t.Helper()
	root := t.TempDir()
	cwd, dir, agentDir := filepath.Join(root, "work"), filepath.Join(root, "sessions"), filepath.Join(root, "agent")
	if err := os.Mkdir(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	evidence := seed(t, root, cwd, dir, tc)
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	services, err := coding.CreateAgentSessionServices(coding.CreateAgentSessionServicesOptions{
		CWD: cwd, AgentDir: agentDir, SettingsManager: coding.NewInMemorySettingsManager(coding.Settings{}), ModelRuntimeSignal: ctx,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer services.Close()
	model, err := coding.BuildModel("test-faux/faux-1", services)
	if err != nil {
		t.Fatal(err)
	}
	s, err := coding.NewSession(services, coding.SessionOptions{
		SessionDir: dir, Model: model, ResourceLoader: coding.NoResources,
		AllowedTools: map[string]struct{}{"history_search": {}, "history_read": {}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if !strings.Contains(s.SystemPrompt(), "之前做过测试和修复") {
		t.Fatal("missing shared project memory")
	}
	s.SetAutoRetryEnabled(false)
	s.Agent().SetStreamFunction(func(_ context.Context, _ *ai.Model, tr ai.TranscriptContext, _ ai.StreamOptions) (*ai.AssistantMessageEventStream, error) {
		msg := scripted(tc, tr)
		events := ai.NewAssistantMessageEventStream()
		if err := events.Push(ai.StartEvent{Partial: msg}); err != nil {
			return nil, err
		}
		if err := events.Push(ai.DoneEvent{Reason: msg.StopReason, Message: msg}); err != nil {
			return nil, err
		}
		return events, nil
	})
	messages, err := s.Send(ctx, tc.question)
	if err != nil {
		t.Fatal(err)
	}
	var answer string
	var tools []string
	hit := false
	for _, msg := range messages {
		if a := msg.Assistant; a != nil {
			if a.StopReason == ai.StopReasonError || a.StopReason == ai.StopReasonAborted {
				t.Fatalf("model stopped: %s", a.ErrorMessage)
			}
			answer = strings.TrimSpace(ai.ContentText(a.Content))
		}
		if r := msg.ToolResult; r != nil {
			tools = append(tools, r.ToolName)
			if r.IsError || strings.Contains(r.Text(), "abandoned-999") {
				t.Fatalf("unexpected %s result: %s", r.ToolName, r.Text())
			}
			if r.ToolName == "history_read" && evidence != "" {
				var got codingagent.HistoryReadResult
				if json.Unmarshal([]byte(r.Text()), &got) == nil && got.SessionID == "past" {
					for _, e := range got.Entries {
						if e.EntryID == evidence && strings.Contains(e.Content, tc.want) {
							hit = true
						}
					}
				}
			}
		}
	}
	var wantTools []string
	if tc.kind != "unrelated" {
		wantTools = append(wantTools, "history_search")
	}
	if evidence != "" {
		wantTools = append(wantTools, "history_read")
	}
	if !slices.Equal(tools, wantTools) || hit != (evidence != "") || answer != tc.want {
		t.Errorf("tools=%v hit=%t answer=%q, want tools=%v entry=%q answer=%q", tools, hit, answer, wantTools, evidence, tc.want)
	}
}
