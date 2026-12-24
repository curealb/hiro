package subagent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
)

const (
	// DefaultMaxTurns bounds a subagent run when neither the request nor the
	// agent definition specifies MaxTurns.
	DefaultMaxTurns = 50

	emptyOutputPlaceholder = "(Subagent completed but returned no output.)"
)

// DefaultDisallowedTools are stripped from every subagent's tool pool by default
// to prevent recursive subagent spawning and interactive user prompts.
// Mirrors Claude Code's ALL_AGENT_DISALLOWED_TOOLS in src/constants/tools.ts.
var DefaultDisallowedTools = map[string]struct{}{
	"subagent":          {},
	"ask_user_question": {},
	"enter_plan_mode":   {},
	"exit_plan_mode":    {},
}

// Progress reports incremental subagent activity to the caller.
type Progress struct {
	AgentName    string
	ToolName     string
	ToolUseCount int
	Turns        int
}

// RunRequest configures one isolated in-process subagent execution.
type RunRequest struct {
	Definition          Definition
	Prompt              string
	Description         string
	Model               *ai.Model
	ParentTools         []agent.AgentTool
	BeforeToolCallHooks []agent.BeforeToolCallHook
	AfterToolCallHooks  []agent.AfterToolCallHook
	StreamFn            agent.StreamFn
	MaxTurns            int
	SystemPromptSuffix  string
	OnProgress          func(Progress)
}

// Result is the finalized summary returned to the parent agent after a subagent
// finishes. Mirrors Claude Code's finalizeAgentTool() output in agentToolUtils.ts.
type Result struct {
	AgentName    string
	Description  string
	Content      string
	Turns        int
	ToolUseCount int
	Duration     time.Duration
	Usage        ai.Usage
	Provider     string
	ModelID      string
}

// ResolveTools filters parentTools according to DefaultDisallowedTools,
// def.DisallowedTools, and def.Tools (when non-nil, acts as an allowlist).
// Mirrors Claude Code's resolveAgentTools() in src/tools/AgentTool/agentToolUtils.ts.
func ResolveTools(def Definition, parentTools []agent.AgentTool) []agent.AgentTool {
	disallowed := make(map[string]struct{}, len(DefaultDisallowedTools)+len(def.DisallowedTools))
	for name := range DefaultDisallowedTools {
		disallowed[name] = struct{}{}
	}
	for _, name := range def.DisallowedTools {
		if trimmed := strings.TrimSpace(name); trimmed != "" {
			disallowed[trimmed] = struct{}{}
		}
	}

	var allowed map[string]struct{}
	if def.Tools != nil {
		allowed = make(map[string]struct{}, len(def.Tools))
		for _, name := range def.Tools {
			if trimmed := strings.TrimSpace(name); trimmed != "" {
				allowed[trimmed] = struct{}{}
			}
		}
	}

	resolved := make([]agent.AgentTool, 0, len(parentTools))
	for _, tool := range parentTools {
		if tool == nil {
			continue
		}
		name := tool.Name()
		if _, blocked := disallowed[name]; blocked {
			continue
		}
		if allowed != nil {
			if _, ok := allowed[name]; !ok {
				continue
			}
		}
		resolved = append(resolved, tool)
	}
	return resolved
}

