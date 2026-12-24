package coding

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/coding/extension"
	"github.com/Pi-in-Go/PiG/internal/codingagent/subagent"
	"github.com/Pi-in-Go/PiG/internal/codingagent/tools"
)

// SubagentRegistry loads subagent definitions layered by priority:
// built-in < <agentDir>/agents/*.md < <cwd>/.hiro/agents/*.md.
func (s *Session) SubagentRegistry() *subagent.Registry {
	var agentDir, cwd string
	if s.services != nil {
		agentDir = s.services.AgentDir()
		cwd = s.services.CWD()
	}
	reg, _ := subagent.LoadRegistry(agentDir, cwd)
	return reg
}

// SubagentTasks returns the Session's background subagent task manager,
// initializing it lazily on first use. When a background task finishes, its
// usage is appended to the session log and a <task-notification> follow-up
// message is queued onto the parent agent.
func (s *Session) SubagentTasks() *subagent.TaskManager {
	s.compactMu.Lock()
	defer s.compactMu.Unlock()
	if s.subagentTasks == nil {
		s.subagentTasks = subagent.NewTaskManager(func(snap subagent.TaskSnapshot) {
			s.recordSubagentUsage(snap.AgentName, snap.Description, snap.Result)
			if s.agent != nil {
				s.agent.FollowUp(agent.AgentMessage{
					User: &agent.UserMessage{
						Role:      agent.RoleUser,
						Content:   ai.UserText(subagent.FormatNotification(snap)),
						Timestamp: time.Now().UnixMilli(),
					},
				})
			}
		})
	}
	return s.subagentTasks
}

func (s *Session) cancelSubagentTasks() {
	s.compactMu.Lock()
	mgr := s.subagentTasks
	s.compactMu.Unlock()
	if mgr != nil {
		mgr.CancelAll()
	}
}

// NewSubagentTool builds a built-in subagent tool bound to this Session,
// supporting both synchronous execution and run_in_background async launches.
// Passing nil for streamFn uses the Session's standard provider stream path.
func (s *Session) NewSubagentTool(streamFn agent.StreamFn) *tools.SubagentTool {
	tool := tools.NewSubagentTool(s.SubagentRegistry(), func(ctx context.Context, req tools.SubagentToolRequest, onUpdate agent.ToolUpdateCallback) (subagent.Result, error) {
		return s.RunSubagent(ctx, req, streamFn, onUpdate)
	})
	tool.LaunchFn = func(req tools.SubagentToolRequest) (subagent.TaskSnapshot, error) {
		return s.LaunchSubagent(req, streamFn)
	}
	return tool
}

func (s *Session) buildSubagentRunRequest(req tools.SubagentToolRequest, streamFn agent.StreamFn, onUpdate agent.ToolUpdateCallback) (subagent.RunRequest, error) {
	reg := s.SubagentRegistry()
	role := strings.TrimSpace(req.SubagentType)
	if role == "" {
		role = subagent.DefaultAgentName
	}
	def, ok := reg.Get(role)
	if !ok {
		var available []string
		for _, d := range reg.List() {
			available = append(available, d.Name)
		}
		return subagent.RunRequest{}, fmt.Errorf("subagent: unknown subagent_type %q (available: %s)", role, strings.Join(available, ", "))
	}

	if streamFn == nil {
		streamFn = cacheWarmingStreamFn(func() *Session { return s })
	}

	var cwdSuffix string
	if s.services != nil && strings.TrimSpace(s.services.CWD()) != "" {
		cwdSuffix = fmt.Sprintf("Working directory: %s", s.services.CWD())
	}

	return subagent.RunRequest{
		Definition:  def,
		Prompt:      req.Prompt,
		Description: req.Description,
		Model:       s.agent.Model(),
		ParentTools: s.agent.Tools(),
		// Resolve policy at execution time, including plan transitions while
		// the child is running. Only forward the session's built-in guards.
		BeforeToolCallHooks: []agent.BeforeToolCallHook{s.permissionBeforeToolCallHook, s.editGuardBeforeToolCallHook},
		AfterToolCallHooks:  []agent.AfterToolCallHook{s.editGuardAfterToolCallHook},
		StreamFn:            streamFn,
		MaxTurns:            req.MaxTurns,
		SystemPromptSuffix:  cwdSuffix,
		OnProgress: func(p subagent.Progress) {
			if onUpdate == nil {
				return
			}
			status := fmt.Sprintf("[%s] turns=%d tool_uses=%d", p.AgentName, p.Turns, p.ToolUseCount)
			if p.ToolName != "" {
				status += " running=" + p.ToolName
			}
			onUpdate(agent.AgentToolResult{
				Content: []ai.ToolResultMessageContent{ai.TextContent{Text: status}},
			})
		},
	}, nil
}

func (s *Session) recordSubagentUsage(agentName, description string, res subagent.Result) {
	if res.Usage.TotalTokens <= 0 || s.inner.Load() == nil {
		return
	}
	note := agentName
	if desc := strings.TrimSpace(description); desc != "" {
		note += ": " + desc
	}
	_, _ = s.AppendUsage(extension.UsageRecord{
		Kind:     "subagent",
		Provider: res.Provider,
		Model:    res.ModelID,
		Usage:    res.Usage,
		Note:     note,
	})
}

// RunSubagent executes a delegated task in an isolated in-process subagent loop
// and records its token usage onto the parent session via AppendUsage without
// polluting the parent LLM transcript.
func (s *Session) RunSubagent(
	ctx context.Context,
	req tools.SubagentToolRequest,
	streamFn agent.StreamFn,
	onUpdate agent.ToolUpdateCallback,
) (subagent.Result, error) {
	runReq, err := s.buildSubagentRunRequest(req, streamFn, onUpdate)
	if err != nil {
		return subagent.Result{}, err
	}
	res, err := subagent.Run(ctx, runReq)
	s.recordSubagentUsage(runReq.Definition.Name, req.Description, res)
	return res, err
}

// LaunchSubagent starts a delegated task asynchronously in the background.
// Completion automatically records usage and queues a <task-notification>
// follow-up message onto the parent agent.
func (s *Session) LaunchSubagent(req tools.SubagentToolRequest, streamFn agent.StreamFn) (subagent.TaskSnapshot, error) {
	runReq, err := s.buildSubagentRunRequest(req, streamFn, nil)
	if err != nil {
		return subagent.TaskSnapshot{}, err
	}
	return s.SubagentTasks().Launch(runReq)
}
