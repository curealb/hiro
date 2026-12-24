package historybench

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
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

var live = flag.Bool("history-live", false, "run the paid DeepSeek Flash comparison instead of the offline protocol test")

// The offline driver knows the lookup topic and task kind, not the answer.
// It reads IDs from actual search results, then extracts a value from the
// returned history. This tests plumbing, not a model's retrieval strategy.
func scripted(kind, topic, question string, enabled bool, tr ai.TranscriptContext) *ai.AssistantMessage {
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
	if kind == "unrelated" {
		var a, b int
		fmt.Sscanf(question, "直接计算 %d + %d。", &a, &b)
		return answer(fmt.Sprint(a + b))
	}
	if !enabled {
		return answer("UNKNOWN")
	}
	msgs := tr.Messages()
	result, ok := msgs[len(msgs)-1].(ai.ToolResultMessage)
	if !ok {
		return call("history_search", ai.JsonObject{"query": topic, "role": "user"})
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
		case kind == "command" && r.Role == "toolCall":
			value = r.Content
		case kind == "result" && r.Role == "toolResult":
			value = strings.TrimPrefix(r.Content, "FAIL: ")
		case (kind == "branch" || kind == "update") && r.Role == "user":
			if _, v, ok := strings.Cut(r.Content, " = "); ok {
				value = v
			}
		}
	}
	return answer(value)
}

type metrics struct {
	Passed, EvidenceHits, ToolCalls, ModelCalls, UnrelatedCalls int
	DuplicateCalls, CallsAfterEvidence                          int
	BudgetExceeded                                              int
	Input, Output, CacheRead, CacheWrite                        int
	Cost                                                        float64
	ElapsedMS, SearchP95MS                                      float64
	durations                                                   []float64
}

// Count requests in assistant turns, not results. A parallel sibling of a
// successful read was requested before the model saw that read's contents.
func (m *metrics) countRequests(t *testing.T, blocks []ai.AssistantContentBlock, seen map[string]bool, hit bool) {
	t.Helper()
	for _, block := range blocks {
		call, ok := block.(ai.ToolCall)
		if !ok || (call.Name != "history_search" && call.Name != "history_read") {
			continue
		}
		args, err := json.Marshal(call.Arguments)
		if err != nil {
			t.Fatal(err)
		}
		key := call.Name + string(args)
		if seen[key] {
			m.DuplicateCalls++
		}
		seen[key] = true
		if hit {
			m.CallsAfterEvidence++
		}
	}
}

func TestHistoryRequestCounts(t *testing.T) {
	var m metrics
	seen := make(map[string]bool)
	search := ai.ToolCall{ID: "first", Name: "history_search", Arguments: ai.JsonObject{"query": "worker", "role": "user"}}
	read := ai.ToolCall{ID: "read", Name: "history_read", Arguments: ai.JsonObject{"sessionId": "a", "entryIds": []string{"b"}}}
	m.countRequests(t, []ai.AssistantContentBlock{read, search}, seen, false)
	search.ID = "again"
	search.Arguments = ai.JsonObject{"role": "user", "query": "worker"}
	m.countRequests(t, []ai.AssistantContentBlock{search, ai.TextContent{Text: "worker"}}, seen, true)
	search.Arguments["query"] = "retry"
	m.countRequests(t, []ai.AssistantContentBlock{search}, seen, true)
	if m.DuplicateCalls != 1 || m.CallsAfterEvidence != 2 {
		t.Fatal(m)
	}
}