// Run executes a delegated task inside a fresh, isolated in-process agent.Agent
// loop and returns only the finalized text answer plus aggregated usage metrics.
// Mirrors Claude Code's runAgent() in src/tools/AgentTool/runAgent.ts.
func Run(ctx context.Context, req RunRequest) (Result, error) {
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		return Result{}, errors.New("subagent: prompt is required")
	}

	maxTurns := req.MaxTurns
	if maxTurns <= 0 {
		maxTurns = req.Definition.MaxTurns
	}
	if maxTurns <= 0 {
		maxTurns = DefaultMaxTurns
	}

	systemPrompt := strings.TrimSpace(req.Definition.SystemPrompt)
	if suffix := strings.TrimSpace(req.SystemPromptSuffix); suffix != "" {
		if systemPrompt != "" {
			systemPrompt += "\n\n" + suffix
		} else {
			systemPrompt = suffix
		}
	}

	childTools := ResolveTools(req.Definition, req.ParentTools)

	var turns int
	var toolUseCount int
	startedAt := time.Now()

	child, err := agent.NewAgent(agent.AgentOptions{
		Model:               req.Model,
		Tools:               childTools,
		BeforeToolCallHooks: req.BeforeToolCallHooks,
		AfterToolCallHooks:  req.AfterToolCallHooks,
		SystemPrompt:        systemPrompt,
		MaxTurns:            maxTurns,
		ThinkingLevel:       ai.ThinkingOff,
		StreamFn:            req.StreamFn,
		OnEvent: func(ev agent.AgentEvent) {
			switch e := ev.(type) {
			case agent.ToolExecutionStartEvent:
				toolUseCount++
				if req.OnProgress != nil {
					req.OnProgress(Progress{
						AgentName:    req.Definition.Name,
						ToolName:     e.ToolName,
						ToolUseCount: toolUseCount,
						Turns:        turns,
					})
				}
			case agent.TurnEndEvent:
				turns++
				if req.OnProgress != nil {
					req.OnProgress(Progress{
						AgentName:    req.Definition.Name,
						ToolUseCount: toolUseCount,
						Turns:        turns,
					})
				}
			}
		},
	})
	if err != nil {
		return Result{}, fmt.Errorf("subagent: create agent: %w", err)
	}

	runErr := child.Prompt(ctx, prompt)
	res := finalizeResult(req, child.Messages(), turns, toolUseCount, time.Since(startedAt))
	if runErr != nil {
		return res, runErr
	}
	return res, nil
}

// finalizeResult extracts the last non-empty assistant text response and sums
// token usage across all assistant turns of the subagent transcript.
func finalizeResult(
	req RunRequest,
	messages []agent.AgentMessage,
	turns int,
	toolUseCount int,
	duration time.Duration,
) Result {
	res := Result{
		AgentName:    req.Definition.Name,
		Description:  strings.TrimSpace(req.Description),
		Turns:        turns,
		ToolUseCount: toolUseCount,
		Duration:     duration,
	}
	if req.Model != nil {
		res.Provider = req.Model.ProviderMeta.ProviderID
		res.ModelID = req.Model.ID
	}

	for _, msg := range messages {
		am := msg.Assistant
		if am == nil {
			continue
		}
		if am.Provider != "" {
			res.Provider = am.Provider
		}
		if am.ModelID != "" {
			res.ModelID = am.ModelID
		}
		if am.Usage != nil {
			addUsage(&res.Usage, am.Usage)
		}
		if text := extractAssistantText(*am); text != "" {
			res.Content = text
		}
	}

	if strings.TrimSpace(res.Content) == "" {
		res.Content = emptyOutputPlaceholder
	}
	return res
}

func extractAssistantText(msg agent.AssistantMessage) string {
	var parts []string
	for _, block := range msg.Content {
		if tc, ok := block.(ai.TextContent); ok {
			if trimmed := strings.TrimSpace(tc.Text); trimmed != "" {
				parts = append(parts, trimmed)
			}
		}
	}
	return strings.Join(parts, "\n")
}

func addUsage(dst, src *ai.Usage) {
	if dst == nil || src == nil {
		return
	}
	dst.Input += src.Input
	dst.Output += src.Output
	dst.CacheRead += src.CacheRead
	dst.CacheWrite += src.CacheWrite
	dst.TotalTokens += src.TotalTokens
	dst.Cost.Input += src.Cost.Input
	dst.Cost.Output += src.Cost.Output
	dst.Cost.CacheRead += src.Cost.CacheRead
	dst.Cost.CacheWrite += src.Cost.CacheWrite
	dst.Cost.Total += src.Cost.Total
}

// FormatResult formats a subagent Result with a compact usage footer for the
// parent agent's tool_result message.
func FormatResult(res Result) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(res.Content))
	b.WriteString("\n\n<subagent_usage>\n")
	if res.AgentName != "" {
		fmt.Fprintf(&b, "agent: %s\n", res.AgentName)
	}
	fmt.Fprintf(&b, "turns: %d\n", res.Turns)
	fmt.Fprintf(&b, "tool_uses: %d\n", res.ToolUseCount)
	fmt.Fprintf(&b, "total_tokens: %d\n", res.Usage.TotalTokens)
	fmt.Fprintf(&b, "duration_ms: %d\n", res.Duration.Milliseconds())
	b.WriteString("</subagent_usage>")
	return b.String()
}
