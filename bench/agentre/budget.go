package main

import (
	"context"
	"encoding/json"
	"sync/atomic"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
)

const maxToolCalls = 24

// A trial owns one budget. The agent prepares calls serially, including for
// parallel tools, and finishes the batch before requesting the next turn.
type toolBudget struct {
	remaining int
	slots     map[string]string
	admitted  int
	rejected  int
	executed  atomic.Int32
	failed    atomic.Int32
}

// used includes every call from prior responses, even invalid arguments and
// failed tools. A new response never replenishes the trial's quota.
func (b *toolBudget) beginTurn(used int, closeTools bool) {
	b.slots = nil
	b.remaining = 0
	if !closeTools && used >= 0 {
		b.remaining = maxToolCalls - max(used, b.admitted)
	}
}

func (b *toolBudget) before(ctx context.Context, id, name string, _ json.RawMessage) agent.ToolCallHookResult {
	hook, _ := agent.ToolCallHookContextFrom(ctx)
	if b.remaining > 0 && b.slots == nil && hook.AssistantMessage != nil {
		// Invalid calls can fail validation before the hook. Reserve by position
		// in the original response so later calls cannot take their places.
		b.slots = make(map[string]string)
		position := 0
		for _, block := range hook.AssistantMessage.Content {
			call, ok := block.(ai.ToolCall)
			if !ok {
				continue
			}
			position++
			if _, duplicate := b.slots[call.ID]; duplicate {
				b.slots[call.ID] = "" // Ambiguous IDs cannot authorize either call.
			} else if position <= b.remaining {
				b.slots[call.ID] = call.Name
			}
		}
	}
	if hook.AssistantMessage == nil || id == "" || name == "" || b.slots[id] != name {
		b.rejected++
		return agent.ToolCallHookResult{Block: true, Reason: "No tool budget reserved for this call. Return the final answer."}
	}
	delete(b.slots, id)
	b.admitted++
	return agent.ToolCallHookResult{}
}

// These counts refer only to calls that reached the pre-execution hook.
func (b *toolBudget) counts() (admitted, rejected int) {
	return b.admitted, b.rejected
}

// Only actually executed tools reach the after hook. Leave their results intact.
func (b *toolBudget) after(_ context.Context, _, _ string, _ json.RawMessage, result agent.AgentToolResult) agent.AfterToolCallResult {
	b.executed.Add(1)
	if result.IsError {
		b.failed.Add(1)
	}
	return agent.AfterToolCallResult{}
}

func (b *toolBudget) outcomes() (executed, failed int) {
	return int(b.executed.Load()), int(b.failed.Load())
}
