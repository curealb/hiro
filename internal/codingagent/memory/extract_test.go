package memory

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/internal/codingagent"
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

func TestExtractorTracksProjectedTurns(t *testing.T) {
	s := codingagent.NewSession("project", t.TempDir())
	store := NewStore(t.TempDir())
	ext := NewExtractor(store)
	add := func(m agent.AgentMessage) string {
		t.Helper()
		id, err := s.AppendMessage(m)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	extract := func(want, exclude string) {
		t.Helper()
		var prompt string
		result, err := ext.ExtractProjection(t.Context(), s.BuildSessionProjectionView(), ExtractCompleterFunc(func(_ context.Context, _, text string) (string, error) {
			prompt = text
			return `{"skip":true}`, nil
		}))
		if err != nil || result.SkipReason != "nothing_to_save" || !strings.Contains(prompt, want) || (exclude != "" && strings.Contains(prompt, exclude)) {
			t.Fatalf("extraction = %+v, %v, prompt %q", result, err, prompt)
		}
	}

	for range 4 {
		add(userMsg("earlier request"))
		add(asstTextMsg("earlier response"))
	}
	keep := add(userMsg("kept request"))
	add(asstTextMsg("kept answer"))
	if _, err := s.AppendUsage("memory", "test", "test", ai.Usage{}, "notes"); err != nil {
		t.Fatal(err)
	}
	extract("kept answer", "")
	fork, err := s.AppendCompaction("earlier summary", keep, 100, nil, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	add(userMsg("new request"))
	add(asstTextMsg("new answer"))
	extract("new request", "kept request")
	add(userMsg("next request"))
	add(asstTextMsg("next answer"))
	extract("next request", "new request")

	// The fork has exactly the same length but none of the latest turn IDs.
	if err := s.SetLeafID(&fork); err != nil {
		t.Fatal(err)
	}
	edited := add(userMsg("private detail"))
	add(asstTextMsg("first reply"))
	add(userMsg("fork request"))
	add(asstTextMsg("fork reply"))
	extract("fork request", "next request")
	if _, err := s.AppendContextEdit(edited, nil); err != nil {
		t.Fatal(err)
	}
	// The last covered message still exists. Re-evaluate only visible text.
	extract("fork request", "private detail")

	add(userMsg("save this"))
	add(asstWriteToolMsg(filepath.Join(store.Dir, "manual.md")))
	res, err := ext.ExtractProjection(t.Context(), s.BuildSessionProjectionView(), ExtractCompleterFunc(func(context.Context, string, string) (string, error) {
		t.Fatal("manual write triggered automatic extraction")
		return "", nil
	}))
	if err != nil || res.SkipReason != "manual_memory_write" {
		t.Fatalf("manual write = %+v, %v", res, err)
	}
	add(userMsg("retry this request"))
	add(asstTextMsg("retry reply"))
	_, err = ext.ExtractProjection(t.Context(), s.BuildSessionProjectionView(), ExtractCompleterFunc(func(context.Context, string, string) (string, error) {
		return "malformed", nil
	}))
	if err == nil {
		t.Fatal("invalid extraction was accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err = ext.ExtractProjection(ctx, s.BuildSessionProjectionView(), ExtractCompleterFunc(func(context.Context, string, string) (string, error) {
		cancel()
		return `{"memories":[{"filename":"late.md","body":"cancelled"}]}`, nil
	}))
	if err != context.Canceled {
		t.Fatalf("cancelled extraction error = %v", err)
	}
	if topics, err := store.ScanTopicFiles(); err != nil || len(topics) > 0 {
		t.Fatalf("unexpected writes after cancellation: %v, %v", topics, err)
	}
	extract("retry this request", "save this")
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
