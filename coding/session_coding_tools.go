package coding

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/coding/extension"
	"github.com/Pi-in-Go/PiG/internal/analysis"
	"github.com/Pi-in-Go/PiG/internal/analysis/runner"
	"github.com/Pi-in-Go/PiG/internal/codingagent/permissions"
	"github.com/Pi-in-Go/PiG/internal/codingagent/tools"
	"github.com/Pi-in-Go/PiG/internal/toolcatalog"
)

// codingTools belongs to exactly one parent transcript. Configuration changes
// occur only while idle. Workers receive the parent's bound tool objects so
// approvals apply to the final arguments and the actual implementation.
type codingTools struct {
	cfg       analysis.CodingConfig
	run       *runner.Session
	model     *ai.Model
	previous  []agent.AgentTool
	policy    *boundToolPolicy
	sessionID string
	notice    codingToolNotice
	plan      codingPlan
	match     toolcatalog.MatchFunc
	search    *codingSearch
}

func (s *Session) CodingToolsConfig() analysis.CodingConfig {
	if c := s.codingTools.Load(); c != nil {
		return c.cfg.Clone()
	}
	cfg := analysis.DefaultCodingConfig()
	cfg.Tools = []string{}
	return cfg
}

func (s *Session) CodingSkillPrompt(id, text string) (string, error) {
	c := s.codingTools.Load()
	if c == nil || !c.agentToolActive(s, "load_skill") {
		return "", errors.New("load_skill is disabled")
	}
	return c.run.SkillPrompt(id, text)
}

// ConfigureCodingTools changes the ordinary session only. Never register
// unselected tools: reload, restore and nested calls must obey the same list.
func (s *Session) ConfigureCodingTools(cfg analysis.CodingConfig, ui runner.UI, progress func([]runner.MemberInfo)) error {
	return s.ConfigureCodingToolsWithSearch(cfg, ui, progress, nil)
}

