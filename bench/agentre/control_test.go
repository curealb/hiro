package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
)

const testSchema = `{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"],"additionalProperties":false}`
const validOutput = `{"ok":true}`
const wrongType = `{"ok":"true"}`

// Exercise both real agent loops. The provider alone is scripted.
type scriptedModel struct {
	t       *testing.T
	turns   [][]ai.AssistantContentBlock
	inputs  []string
	choices []any
}

func (s *scriptedModel) StreamSimple(_ context.Context, model *ai.Model, req ai.Context, opts ...ai.StreamOptions) *ai.AssistantMessageEventStream {
	o := opts[0]
	encoded, _ := json.Marshal(req.Messages)
	s.inputs = append(s.inputs, string(encoded))
	s.choices = append(s.choices, o.ToolChoice)
	defs := ai.GetCurrentTools(req.Messages)
	_, err := o.OnPayload(map[string]any{
		"model": model.ID, "tools": defs, "tool_choice": o.ToolChoice, "service_tier": o.ServiceTier,
		"reasoning": map[string]string{"effort": "xhigh"},
	}, model)
	if err != nil {
		s.t.Error(err)
	}
	m := &ai.AssistantMessage{Provider: "test", Model: model.ID, StopReason: ai.StopReasonStop}
	if len(s.turns) == 0 {
		s.t.Error("unplanned request")
		m.StopReason = ai.StopReasonError
	} else {
		m.Content, s.turns = s.turns[0], s.turns[1:]
		for _, v := range m.Content {
			if _, ok := v.(ai.ToolCall); ok {
				m.StopReason = ai.StopReasonToolUse
			}
		}
	}
	stream := ai.NewAssistantMessageEventStream()
	_ = stream.Push(ai.StartEvent{Partial: &ai.AssistantMessage{Provider: "test", Model: model.ID, StopReason: ai.StopReasonPending}})
	_ = stream.Push(ai.DoneEvent{Reason: m.StopReason, Message: m})
	return stream
}

