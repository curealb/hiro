package runner

import (
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/internal/analysis"
)

// CodingOptions attaches tools to an existing conversation. The owner supplies
// only active, permission-bound native tools, never the whole parent registry.
type CodingOptions struct {
	// These are configuration limits for the tool description. Only
	// ChildTools grants actual access at delegation time.
	AgentModel  string
	AgentTools  []string
	Enabled     func(string) bool
	ChildTools  func() []agent.AgentTool
	ChildBefore []agent.BeforeToolCallHook
	ChildAfter  []agent.AfterToolCallHook
	Progress    func([]MemberInfo)
	Usage       func(id, provider, model string, usage ai.Usage)
}

type codingState struct {
	CodingOptions
	open    sync.Once
	openErr error
	parent  *ai.Model
}

// NewCoding uses the ordinary session's transcript and model consent. File
// handles and report storage are opened only when a file tool actually runs.
func NewCoding(opts Options, parent *agent.Agent, hooks CodingOptions) *Session {
	hooks.AgentTools = slices.Clone(hooks.AgentTools)
	s := &Session{
		State:  State{ID: rand.Text(), Root: opts.Root, Config: opts.Config},
		skills: opts.Skills, runtime: opts.Runtime, ui: opts.UI, agent: parent,
		slots:  make(chan struct{}, opts.Config.Sandbox.MaxConcurrency),
		coding: &codingState{CodingOptions: hooks}, consented: true,
	}
	s.resetBudget()
	return s
}

// Coding descriptions travel with the tool schemas, including when a custom
// system prompt replaces the ordinary tool instructions. Schema generation
// can run under the parent's registry lock, so only read configuration here.
func (s *Session) codingDescription(name, description string) string {
	switch name {
	case "spawn_agent":
		return s.spawnDescription()
	case "wait_agent":
		return `Collect an agent's result by ID or wait for the next unread result. Use the returned ID as in {"id":"agent-1"}, or omit id for any unread result. On timeout wait again for the same task. Default timeoutMs is 10000, maximum 60000. Report actual results and failures.`
	case "list_agents":
		return "List retained agents in this session with IDs, roles, models and statuses. Results are omitted."
	case "send_message":
		return "Queue a correction or extra context for a running agent by ID. The response confirms queuing only."
	case "followup_task":
		return "Give an idle agent a new task by ID and message, retaining its prior conversation. Unfinished work is cancelled at turn end."
	case "interrupt_agent":
		return "Cancel an agent's running task by ID. Its history and slot are retained."
	case "close_agent":
		return "Stop the agent, discard its history and release any retained slot."
	case "load_skill":
		if len(s.Config.Skills.Enabled) == 0 {
			return "No Skills are enabled for this session."
		}
		return description + " Enabled IDs: " + strings.Join(s.Config.Skills.Enabled, ", ")
	}
	return strings.ReplaceAll(description, "analysis ", "coding ")
}

func (s *Session) spawnDescription() string {
	model := s.coding.AgentModel
	if model == "" {
		model = "the parent model"
	}
	tools := strings.Join(s.coding.AgentTools, ", ")
	if tools == "" {
		tools = "none"
	}
	text := fmt.Sprintf("Launch a coding subagent on an independent task and return its ID. Trust current tool declarations over earlier claims. For explicit requests to run or verify live agents, call this tool directly. Never substitute mock tests, scripts or invented results. "+
		"Each agent uses %s without the parent transcript. Choose general (default), worker (implementation), explore (read-only research) or plan (read-only planning). "+
		"Child tool allowlist (%s) is limited by active parent tools, approvals and sandbox. Up to %d concurrent agents across %d layers; finished agents free concurrency automatically. ",
		model, tools, s.Config.Agents.MaxAgents, max(1, s.Config.Agents.MaxDepth))
	if n := s.Config.Agents.MaxTurns; n > 0 {
		text += fmt.Sprintf("Up to %d model turns per task. ", n)
	}
	if n := s.Config.Agents.MaxTotalTurns; n > 0 {
		text += fmt.Sprintf("Shared budget of %d model calls per parent turn. ", n)
	}
	if n := s.Config.Agents.MaxRetained; n > 0 {
		text += fmt.Sprintf("Up to %d retained agents. ", n)
	}
	if s.Config.Agents.MaxAgents > 1 {
		text += "For parallel work, issue one spawn_agent call per independent task in a single response, up to the free slots, before waiting. "
	}
	text += `Give a self-contained assignment like {"role":"plan","message":"Propose edge cases for an integer sum function."}. `
	if slices.Contains(s.Config.Tools, "wait_agent") {
		text += "Call wait_agent for each returned ID before answering."
	} else {
		text += "Result collection is disabled."
	}
	text += " Unfinished agents are cancelled when the parent turn ends."
	if slices.Contains(s.Config.Tools, "close_agent") {
		text += " Use close_agent to discard unneeded history."
	}
	return text
}