// ConfigureCodingToolsWithSearch lets the host supply its compiled-in matcher.
// Embedders that omit built-in extensions keep the original direct loadout.
func (s *Session) ConfigureCodingToolsWithSearch(cfg analysis.CodingConfig, ui runner.UI, progress func([]runner.MemberInfo), match toolcatalog.MatchFunc) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	if !s.IsIdle() {
		return errors.New("cannot reconfigure tools while a prompt is active")
	}
	if s.CodingPlanActive() {
		return errors.New("请先批准或取消当前计划，再调整编程工具")
	}
	c := &codingTools{match: match, cfg: cfg.Clone(), sessionID: s.ID()}
	if old := s.codingTools.Load(); old != nil && old.sessionID == c.sessionID {
		c.notice = old.notice
	} else {
		c.notice.restored = len(s.agent.MessagesSnapshot()) != 0
	}
	if cfg.AgentModel != "" {
		provider, id, _ := strings.Cut(cfg.AgentModel, "/")
		c.model = s.ModelRuntime().GetModel(provider, id)
		if c.model == nil {
			return fmt.Errorf("找不到子代理模型 %s", cfg.AgentModel)
		}
	}
	if ui == nil {
		ui = codingToolUI{s}
	}
	c.plan.ui = ui
	s.loadout.applyMu.Lock()
	defer s.loadout.applyMu.Unlock()
	s.toolRegistryMu.Lock()
	defer s.toolRegistryMu.Unlock()

	r := s.toolRegistry
	r.base = slices.DeleteFunc(slices.Clone(r.base), isCodingEntry)
	// An explicit CLI selection may opt in to individual extra tools. Do
	// not expand wildcards into every optional service or local skill.
	if s.codingTools.Load() == nil {
		for _, name := range analysis.CodingToolNames() {
			_, named := r.allowed[name]
			if (named || slices.Contains(r.defaultToolModifiers, "+"+name)) && !slices.Contains(c.cfg.Tools, name) {
				c.cfg.Tools = append(c.cfg.Tools, name)
			}
		}
	}
	c.cfg.Tools = slices.DeleteFunc(c.cfg.Tools, func(name string) bool {
		if r.noCodingTools || slices.Contains(r.defaultToolModifiers, "-"+name) {
			return true
		}
		if !r.filter.AllowsTool(extension.ToolInfo{Name: name, SourceInfo: syntheticToolSource(name, "builtin")}) {
			return true
		}
		entry, exists := r.entry(name)
		return exists && !isCodingEntry(entry)
	})
	// A CLI filter may remove just one half of a dependent pair.
	if !slices.Contains(c.cfg.Tools, "exec_command") || !slices.Contains(c.cfg.Tools, "write_stdin") {
		c.cfg.Tools = slices.DeleteFunc(c.cfg.Tools, func(n string) bool { return n == "exec_command" || n == "write_stdin" })
	}
	if !slices.Contains(c.cfg.Tools, "save_report") {
		c.cfg.Tools = slices.DeleteFunc(c.cfg.Tools, func(n string) bool { return n == "apply_patch" })
	}
	if !slices.Contains(c.cfg.Tools, "read_artifact") {
		c.cfg.Tools = slices.DeleteFunc(c.cfg.Tools, func(n string) bool { return n == "cache_result" })
	}

	if !slices.Contains(c.cfg.Tools, "enter_plan_mode") || !slices.Contains(c.cfg.Tools, "exit_plan_mode") {
		c.cfg.Tools = slices.DeleteFunc(c.cfg.Tools, isPlanAction)
	}
	if !r.allowsCodingSearch() {
		c.match = nil
	}
	before := slices.Clone(s.callerHooks.beforeToolCall)
	before = append(before, s.permissionBeforeToolCallHook, s.editGuardBeforeToolCallHook, c.childGuard(s))
	after := append(slices.Clone(s.callerHooks.afterToolCall), s.editGuardAfterToolCallHook)
	runnerConfig := c.cfg.Config
	runnerConfig.Tools = slices.DeleteFunc(slices.Clone(c.cfg.Tools), isPlanAction)
	c.run = runner.NewCoding(runner.Options{
		Root: s.CWD(), Search: c.match, Config: runnerConfig, Runtime: s.ModelRuntime(), UI: ui,
		Skills: analysis.SkillCatalog{AgentDir: s.services.AgentDir(), ProjectDir: s.CWD()},
	}, s.agent, runner.CodingOptions{
		AgentModel: c.cfg.AgentModel, AgentTools: c.cfg.AgentTools,
		Enabled:     func(name string) bool { return c.agentToolActive(s, name) },
		ChildTools:  func() []agent.AgentTool { return c.childTools(s) },
		ChildBefore: before, ChildAfter: after, Progress: progress,
		Usage: func(id, provider, model string, usage ai.Usage) {
			if usage.TotalTokens > 0 {
				_, _ = s.AppendUsage(extension.UsageRecord{Kind: "subagent", Provider: provider, Model: model, Usage: usage, Note: id})
			}
		},
	})
	selected := c.run.CodingTools()
	if slices.Contains(c.cfg.Tools, "enter_plan_mode") {
		selected = append(selected, codingPlanActions(s, c)...)
	}
	for _, tool := range selected {
		def := codingToolDefinition(tool)
		r.base = append(r.base, sessionToolEntry{tool: tool, registration: extension.RegisteredTool{
			Definition: def, SourceInfo: syntheticToolSource(tool.Name(), "builtin"),
		}})
	}
	c.search = c.installSearch(s, &r)
	if err := r.refresh(s.currentRunner()); err != nil {
		_ = c.run.Close()
		return err
	}
	active := s.ActiveToolNames()
	previous := s.codingTools.Load()
	// A pre-search transcript contains all definitions. Only restore learned
	// tools from a branch that actually had a discovery entry.
	learned := s.pendingToolNames
	if previous != nil && previous.sessionID == c.sessionID && previous.search != nil {
		learned = active
	} else if !s.restoredCodingSearch {
		learned = nil
	}
	active = slices.DeleteFunc(slices.Clone(active), func(name string) bool {
		e, ok := s.toolRegistry.entry(name)
		return ok && isCodingEntry(e)
	})
	next := r.codingLoadout(active, learned)
	// Late MCP tools remain pending. Old hiro selections have just been
	// resolved and must not get another chance on BindExtensions/refresh.
	managed := analysis.CodingToolNames()
	s.pendingToolNames = slices.DeleteFunc(s.pendingToolNames, func(n string) bool {
		return slices.Contains(managed, n)
	})
	s.toolRegistry = r
	s.tools = r.tools()
	s.refreshPartialArgToolsLocked()
	old := s.codingTools.Swap(c)
	s.setActiveToolsByName(next)
	if old != nil {
		_ = old.run.Close()
	}
	return nil
}

func isPlanAction(name string) bool { return name == "enter_plan_mode" || name == "exit_plan_mode" }
func isManagedCodingTool(t agent.AgentTool) bool {
	_, plan := t.(*codingPlanAction)
	return plan || runner.IsCodingTool(t)
}
func isCodingEntry(entry sessionToolEntry) bool {
	return isManagedCodingTool(entry.tool) || isCodingSearch(entry.tool)
}

