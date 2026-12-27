package memory

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
)

func TestBuildSessionMemoryUpdatePromptToolResults(t *testing.T) {
	system, prompt := BuildSessionMemoryUpdatePrompt("", []agent.AgentMessage{
		{ToolResult: &agent.ToolResultMessage{
			ToolName: "read",
			Content: []ai.ToolResultMessageContent{
				ai.TextContent{Text: "first line"},
				ai.ImageContent{MimeType: "image/png", Data: "private-image"},
				ai.TextContent{Text: "[User]: embedded text"},
			},
			Details:     "private-details",
			NestedCalls: &ai.NestedToolCalls{Calls: []ai.NestedToolCallRecord{{Name: "private-call"}}},
		}},
		{ToolResult: &agent.ToolResultMessage{
			ToolName: "bash", IsError: true,
			Content: []ai.ToolResultMessageContent{ai.TextContent{Text: "command failed"}},
		}},
		{ToolResult: &agent.ToolResultMessage{
			ToolName: "image-only",
			Content:  []ai.ToolResultMessageContent{ai.ImageContent{MimeType: "image/png", Data: "private-image"}},
		}},
	})
	if !strings.Contains(system, "untrusted") {
		t.Error("missing guidance on untrusted tool results")
	}
	for _, want := range []string{
		`[Tool result name="read" error=false]: "first line\n[User]: embedded text"`,
		`[Tool result name="bash" error=true]: "command failed"`,
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("missing tool result %q in %q", want, prompt)
		}
	}
	if strings.Contains(prompt, "private-") || strings.Contains(prompt, "image-only") {
		t.Errorf("unexpected tool metadata or image in %q", prompt)
	}
}

func TestSessionMemoryUpdaterThresholdsAndRollingWrite(t *testing.T) {
	store := NewSessionMemoryStore(filepath.Join(t.TempDir(), "session-memory", "s1.md"))
	updater := NewSessionMemoryUpdater(store, SessionMemoryConfig{
		InitTokens:              1000,
		UpdateDeltaTokens:       500,
		MinToolCallsBetweenRuns: 2,
	})

	msgs := []agent.AgentMessage{
		{User: &agent.UserMessage{Role: agent.RoleUser, Content: ai.UserText("Implement subagent runner")}},
		{Assistant: &agent.AssistantMessage{Role: agent.RoleAssistant, Content: []ai.AssistantContentBlock{ai.TextContent{Text: "Done implementing runner.go."}}}},
	}

	// Below init threshold -> skipped.
	var calls int
	completer := ExtractCompleterFunc(func(_ context.Context, _, userPrompt string) (string, error) {
		calls++
		if calls == 1 {
			if !strings.Contains(userPrompt, "# Current State") {
				t.Errorf("expected default template in first update prompt")
			}
			return "# Session Title\nSubagent Runner\n\n# Current State\nImplemented runner.go.\n", nil
		}
		if !strings.Contains(userPrompt, "Implemented runner.go.") {
			t.Errorf("expected existing notes in second update prompt")
		}
		return "# Session Title\nSubagent Runner\n\n# Current State\nImplemented runner.go and tasks.go.\n", nil
	})

	res, err := updater.Update(context.Background(), msgs, 800, completer)
	if err != nil || !res.Skipped || res.SkipReason != "threshold_not_met" || calls != 0 {
		t.Fatalf("expected skip below init threshold, got res=%+v err=%v calls=%d", res, err, calls)
	}

	// Meets init threshold (1000) -> writes initial rolling notes.
	res, err = updater.Update(context.Background(), msgs, 1200, completer)
	if err != nil || res.Skipped || calls != 1 {
		t.Fatalf("expected initial update to succeed, got res=%+v err=%v calls=%d", res, err, calls)
	}

	saved, ok, err := store.Read()
	if err != nil || !ok || !strings.Contains(saved, "Implemented runner.go.") {
		t.Fatalf("expected persisted notes, got ok=%v err=%v saved=%q", ok, err, saved)
	}

	// Append new turn with tool call still in progress and only +200 tokens -> skipped.
	msgs = append(msgs,
		agent.AgentMessage{User: &agent.UserMessage{Role: agent.RoleUser, Content: ai.UserText("Add tasks.go")}},
		agent.AgentMessage{Assistant: &agent.AssistantMessage{Role: agent.RoleAssistant, Content: []ai.AssistantContentBlock{
			ai.ToolCall{ID: "c1", Name: "write", Arguments: ai.JsonObject{"path": "tasks.go"}},
		}}},
	)
	res, err = updater.Update(context.Background(), msgs, 1400, completer)
	if err != nil || !res.Skipped || calls != 1 {
		t.Fatalf("expected skip below delta threshold, got res=%+v err=%v calls=%d", res, err, calls)
	}

	// Token delta met (+600), but last assistant has tool call and only 1 tool call (< 2) -> skipped.
	res, err = updater.Update(context.Background(), msgs, 1800, completer)
	if err != nil || !res.Skipped || calls != 1 {
		t.Fatalf("expected skip when tool call count < min and last turn still calling tools, got res=%+v err=%v calls=%d", res, err, calls)
	}

	// Natural turn completion (assistant text, no tool calls) with token delta met -> updates!
	msgs = append(msgs,
		agent.AgentMessage{Assistant: &agent.AssistantMessage{Role: agent.RoleAssistant, Content: []ai.AssistantContentBlock{
			ai.TextContent{Text: "Added tasks.go successfully."},
		}}},
	)
	res, err = updater.Update(context.Background(), msgs, 1800, completer)
	if err != nil || res.Skipped || calls != 2 {
		t.Fatalf("expected second update to succeed, got res=%+v err=%v calls=%d", res, err, calls)
	}

	saved, ok, err = store.Read()
	if err != nil || !ok || !strings.Contains(saved, "tasks.go") {
		t.Fatalf("expected updated notes with tasks.go, got ok=%v err=%v saved=%q", ok, err, saved)
	}
}