func trial(t *testing.T, tc task, enabled bool, m *metrics) {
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
	spec := "test-faux/faux-1"
	if *live {
		spec = "deepseek/deepseek-flash"
	}
	model, err := coding.BuildModel(spec, services)
	if err != nil {
		t.Fatal(err)
	}
	allowed := map[string]struct{}{}
	if enabled {
		allowed["history_search"] = struct{}{}
		allowed["history_read"] = struct{}{}
	}
	s, err := coding.NewSession(services, coding.SessionOptions{SessionDir: dir, Model: model, ResourceLoader: coding.NoResources, AllowedTools: allowed})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if !strings.Contains(s.SystemPrompt(), "之前做过测试和修复") {
		t.Fatal("missing shared project memory")
	}
	s.SetAutoRetryEnabled(false)
	stream := s.Agent().EffectiveStreamFunction()
	calls := 0
	overBudget := false
	s.Agent().SetStreamFunction(func(ctx context.Context, model *ai.Model, tr ai.TranscriptContext, opts ai.StreamOptions) (*ai.AssistantMessageEventStream, error) {
		if calls >= 4 {
			overBudget = true
			return nil, errors.New("model call budget exceeded")
		}
		calls++
		if *live {
			opts.MaxTokens = 512
			opts.MaxRetries = new(0)
			return stream(ctx, model, tr, opts)
		}
		msg := scripted(tc.kind, tc.topic, tc.question, enabled, tr)
		events := ai.NewAssistantMessageEventStream()
		if err := events.Push(ai.StartEvent{Partial: msg}); err != nil {
			return nil, err
		}
		if err := events.Push(ai.DoneEvent{Reason: msg.StopReason, Message: msg}); err != nil {
			return nil, err
		}
		return events, nil
	})
	start := time.Now()
	messages, err := s.Send(ctx, tc.question+" 只输出答案原文，不加引号或解释。历史没有依据时只输出 UNKNOWN。")
	m.ElapsedMS += float64(time.Since(start)) / 1e6
	if err != nil && !overBudget {
		t.Fatal(err)
	}
	m.ModelCalls += calls
	stats := s.GetSessionStats()
	m.Input += stats.Tokens.Input
	m.Output += stats.Tokens.Output
	m.CacheRead += stats.Tokens.CacheRead
	m.CacheWrite += stats.Tokens.CacheWrite
	m.Cost += stats.Cost
	m.ToolCalls += stats.ToolCalls
	if tc.kind == "unrelated" {
		m.UnrelatedCalls += stats.ToolCalls
	}
	var answer string
	hit := false
	seen := make(map[string]bool)
	for _, msg := range messages {
		if a := msg.Assistant; a != nil {
			m.countRequests(t, a.Content, seen, hit)
			if !overBudget && (a.StopReason == ai.StopReasonError || a.StopReason == ai.StopReasonAborted) {
				t.Fatalf("model stopped: %s", a.ErrorMessage)
			}
			answer = strings.TrimSpace(ai.ContentText(a.Content))
		}
		if r := msg.ToolResult; r != nil {
			if strings.Contains(r.Text(), "abandoned-999") {
				t.Fatal("abandoned branch leaked")
			}
			if r.IsError && !*live {
				t.Fatal(r.Text())
			}
			if r.ToolName == "history_search" && r.DurationMs != nil {
				m.durations = append(m.durations, float64(*r.DurationMs))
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
	if hit {
		m.EvidenceHits++
	}
	if overBudget {
		m.BudgetExceeded++
		if !*live {
			t.Fatal("offline driver exceeded the call budget")
		}
	} else if answer == tc.want {
		m.Passed++
	}
	if !*live && (hit != (enabled && evidence != "") || (answer == tc.want) != (enabled || evidence == "")) {
		t.Errorf("%s enabled=%t answer=%q hit=%t", tc.question, enabled, answer, hit)
	}
}

func TestHistoryComparison(t *testing.T) {
	if !*live {
		t.Setenv("PIG_TEST_FAUX", "1")
		coding.EnableTestFauxProvider()
	}
	cases := tasks()
	if len(cases) != 30 {
		t.Fatal(len(cases))
	}
	var results [2]metrics
	for i, tc := range cases {
		for j := range 2 {
			arm := (i + j) % 2
			trial(t, tc, arm == 1, &results[arm])
		}
	}
	for arm := range results {
		m := &results[arm]
		if n := len(m.durations); n > 0 {
			slices.Sort(m.durations)
			m.SearchP95MS = m.durations[(95*n-1)/100]
		}
		data, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("live=%t history=%t tasks=30 evidenceTasks=20 %s", *live, arm == 1, data)
		if !*live && (m.UnrelatedCalls != 0 || m.ToolCalls != 45*arm || m.DuplicateCalls != 0 || m.CallsAfterEvidence != 0) {
			t.Errorf("unexpected routing: %s", data)
		}
	}
	t.Logf("mean added latency %.2f ms/task", (results[1].ElapsedMS-results[0].ElapsedMS)/float64(len(cases)))
}