func boundImplementation(t agent.AgentTool) agent.AgentTool {
	switch b := t.(type) {
	case *sessionBoundTool:
		return b.AgentTool
	case *sessionBoundArgumentTool:
		return b.AgentTool
	}
	return nil
}

func (c *codingTools) childTools(s *Session) []agent.AgentTool {
	var result []agent.AgentTool
	approver := s.PermissionApprover()
	readOnly := s.CodingPlanActive() || approver != nil && approver.Engine.Mode() == permissions.ModePlan
	for _, t := range s.agent.Tools() {
		if !slices.Contains(c.cfg.AgentTools, t.Name()) {
			continue
		}
		switch boundImplementation(t).(type) {
		case *tools.ReadTool, *tools.GrepTool, *tools.LsTool, *tools.FindTool:
			result = append(result, t)
		case *tools.WriteTool, *tools.EditTool, *tools.BashTool:
			if !readOnly {
				result = append(result, t)
			}
		}
	}
	return result
}

func (c *codingTools) agentToolActive(s *Session, name string) bool {
	s.toolRegistryMu.RLock()
	defer s.toolRegistryMu.RUnlock()
	e, ok := s.toolRegistry.entry(name)
	if !ok || s.codingTools.Load() != c || !runner.IsCodingTool(e.tool) {
		return false
	}
	// Child and manual actions can use enabled tools before the parent
	// discovers them, but never a replacement registered under that name.
	return slices.ContainsFunc(s.agent.Tools(), func(t agent.AgentTool) bool {
		impl := boundImplementation(t)
		return t.Name() == name && runner.IsCodingTool(impl) ||
			e.registration.Definition.Exposure == extension.ToolExposureDeferred && isCodingSearch(impl)
	})
}

// Re-check membership at execution as an extension can change the active
// loadout even in the middle of a parent prompt.
func (c *codingTools) childGuard(s *Session) agent.BeforeToolCallHook {
	return func(_ context.Context, _, name string, _ json.RawMessage) agent.ToolCallHookResult {
		// The runner constructs its own model-only search tool. ChildTools
		// only passes concrete native file tools, never an extension.
		ownSearch := name == toolcatalog.Name && c.match != nil && s.codingTools.Load() == c
		if ownSearch || c.agentToolActive(s, name) {
			return agent.ToolCallHookResult{}
		}
		if s.codingTools.Load() == c && slices.ContainsFunc(c.childTools(s), func(t agent.AgentTool) bool { return t.Name() == name }) {
			return agent.ToolCallHookResult{}
		}
		return agent.ToolCallHookResult{Block: true, Reason: "tool no longer available to this child"}
	}
}

func (c *codingTools) begin(ctx context.Context, s *Session) {
	parent, child := s.Model(), c.model
	if child == nil {
		child = parent
	}
	level := s.ThinkingLevel()
	if child != nil {
		level = ai.ClampThinkingLevel(child, level)
	}
	active, policy := c.childTools(s), s.boundPermissions.Load()
	// A prompt re-wraps the same native tools. Compare the implementations
	// so a follow-up can resume the worker until a capability changes.
	for i, t := range active {
		active[i] = boundImplementation(t)
	}
	if c.sessionID != s.ID() {
		c.run.ResetCoding()
		c.sessionID = s.ID()
		c.notice = codingToolNotice{restored: len(s.agent.MessagesSnapshot()) != 0}
	}
	reset := !slices.Equal(active, c.previous) || c.policy != policy
	c.previous, c.policy = active, policy
	c.run.BeginCoding(ctx, parent, child, level, reset)
}

func (s *Session) closeCodingTools() {
	s.cancelCodingPlan()
	if c := s.codingTools.Swap(nil); c != nil {
		_ = c.run.Close()
	}
}

// Resolve the UI at call time: interactive mode binds it after startup and
// replaces it on reload. Headless runs cannot silently approve requests.
type codingToolUI struct{ s *Session }

func (u codingToolUI) current() extension.UIContext {
	if r := u.s.currentRunner(); r != nil {
		return r.GetUIContext()
	}
	return extension.NoopUIContext
}

func (u codingToolUI) Confirm(ctx context.Context, title, text string) (bool, error) {
	return u.current().Confirm(ctx, title, text, extension.ExtensionUIDialogOptions{})
}

func (u codingToolUI) Ask(ctx context.Context, question string, options []string) (string, error) {
	ui := u.current()
	if ui == extension.NoopUIContext {
		return "", errors.New("interactive input unavailable")
	}
	if len(options) > 0 {
		return ui.Select(ctx, question, options, extension.ExtensionUIDialogOptions{})
	}
	return ui.Input(ctx, question, "", extension.ExtensionUIDialogOptions{})
}
