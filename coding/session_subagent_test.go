package coding

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/internal/codingagent/permissions"
	"github.com/Pi-in-Go/PiG/internal/codingagent/subagent"
	"github.com/Pi-in-Go/PiG/internal/codingagent/tools"
)

type testSubagentStubTool struct {
	name string
}

func (t testSubagentStubTool) Name() string  { return t.name }
func (t testSubagentStubTool) Label() string { return t.name }
func (t testSubagentStubTool) Schema() ai.ToolSchema {
	return ai.ToolSchema{
		Name:        t.name,
		Description: t.name,
		Parameters:  ai.JsonObject{"type": "object"},
	}
}
func (t testSubagentStubTool) ExecutionMode() agent.ToolExecutionMode { return agent.ToolModeParallel }
func (t testSubagentStubTool) Execute(_ context.Context, _ string, _ json.RawMessage, _ agent.ToolUpdateCallback) (agent.AgentToolResult, error) {
	return agent.AgentToolResult{
		Content: []ai.ToolResultMessageContent{ai.TextContent{Text: "read result ok"}},
	}, nil
}

func TestSessionSubagentToolRunsIsolatedAndAppendsUsage(t *testing.T) {
	model := fakeModelWithProvider(&scriptedProvider{})
	model.Capabilities.ContextWindow = 20000
	model.Capabilities.MaxOutputTokens = 1024

	sess, err := NewSession(newTestServicesSmallKeep(t), SessionOptions{
		Model:     model,
		NoSession: true,
		Tools: []agent.AgentTool{
			testSubagentStubTool{name: "read"},
			testSubagentStubTool{name: "edit"},
		},
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })

	var calls int
	subStreamFn := func(_ context.Context, m *ai.Model, tc ai.TranscriptContext, _ ai.StreamOptions) (*ai.AssistantMessageEventStream, error) {
		calls++
		stream := ai.NewAssistantMessageEventStream()
		go func() {
			defer stream.End()
			if calls == 1 {
				for _, td := range ai.GetCurrentTools(tc.Messages()) {
					if td.Name == "edit" || td.Name == "subagent" {
						t.Errorf("explore subagent should not see tool %q", td.Name)
					}
				}
				msg := ai.AssistantMessage{
					Provider:   m.ProviderMeta.ProviderID,
					Model:      m.ID,
					StopReason: ai.StopReasonToolUse,
					Content: []ai.AssistantContentBlock{
						ai.ToolCall{ID: "c1", Name: "read", Arguments: ai.JsonObject{}},
					},
					Usage: ai.Usage{Input: 100, Output: 20, TotalTokens: 120},
				}
				_ = stream.Push(ai.DoneEvent{Reason: ai.StopReasonToolUse, Message: &msg})
				return
			}
			msg := ai.AssistantMessage{
				Provider:   m.ProviderMeta.ProviderID,
				Model:      m.ID,
				StopReason: ai.StopReasonStop,
				Content: []ai.AssistantContentBlock{
					ai.TextContent{Text: "Explore summary: all good"},
				},
				Usage: ai.Usage{Input: 150, Output: 30, TotalTokens: 180},
			}
			_ = stream.Push(ai.DoneEvent{Reason: ai.StopReasonStop, Message: &msg})
		}()
		return stream, nil
	}

	tool := sess.NewSubagentTool(subStreamFn)
	if !strings.Contains(tool.Schema().Description, "explore:") {
		t.Fatalf("expected tool schema description to list explore role, got:\n%s", tool.Schema().Description)
	}

	params := json.RawMessage(`{"description":"check repo","prompt":"Inspect the repo","subagent_type":"explore"}`)
	out, err := tool.Execute(t.Context(), "tc-1", params, nil)
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	text := (agent.ToolResultMessage{Content: out.Content}).Text()
	if !strings.Contains(text, "Explore summary: all good") || !strings.Contains(text, "total_tokens: 300") {
		t.Fatalf("unexpected tool output:\n%s", text)
	}

	// Parent agent transcript must remain untouched (isolated context).
	if len(sess.agent.Messages()) != 0 {
		t.Fatalf("expected parent transcript to stay empty, got %d messages", len(sess.agent.Messages()))
	}

	// Parent session log must have recorded a "subagent" usage entry with 300 total tokens.
	var foundUsage bool
	for _, entry := range sess.inner.Load().GetEntries() {
		raw := string(entry.Raw())
		if strings.Contains(raw, `"type":"usage"`) && strings.Contains(raw, `"kind":"subagent"`) && strings.Contains(raw, `"totalTokens":300`) {
			foundUsage = true
			break
		}
	}
	if !foundUsage {
		t.Fatal("expected parent session to record subagent usage entry with 300 total tokens")
	}

	// Unknown subagent_type returns an explicit error.
	_, err = tool.Execute(t.Context(), "tc-2", json.RawMessage(`{"description":"bad","prompt":"hi","subagent_type":"nonexistent"}`), nil)
	if err == nil || !strings.Contains(err.Error(), "unknown subagent_type") {
		t.Fatalf("expected unknown subagent_type error, got %v", err)
	}
}

