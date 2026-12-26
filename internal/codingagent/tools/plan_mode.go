package tools

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"strings"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/internal/codingagent/planmode"
)

// EnterPlanModeTool switches the session into read-only Plan Mode so the model
// can explore the codebase and draft a plan into the dedicated plan file.
// Mirrors Claude Code's EnterPlanModeTool.
type EnterPlanModeTool struct {
	Controller *planmode.Controller
}

// NewEnterPlanModeTool creates an EnterPlanModeTool backed by controller.
func NewEnterPlanModeTool(controller *planmode.Controller) *EnterPlanModeTool {
	return &EnterPlanModeTool{Controller: controller}
}

func (t *EnterPlanModeTool) Name() string  { return "enter_plan_mode" }
func (t *EnterPlanModeTool) Label() string { return "Enter Plan Mode" }

func (t *EnterPlanModeTool) ExecutionMode() agent.ToolExecutionMode { return agent.ToolModeSequential }

func (t *EnterPlanModeTool) Schema() ai.ToolSchema {
	if t.Controller.Managed() {
		return toolSchemaWithParameters(ai.ToolSchema{
			Name:        t.Name(),
			Description: "Enter read-only planning. Explore with read-only tools, then submit the complete Markdown plan in exit_plan_mode's plan field for user approval. Shell commands and edits are blocked.",
		}, `{"type":"object","properties":{},"additionalProperties":false}`, false)
	}
	return toolSchemaWithParameters(ai.ToolSchema{
		Name:        "enter_plan_mode",
		Description: "Enter read-only Plan Mode for complex tasks. Code edits and shell mutations are blocked until the written plan is approved via exit_plan_mode.",
	}, `{"type":"object","properties":{}}`, false)
}

func (t *EnterPlanModeTool) Execute(ctx context.Context, _ string, _ json.RawMessage, _ agent.ToolUpdateCallback) (agent.AgentToolResult, error) {
	if ctx.Err() != nil {
		return agent.AgentToolResult{}, ctx.Err()
	}
	if t.Controller == nil {
		return agent.AgentToolResult{}, errors.New("enter_plan_mode: controller is not configured")
	}

	st, err := t.Controller.Enter()
	if err != nil {
		return agent.AgentToolResult{}, err
	}

	msg := fmt.Sprintf(
		"Entered Plan Mode. All code edits and shell commands are blocked except writing your plan to %s.\nExplore the codebase, write a concise step-by-step plan to %s, and then call exit_plan_mode for user approval.",
		st.PlanFile, st.PlanFile,
	)
	if t.Controller.Managed() {
		msg = fmt.Sprintf("Entered read-only Plan Mode. Use read-only tools to investigate. Submit the complete Markdown plan via exit_plan_mode with the plan field. Hiro saves it to %s for review. Do not use write, edit or shell commands.", st.PlanFile)
	}
	return agent.AgentToolResult{
		Content: []ai.ToolResultMessageContent{ai.TextContent{Text: msg}},
		Details: map[string]any{
			"active":       st.Active,
			"planFile":     st.PlanFile,
			"previousMode": string(st.PreviousMode),
		},
	}, nil
}

// ExitPlanModeTool submits the written plan file for user approval and restores
// write permissions only after explicit approval.
// Mirrors Claude Code's ExitPlanModeV2Tool.
type ExitPlanModeTool struct {
	Controller *planmode.Controller
}

// NewExitPlanModeTool creates an ExitPlanModeTool backed by controller.
func NewExitPlanModeTool(controller *planmode.Controller) *ExitPlanModeTool {
	return &ExitPlanModeTool{Controller: controller}
}

func (t *ExitPlanModeTool) Name() string  { return "exit_plan_mode" }
func (t *ExitPlanModeTool) Label() string { return "Exit Plan Mode" }

func (t *ExitPlanModeTool) ExecutionMode() agent.ToolExecutionMode { return agent.ToolModeSequential }

func (t *ExitPlanModeTool) Schema() ai.ToolSchema {
	if t.Controller.Managed() {
		return toolSchemaWithParameters(ai.ToolSchema{
			Name:        t.Name(),
			Description: "Save the full Markdown plan and request user approval. Submit the complete revised plan again after feedback. Only approval restores the previous permission mode.",
		}, `{"type":"object","properties":{"plan":{"type":"string","minLength":1,"description":"Complete Markdown plan with implementation and verification steps."}},"required":["plan"],"additionalProperties":false}`, false)
	}
	return toolSchemaWithParameters(ai.ToolSchema{
		Name:        "exit_plan_mode",
		Description: "Request user approval for the plan written to the plan file and exit Plan Mode so implementation can begin.",
	}, `{"type":"object","properties":{}}`, false)
}

func (t *ExitPlanModeTool) Execute(ctx context.Context, _ string, args json.RawMessage, _ agent.ToolUpdateCallback) (agent.AgentToolResult, error) {
	if ctx.Err() != nil {
		return agent.AgentToolResult{}, ctx.Err()
	}
	if t.Controller == nil {
		return agent.AgentToolResult{}, errors.New("exit_plan_mode: controller is not configured")
	}

	var dec planmode.ExitDecision
	var err error
	if t.Controller.Managed() {
		var input struct {
			Plan string `json:"plan"`
		}
		if err := jsonv2.Unmarshal(args, &input, jsonv2.RejectUnknownMembers(true)); err != nil {
			return agent.AgentToolResult{}, fmt.Errorf("exit_plan_mode: %w", err)
		}
		dec, _, err = t.Controller.SubmitPlan(ctx, input.Plan)
	} else {
		dec, _, err = t.Controller.Exit(ctx)
	}
	if err != nil {
		return agent.AgentToolResult{}, err
	}

	if !dec.Approved {
		msg := "Plan was not approved; remaining in Plan Mode."
		if t.Controller.Managed() {
			msg = "Plan rejected. Remain in read-only Plan Mode and await user guidance. To request review of a revision, provide its complete Markdown text in exit_plan_mode's plan field."
		}
		if fb := strings.TrimSpace(dec.Feedback); fb != "" {
			msg += "\nUser feedback: " + fb
		}
		return agent.AgentToolResult{
			Content: []ai.ToolResultMessageContent{ai.TextContent{Text: msg}},
			Details: map[string]any{
				"approved": false,
				"feedback": dec.Feedback,
			},
		}, nil
	}

	msg := fmt.Sprintf("Plan approved. Exited Plan Mode (permission mode restored to %s). You may now implement the plan.", dec.NextMode)
	return agent.AgentToolResult{
		Content: []ai.ToolResultMessageContent{ai.TextContent{Text: msg}},
		Details: map[string]any{
			"approved": true,
			"nextMode": string(dec.NextMode),
		},
	}, nil
}