func (s *Session) ensureWorkspace() error {
	if s.coding == nil {
		return nil
	}
	s.coding.open.Do(func() {
		s.workspace, s.coding.openErr = analysis.OpenWorkspace(s.Root, s.skills.AgentDir, s.Config.Results)
		if s.workspace != nil {
			s.Reports = s.workspace.Reports.Name()
		}
	})
	return s.coding.openErr
}

func (s *Session) CodingTools() []agent.AgentTool {
	tools := make([]agent.AgentTool, 0, len(s.Config.Tools))
	for _, name := range s.Config.Tools {
		tools = append(tools, tool{s, name})
	}
	return tools
}

// IsCodingTool checks the concrete implementation, not a name supplied by an extension.
func IsCodingTool(value agent.AgentTool) bool {
	t, ok := value.(tool)
	return ok && t.s.coding != nil
}

func (s *Session) BeginCoding(ctx context.Context, parent, child *ai.Model, level ai.ModelThinkingLevel, reset bool) {
	if reset || s.model != child || s.coding.parent != parent || s.thinking != level {
		s.clearAgents()
	}
	s.coding.parent, s.model, s.thinking = parent, child, level
	if parent != nil {
		s.Model = parent.ProviderMeta.ProviderID + "/" + parent.ID
	}
	s.turnCtx = ctx
	s.beginAgents(ctx)
}

func (s *Session) EndCoding() {
	s.endAgents()
	s.stopJobs()
}

// A fork may keep the outer coding.Session object. Never share workers,
// cached artifacts or a context projection across transcript identities.
func (s *Session) ResetCoding() {
	_ = s.Close()
	s.ID, s.Reports = rand.Text(), ""
	s.workspace = nil
	s.coding = &codingState{CodingOptions: s.coding.CodingOptions}
	s.compact = contextSummary{}
}

func (s *Session) CodingContext(ctx context.Context, messages []agent.AgentMessage) ([]agent.AgentMessage, error) {
	s.resetBudget()
	return s.projectContext(ctx, messages)
}

// Manual invocation is an explicit user action. A model-initiated load still
// goes through tool.run and requires a separate UI confirmation.
func (s *Session) SkillPrompt(id, text string) (string, error) {
	if !slices.Contains(s.Config.Tools, "load_skill") {
		return "", fmt.Errorf("load_skill is disabled")
	}
	body, err := s.skills.Load(s.Config.Skills, id)
	if err != nil {
		return "", err
	}
	return "User-selected coding skill " + id + ":\n" + body + "\n\nUser request:\n" + strings.TrimSpace(text), nil
}

func (s *Session) codingHistory() []Message {
	var out []Message
	for _, m := range s.agent.MessagesSnapshot() {
		switch {
		case m.User != nil:
			switch body := m.User.Content.(type) {
			case ai.UserText:
				out = append(out, Message{"user", string(body)})
			case ai.UserContentBlocks:
				out = append(out, Message{"user", ai.ContentText(body)})
			}
		case m.Assistant != nil:
			out = append(out, Message{"assistant", ai.ContentText(m.Assistant.Observe().Content)})
		case m.ToolResult != nil && m.ToolResult.ToolName != "load_skill":
			out = append(out, Message{"tool", m.ToolResult.ToolName + "\n" + m.ToolResult.Text()})
		}
	}
	return out
}