func TestControlledTrial(t *testing.T) {
	text := func(s string) []ai.AssistantContentBlock { return []ai.AssistantContentBlock{ai.TextContent{Text: s}} }
	calls := func(n int) []ai.AssistantContentBlock {
		var out []ai.AssistantContentBlock
		for i := range n {
			out = append(out, ai.ToolCall{ID: fmt.Sprintf("id-%d", i), Name: "file_info", Arguments: ai.JsonObject{"path": "sample.txt"}})
		}
		return out
	}
	first := calls(1)
	for _, tc := range []struct {
		name                        string
		script                      [][]ai.AssistantContentBlock
		wantError                   string
		executed, rejected, repairs int
	}{
		{"valid", [][]ai.AssistantContentBlock{first, text(validOutput)}, "", 1, 0, 0},
		{"ambiguous", [][]ai.AssistantContentBlock{first, text(`{"ok":true,"ok":false}`)}, "", 1, 0, 0},
		{"correct", [][]ai.AssistantContentBlock{first, text(wrongType), text(validOutput)}, "", 1, 0, 1},
		{"stop after one correction", [][]ai.AssistantContentBlock{first, text(wrongType), text(wrongType)}, "", 1, 0, 1},
		{"illegal repair call", [][]ai.AssistantContentBlock{first, text(wrongType), first}, "budget", 1, 1, 1},
		{"full budget", [][]ai.AssistantContentBlock{calls(24), text(validOutput)}, "", 24, 0, 0},
		{"overflow", [][]ai.AssistantContentBlock{calls(25)}, "budget", 24, 1, 0},
	} {
		for _, arm := range []string{"hiro", "pig"} {
			t.Run(arm+"/"+tc.name, func(t *testing.T) {
				previous := buildArm
				buildArm = arm
				t.Cleanup(func() { buildArm = previous })
				t.Chdir(t.TempDir())
				if err := os.Mkdir("samples", 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile("samples/sample.txt", []byte("hello"), 0400); err != nil {
					t.Fatal(err)
				}
				script := &scriptedModel{t: t, turns: tc.script}
				control, err := newTrialControl(json.RawMessage(testSchema))
				if err != nil {
					t.Fatal(err)
				}
				r := runtime{models: script, control: control, level: ai.ThinkingXHigh, schema: control.spec, out: result{Tools: map[string]int{}}}
				got := r.execute(t.Context(), &ai.Model{ID: modelID, ProviderMeta: ai.ProviderMetadata{ProviderID: "test"}}, t.TempDir(), "sample.txt", false)
				stats := r.out.Control
				if got != tc.wantError || len(script.turns) != 0 || stats == nil || stats.Executed != tc.executed || stats.Rejected != tc.rejected ||
					stats.Repairs != tc.repairs || stats.Requested != tc.executed+tc.rejected || r.out.Verified != len(tc.script) {
					t.Fatalf("unexpected trial: error=%q stats=%+v unused turns=%d", got, stats, len(script.turns))
				}
				last := len(script.inputs) - 1
				if tc.repairs > 0 {
					if !strings.Contains(script.inputs[last], "Format correction only") || strings.Contains(script.inputs[last], "sample.txt") ||
						r.out.FirstAnswer != wrongType || script.choices[last] != ai.ToolChoiceNone {
						t.Fatal("correction retained tool history, lost original answer or allowed tools")
					}
				}
				if tc.name == "full budget" && (script.choices[last] != ai.ToolChoiceNone || !strings.Contains(script.inputs[last], "0 tool calls left")) {
					t.Fatal("missing no-tool final turn")
				}
				if tc.name == "correct" && r.out.Answer != validOutput {
					t.Fatal("correction missing from scoring pipe")
				}
			})
		}
	}
}

func TestControlBoundaries(t *testing.T) {
	c, err := newTrialControl(json.RawMessage(testSchema))
	if err != nil {
		t.Fatal(err)
	}
	c.used = 20
	var o ai.StreamOptions
	c.prepare(ai.Context{}, &o)
	wire := map[string]json.RawMessage{}
	if c.checkPayload(wire) != nil || string(wire["parallel_tool_calls"]) != "false" {
		t.Fatal("missing low-budget request limit")
	}
	c.turns = maxTurns - 2
	c.prepare(ai.Context{}, &o)
	if o.ToolChoice != ai.ToolChoiceNone || c.checkPayload(wire) == nil {
		t.Fatal("last answer must disable tools, including on the wire")
	}
	for _, reason := range []ai.StopReason{ai.StopReasonAborted, ai.StopReasonError, ai.StopReasonLength, ai.StopReasonStop} {
		turn := agent.AgentTurnContext{Message: &agent.AssistantMessage{StopReason: reason, Content: []ai.AssistantContentBlock{ai.TextContent{Text: wrongType}}}}
		d, err := c.finish(t.Context(), turn)
		if err != nil || (d != nil) != (reason == ai.StopReasonStop) {
			t.Fatalf("unexpected continuation for stop=%q", reason)
		}
	}
	c.prepare(ai.Context{}, &o)
	if c.stats.Repairs != 1 || c.turns != maxTurns || !c.closed {
		t.Fatal("correction exceeds the shared request budget")
	}
}

func TestControlTerminalState(t *testing.T) {
	for _, reason := range []ai.StopReason{ai.StopReasonLength, ai.StopReasonError, ai.StopReasonAborted} {
		s := ai.NewAssistantMessageEventStream()
		s.End(&ai.AssistantMessage{StopReason: reason, Content: []ai.AssistantContentBlock{ai.TextContent{Text: validOutput}}})
		r := runtime{control: &trialControl{}, streams: []*ai.AssistantMessageEventStream{s}, out: result{Verified: 1}}
		if got := r.collect(t.Context(), nil); got != "provider" || r.out.Answer != "" {
			t.Fatalf("accepted %s as a submission: %q", reason, got)
		}
	}
	c := &trialControl{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	decision, err := c.finish(ctx, agent.AgentTurnContext{Message: &agent.AssistantMessage{
		StopReason: ai.StopReasonAborted, Content: []ai.AssistantContentBlock{ai.ToolCall{ID: "cancelled"}},
	}})
	if err != nil || decision != nil || c.summary().Requested != 1 {
		t.Fatal("cancelled call must count without a retry")
	}
}
