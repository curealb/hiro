package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/internal/codingagent/subagent"
)

// SubagentToolRequest is the parsed input payload for the built-in subagent tool.
type SubagentToolRequest struct {
	Description     string `json:"description"`
	Prompt          string `json:"prompt"`
	SubagentType    string `json:"subagent_type,omitempty"`
	MaxTurns        int    `json:"max_turns,omitempty"`
	RunInBackground bool   `json:"run_in_background,omitempty"`
}

// SubagentExecutor runs one delegated subagent task synchronously and returns its finalized result.
type SubagentExecutor func(ctx context.Context, req SubagentToolRequest, onUpdate agent.ToolUpdateCallback) (subagent.Result, error)

// SubagentBackgroundLauncher starts a delegated subagent task asynchronously in the background.
type SubagentBackgroundLauncher func(req SubagentToolRequest) (subagent.TaskSnapshot, error)

// SubagentTool exposes in-process subagent delegation to the parent model.
// Mirrors Claude Code's AgentTool in src/tools/AgentTool/AgentTool.tsx.
type SubagentTool struct {
	Registry  *subagent.Registry
	ExecuteFn SubagentExecutor
	LaunchFn  SubagentBackgroundLauncher
}

// NewSubagentTool creates a SubagentTool backed by registry and executeFn.
func NewSubagentTool(registry *subagent.Registry, executeFn SubagentExecutor) *SubagentTool {
	return &SubagentTool{
		Registry:  registry,
		ExecuteFn: executeFn,
	}
}

func (t *SubagentTool) Name() string  { return "subagent" }
func (t *SubagentTool) Label() string { return "Subagent" }

func (t *SubagentTool) ExecutionMode() agent.ToolExecutionMode { return agent.ToolModeParallel }

func (t *SubagentTool) Schema() ai.ToolSchema {
	desc := t.buildDescription()
	return toolSchemaWithParameters(ai.ToolSchema{
		Name:        "subagent",
		Description: desc,
	}, `{"type":"object","required":["description","prompt"],"properties":{
		"description":{"type":"string","description":"Short (3-5 word) summary of the delegated task"},
		"prompt":{"type":"string","description":"Complete, self-contained task instructions for the subagent"},
		"subagent_type":{"type":"string","description":"Specialized agent role to use (defaults to general-purpose)"},
		"max_turns":{"type":"integer","description":"Optional maximum number of LLM turns for this subagent"},
		"run_in_background":{"type":"boolean","description":"Set to true to run this subagent asynchronously in the background; you will receive a <task-notification> when it finishes"}
	}}`, false)
}

func (t *SubagentTool) buildDescription() string {
	var b strings.Builder
	b.WriteString("Delegate a focused task to an isolated subagent with its own context window and restricted tool set. Returns only the final summary to keep the parent context clean.")
	if t.Registry != nil {
		defs := t.Registry.List()
		if len(defs) > 0 {
			b.WriteString("\n\nAvailable subagent_type values:")
			for _, def := range defs {
				fmt.Fprintf(&b, "\n- %s: %s", def.Name, def.Description)
			}
		}
	}
	return b.String()
}

func (t *SubagentTool) Execute(ctx context.Context, _ string, rawParams json.RawMessage, onUpdate agent.ToolUpdateCallback) (agent.AgentToolResult, error) {
	var req SubagentToolRequest
	if err := json.Unmarshal(rawParams, &req); err != nil {
		return agent.AgentToolResult{}, fmt.Errorf("subagent: invalid params: %w", err)
	}
	if ctx.Err() != nil {
		return agent.AgentToolResult{
			Content: []ai.ToolResultMessageContent{ai.TextContent{Text: "Subagent aborted"}},
		}, ctx.Err()
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return agent.AgentToolResult{}, fmt.Errorf("subagent: prompt is required")
	}

	if req.RunInBackground {
		if t.LaunchFn == nil {
			return agent.AgentToolResult{}, fmt.Errorf("subagent: background launcher is not configured")
		}
		snap, err := t.LaunchFn(req)
		if err != nil {
			return agent.AgentToolResult{}, err
		}
		msg := fmt.Sprintf("Background subagent launched (task_id=%s, agent=%s, status=%s). You will receive a <task-notification> when it completes.", snap.ID, snap.AgentName, snap.Status)
		return agent.AgentToolResult{
			Content: []ai.ToolResultMessageContent{ai.TextContent{Text: msg}},
			Details: map[string]any{
				"status":      "async_launched",
				"taskId":      snap.ID,
				"agentName":   snap.AgentName,
				"description": snap.Description,
			},
		}, nil
	}

	if t.ExecuteFn == nil {
		return agent.AgentToolResult{}, fmt.Errorf("subagent: executor is not configured")
	}

	res, err := t.ExecuteFn(ctx, req, onUpdate)
	if err != nil {
		return agent.AgentToolResult{}, err
	}

	return agent.AgentToolResult{
		Content: []ai.ToolResultMessageContent{
			ai.TextContent{Text: subagent.FormatResult(res)},
		},
		Details: map[string]any{
			"agentName":    res.AgentName,
			"description":  res.Description,
			"turns":        res.Turns,
			"toolUseCount": res.ToolUseCount,
			"totalTokens":  res.Usage.TotalTokens,
			"durationMs":   res.Duration.Milliseconds(),
		},
	}, nil
}
