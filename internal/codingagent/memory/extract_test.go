package memory

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
)

func userMsg(text string) agent.AgentMessage {
	return agent.AgentMessage{
		User: &agent.UserMessage{Role: agent.RoleUser, Content: ai.UserText(text)},
	}
}

func asstTextMsg(text string) agent.AgentMessage {
	return agent.AgentMessage{
		Assistant: &agent.AssistantMessage{
			Role:    agent.RoleAssistant,
			Content: []ai.AssistantContentBlock{ai.TextContent{Text: text}},
		},
	}
}

func asstWriteToolMsg(path string) agent.AgentMessage {
	return agent.AgentMessage{
		Assistant: &agent.AssistantMessage{
			Role: agent.RoleAssistant,
			Content: []ai.AssistantContentBlock{
				ai.ToolCall{ID: "tc_1", Name: "write", Arguments: ai.JsonObject{"path": path}},
			},
		},
	}
}

func TestExtractorSkipsWhenMainAgentWroteMemory(t *testing.T) {
	memDir := filepath.Join(t.TempDir(), "memory")
	store := NewStore(memDir)
	ext := NewExtractor(store)

	calls := 0
	completer := ExtractCompleterFunc(func(_ context.Context, _, _ string) (string, error) {
		calls++
		return `{"skip": true}`, nil
	})

	msgs := []agent.AgentMessage{
		userMsg("remember I prefer short Go functions"),
		asstWriteToolMsg(filepath.Join(memDir, "style.md")),
	}
	res, err := ext.Extract(t.Context(), msgs, completer)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if !res.Skipped || res.SkipReason != "manual_memory_write" {
		t.Fatalf("expected skip manual_memory_write, got %+v", res)
	}
	if calls != 0 {
		t.Fatalf("expected 0 LLM calls when main agent already wrote memory, got %d", calls)
	}
}

func TestExtractorPersistsTopicsAndUpdatesIndexIdempotently(t *testing.T) {
	memDir := filepath.Join(t.TempDir(), "memory")
	store := NewStore(memDir)
	ext := NewExtractor(store)

	calls := 0
	completer := ExtractCompleterFunc(func(_ context.Context, _, _ string) (string, error) {
		calls++
		return "```json\n" + `{
			"memories": [{
				"filename": "go_style.md",
				"name": "Go Style",
				"type": "feedback",
				"description": "Keep Go helpers concise and idiomatic",
				"body": "Avoid unnecessary abstractions and run go vet."
			}]
		}` + "\n```", nil
	})

	msgs := []agent.AgentMessage{
		userMsg("Please keep Go code concise and run go vet"),
		asstTextMsg("Understood, I will keep helpers concise and run go vet."),
	}
	res, err := ext.Extract(t.Context(), msgs, completer)
	if err != nil {
		t.Fatalf("first Extract: %v", err)
	}
	if res.Skipped || len(res.WrittenFiles) != 1 || calls != 1 {
		t.Fatalf("unexpected first extract result: res=%+v calls=%d", res, calls)
	}

	// Second call with no new messages must be skipped by cursor.
	res2, err := ext.Extract(t.Context(), msgs, completer)
	if err != nil {
		t.Fatalf("second Extract: %v", err)
	}
	if !res2.Skipped || res2.SkipReason != "too_few_messages" || calls != 1 {
		t.Fatalf("expected cursor skip on second pass, got res=%+v calls=%d", res2, calls)
	}

	// Verify MEMORY.md and topic file contents.
	ep, ok, err := store.ReadEntrypoint()
	if err != nil || !ok {
		t.Fatalf("ReadEntrypoint: ok=%v err=%v", ok, err)
	}
	if strings.Count(ep.Content, "(go_style.md)") != 1 {
		t.Fatalf("expected single index link for go_style.md, got:\n%s", ep.Content)
	}

	// Updating the same topic file must upsert the index line rather than duplicating it.
	msgs = append(msgs, userMsg("also avoid any fluff"), asstTextMsg("Got it."))
	if _, err := ext.Extract(t.Context(), msgs, completer); err != nil {
		t.Fatalf("third Extract: %v", err)
	}
	ep2, _, _ := store.ReadEntrypoint()
	if strings.Count(ep2.Content, "(go_style.md)") != 1 {
		t.Fatalf("expected idempotent upsert in MEMORY.md, got:\n%s", ep2.Content)
	}
}
