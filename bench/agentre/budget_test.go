package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/internal/analysis"
	"github.com/Pi-in-Go/PiG/internal/analysis/runner"
)

// Supply a model batch to a real analysis session. The configured read tools
// execute locally and the agent emits a result for each requested call.
type budgetRuntime struct {
	batch []ai.AssistantContentBlock
}

func (r *budgetRuntime) StreamSimple(context.Context, *ai.Model, ai.Context, ...ai.StreamOptions) *ai.AssistantMessageEventStream {
	m := &ai.AssistantMessage{Provider: "test", Model: "mock", StopReason: ai.StopReasonStop,
		Content: []ai.AssistantContentBlock{ai.TextContent{Text: "done"}}}
	if r.batch != nil {
		m.StopReason, m.Content, r.batch = ai.StopReasonToolUse, r.batch, nil
	}
	s := ai.NewAssistantMessageEventStream()
	_ = s.Push(ai.StartEvent{Partial: &ai.AssistantMessage{Provider: "test", Model: "mock", StopReason: ai.StopReasonPending}})
	_ = s.Push(ai.DoneEvent{Reason: m.StopReason, Message: m})
	return s
}

func TestToolBudgetParallelBatch(t *testing.T) {
	root := t.TempDir()
	for path, text := range map[string]string{"ok.log": "selected", "hidden.log": "not selected"} {
		if err := os.WriteFile(filepath.Join(root, path), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(id, path string) ai.ToolCall {
		return ai.ToolCall{ID: id, Name: "read", Arguments: ai.JsonObject{"path": path}}
	}
	rt := &budgetRuntime{batch: []ai.AssistantContentBlock{
		read("one", "ok.log"), ai.TextContent{Text: "interleaved text"},
		ai.ToolCall{ID: "invalid", Name: "read", Arguments: ai.JsonObject{}},
		read("missing", "missing.log"), read("last", "ok.log"),
		read("over", "hidden.log"), read("also-over", "hidden.log"),
	}}
	var b toolBudget
	b.beginTurn(maxToolCalls-4, false)
	cfg := analysis.DefaultConfig()
	cfg.Tools = []string{"read"}
	var results []agent.ToolResultMessage
	s, err := runner.New(runner.Options{
		Root: root, Config: cfg, Skills: analysis.SkillCatalog{AgentDir: t.TempDir()},
		Model: &ai.Model{ID: "mock", ProviderMeta: ai.ProviderMetadata{ProviderID: "test"}}, Runtime: rt, UI: consent{},
		BeforeToolCall: b.before, AfterToolCall: b.after,
		FinishTurn: func(_ context.Context, turn agent.AgentTurnContext) (*agent.AgentTurnDecision, error) {
			results = append(results, turn.ToolResults...)
			return nil, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Prompt(t.Context(), "read", ""); err != nil {
		t.Fatal(err)
	}
	ids := []string{"one", "invalid", "missing", "last", "over", "also-over"}
	if len(results) != len(ids) {
		t.Fatalf("got %d tool results, want %d", len(results), len(ids))
	}
	for i, result := range results {
		ran := i == 0 || i == 2 || i == 3
		success := i == 0 || i == 3
		if result.ToolCallID != ids[i] || (result.DurationMs != nil) != ran || result.IsError == success ||
			(success && !strings.Contains(result.Text(), "selected")) || (i >= 4 && !strings.Contains(result.Text(), "budget")) {
			t.Fatalf("unexpected receipt at %d: %+v", i, result)
		}
	}
	if admitted, rejected := b.counts(); admitted != 3 || rejected != 2 {
		t.Fatalf("admitted %d, rejected %d", admitted, rejected)
	}
	if executed, failed := b.outcomes(); executed != 3 || failed != 1 {
		t.Fatalf("executed %d, failed %d", executed, failed)
	}
}

func TestToolBudgetReservations(t *testing.T) {
	var b toolBudget
	msg := &agent.AssistantMessage{Content: []ai.AssistantContentBlock{
		ai.ToolCall{ID: "first", Name: "read"}, ai.ToolCall{ID: "repeat", Name: "read"},
		ai.ToolCall{ID: "repeat", Name: "read"},
	}}
	ctx := agent.WithToolCallHookContext(t.Context(), agent.ToolCallHookContext{AssistantMessage: msg})
	b.beginTurn(0, false)
	if b.before(ctx, "first", "read", nil).Block || !b.before(ctx, "first", "read", nil).Block ||
		!b.before(ctx, "repeat", "read", nil).Block {
		t.Fatal("reused or ambiguous reservation")
	}
	b.beginTurn(3, true)
	if !b.before(ctx, "first", "read", nil).Block {
		t.Fatal("tool allowed during final answer")
	}
	b.beginTurn(maxToolCalls, false)
	if !b.before(ctx, "first", "read", nil).Block {
		t.Fatal("exhausted budget was reset")
	}
}
