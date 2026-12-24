package subagent

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
)

type stubTool struct {
	name string
	exec func(ctx context.Context, params json.RawMessage) (string, error)
}

func (t stubTool) Name() string  { return t.name }
func (t stubTool) Label() string { return t.name }
func (t stubTool) Schema() ai.ToolSchema {
	return ai.ToolSchema{
		Name:        t.name,
		Description: t.name,
		Parameters:  ai.JsonObject{"type": "object"},
	}
}
func (t stubTool) ExecutionMode() agent.ToolExecutionMode { return agent.ToolModeParallel }
func (t stubTool) Execute(ctx context.Context, _ string, params json.RawMessage, _ agent.ToolUpdateCallback) (agent.AgentToolResult, error) {
	text := "ok"
	if t.exec != nil {
		var err error
		text, err = t.exec(ctx, params)
		if err != nil {
			return agent.AgentToolResult{}, err
		}
	}
	return agent.AgentToolResult{
		Content: []ai.ToolResultMessageContent{ai.TextContent{Text: text}},
	}, nil
}

func TestResolveToolsBlocksRecursiveAndAppliesAllowDisallow(t *testing.T) {
	parent := []agent.AgentTool{
		stubTool{name: "read"},
		stubTool{name: "grep"},
		stubTool{name: "edit"},
		stubTool{name: "write"},
		stubTool{name: "subagent"},
		stubTool{name: "ask_user_question"},
	}

	// Built-in explore disallows edit, write, subagent (and default blocks ask_user_question).
	reg := NewRegistry()
	explore, _ := reg.Get("explore")
	gotExplore := ResolveTools(explore, parent)
	var names []string
	for _, tool := range gotExplore {
		names = append(names, tool.Name())
	}
	if !slices.Equal(names, []string{"read", "grep"}) {
		t.Fatalf("explore tools = %v, want [read grep]", names)
	}

	// Explicit allowlist + default disallow still blocks subagent even if listed.
	custom := Definition{
		Name:            "custom",
		Tools:           []string{"read", "edit", "subagent"},
		DisallowedTools: []string{"edit"},
	}
	gotCustom := ResolveTools(custom, parent)
	names = nil
	for _, tool := range gotCustom {
		names = append(names, tool.Name())
	}
	if !slices.Equal(names, []string{"read"}) {
		t.Fatalf("custom tools = %v, want [read]", names)
	}
}

func TestRunSubagentToolLoopAndUsageAggregation(t *testing.T) {
	model := &ai.Model{
		ID:           "mock-model",
		DisplayName:  "Mock Model",
		Input:        []string{"text"},
		ProviderMeta: ai.ProviderMetadata{ProviderID: "mock", API: ai.API("mock")},
	}

	var readCalled int
	readTool := stubTool{
		name: "read",
		exec: func(_ context.Context, _ json.RawMessage) (string, error) {
			readCalled++
			return "file content: hello", nil
		},
	}

	var streamCalls int
	streamFn := func(_ context.Context, m *ai.Model, tc ai.TranscriptContext, _ ai.StreamOptions) (*ai.AssistantMessageEventStream, error) {
		streamCalls++
		stream := ai.NewAssistantMessageEventStream()
		go func() {
			defer stream.End()
			if streamCalls == 1 {
				// First turn: verify subagent tool was stripped from child tool list.
				for _, td := range ai.GetCurrentTools(tc.Messages()) {
					if td.Name == "subagent" || td.Name == "edit" {
						t.Errorf("unexpected tool exposed to explore subagent: %s", td.Name)
					}
				}
				msg := ai.AssistantMessage{
					Provider:   m.ProviderMeta.ProviderID,
					Model:      m.ID,
					StopReason: ai.StopReasonToolUse,
					Content: []ai.AssistantContentBlock{
						ai.ToolCall{ID: "call-1", Name: "read", Arguments: ai.JsonObject{"path": "README.md"}},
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
					ai.TextContent{Text: "Found greeting: hello"},
				},
				Usage: ai.Usage{Input: 150, Output: 30, TotalTokens: 180},
			}
			_ = stream.Push(ai.DoneEvent{Reason: ai.StopReasonStop, Message: &msg})
		}()
		return stream, nil
	}

	reg := NewRegistry()
	explore, _ := reg.Get("explore")

	var progressEvents int
	res, err := Run(context.Background(), RunRequest{
		Definition:  explore,
		Description: "inspect readme",
		Prompt:      "Read README.md and summarize it.",
		Model:       model,
		ParentTools: []agent.AgentTool{readTool, stubTool{name: "edit"}, stubTool{name: "subagent"}},
		StreamFn:    streamFn,
		OnProgress: func(Progress) {
			progressEvents++
		},
	})
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if readCalled != 1 {
		t.Fatalf("readCalled = %d, want 1", readCalled)
	}
	if res.Content != "Found greeting: hello" {
		t.Fatalf("Content = %q", res.Content)
	}
	if res.Turns != 2 || res.ToolUseCount != 1 {
		t.Fatalf("Turns=%d ToolUseCount=%d, want 2 and 1", res.Turns, res.ToolUseCount)
	}
	if res.Usage.TotalTokens != 300 || res.Usage.Input != 250 || res.Usage.Output != 50 {
		t.Fatalf("unexpected aggregated usage: %+v", res.Usage)
	}
	if progressEvents == 0 {
		t.Fatal("expected progress callbacks to fire")
	}

	formatted := FormatResult(res)
	if !strings.Contains(formatted, "Found greeting: hello") || !strings.Contains(formatted, "total_tokens: 300") {
		t.Fatalf("unexpected formatted result:\n%s", formatted)
	}
}