func TestSessionSubagentBackgroundLaunchAndNotification(t *testing.T) {
	model := fakeModelWithProvider(&scriptedProvider{})
	model.Capabilities.ContextWindow = 20000
	model.Capabilities.MaxOutputTokens = 1024

	sess, err := NewSession(newTestServicesSmallKeep(t), SessionOptions{
		Model:     model,
		NoSession: true,
		Tools:     []agent.AgentTool{testSubagentStubTool{name: "read"}},
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })

	subStreamFn := func(_ context.Context, m *ai.Model, _ ai.TranscriptContext, _ ai.StreamOptions) (*ai.AssistantMessageEventStream, error) {
		stream := ai.NewAssistantMessageEventStream()
		go func() {
			defer stream.End()
			msg := ai.AssistantMessage{
				Provider:   m.ProviderMeta.ProviderID,
				Model:      m.ID,
				StopReason: ai.StopReasonStop,
				Content:    []ai.AssistantContentBlock{ai.TextContent{Text: "async background done"}},
				Usage:      ai.Usage{Input: 80, Output: 20, TotalTokens: 100},
			}
			_ = stream.Push(ai.DoneEvent{Reason: ai.StopReasonStop, Message: &msg})
		}()
		return stream, nil
	}

	tool := sess.NewSubagentTool(subStreamFn)
	out, err := tool.Execute(t.Context(), "tc-bg-1", json.RawMessage(`{"description":"bg scan","prompt":"Scan repo","subagent_type":"explore","run_in_background":true}`), nil)
	if err != nil {
		t.Fatalf("background Execute failed: %v", err)
	}
	details, _ := out.Details.(map[string]any)
	taskID, _ := details["taskId"].(string)
	if details["status"] != "async_launched" || taskID == "" {
		t.Fatalf("expected async_launched with taskId, got %+v", details)
	}

	waitCtx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	snap, err := sess.SubagentTasks().Wait(waitCtx, taskID)
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if snap.Status != subagent.TaskCompleted {
		t.Fatalf("Status = %q, want completed", snap.Status)
	}

	// Allow the onComplete callback (invoked immediately after close(done)) to enqueue follow-up.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		var foundUsage bool
		for _, entry := range sess.inner.Load().GetEntries() {
			raw := string(entry.Raw())
			if strings.Contains(raw, `"kind":"subagent"`) && strings.Contains(raw, `"totalTokens":100`) {
				foundUsage = true
				break
			}
		}
		if foundUsage && sess.agent.HasQueuedMessages() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected background subagent to record usage and enqueue <task-notification> follow-up (hasQueued=%v)", sess.agent.HasQueuedMessages())
}

func TestSessionSubagentInheritsToolGuards(t *testing.T) {
	s, err := NewSession(newTestServicesSmallKeep(t), SessionOptions{Model: fakeModelWithProvider(&scriptedProvider{}), NoSession: true})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.EnablePermissions(permissions.Policy{Mode: permissions.ModeAcceptEdits}, nil)
	s.EnableEditGuard()
	req, err := s.buildSubagentRunRequest(tools.SubagentToolRequest{Prompt: "review"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(req.BeforeToolCallHooks) != 2 || len(req.AfterToolCallHooks) != 1 {
		t.Fatal("child missing parent guards")
	}
	ctrl, _ := s.EnablePlanMode(nil)
	if _, err := ctrl.Enter(); err != nil {
		t.Fatal(err)
	}
	if !req.BeforeToolCallHooks[0](t.Context(), "child", "write", json.RawMessage(`{"path":"file.go"}`)).Block {
		t.Fatal("child missed plan transition")
	}
}
