package permissions

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
)

// Mode controls the baseline approval policy for tool calls.
// Mirrors PermissionMode in src/utils/permissions/PermissionMode.ts.
type Mode string

const (
	ModeDefault           Mode = "default"
	ModeAcceptEdits       Mode = "acceptEdits"
	ModePlan              Mode = "plan"
	ModeBypassPermissions Mode = "bypassPermissions"
	ModeDontAsk           Mode = "dontAsk"
)

// Behavior is the three-state outcome of a permission check.
type Behavior string

const (
	BehaviorAllow Behavior = "allow"
	BehaviorDeny  Behavior = "deny"
	BehaviorAsk   Behavior = "ask"
)

// Request describes one pending tool invocation to evaluate.
type Request struct {
	// GuardedBuiltin is set only for concrete built-ins limited to reading,
	// session state, or delegation with its own execution-time authorization.
	GuardedBuiltin bool
	// CustomImplementation prevents a bound replacement from inheriting
	// the default read or edit privileges of a built-in with the same name.
	CustomImplementation bool
	BuiltinEditPath      string // resolved only for the built-in file writers, never an extension of the same name
	ToolCallID           string // correlates interactive decisions with concurrent tool calls
	ToolName             string
	Subject              string // command string for bash, path for read/edit/write, etc.
	Sandboxed            bool   // restricted execution is already bound to this call
	HostReason           string // reason for a one-time request to run outside the workspace sandbox
}

// Decision explains why a tool invocation was allowed, denied, or flagged for confirmation.
type Decision struct {
	Behavior    Behavior
	Reason      string
	MatchedRule string
	Source      string // "deny_rule", "ask_rule", "allow_rule", "mode", "sandbox", "default"
}

// Policy configures the Engine's mode, rules, and sandbox auto-allow linkage.
type Policy struct {
	Mode                     Mode
	AutoAllowBashIfSandboxed bool
	PlanFilePath             string // sole file path writable while in ModePlan
	DenyRules                []Rule
	AskRules                 []Rule
	AllowRules               []Rule
}

// DefaultReadOnlyTools are auto-allowed in default/acceptEdits/plan modes unless
// explicitly denied or marked ask by a rule.
var DefaultReadOnlyTools = map[string]struct{}{
	"read":            {},
	"grep":            {},
	"find":            {},
	"ls":              {},
	"glob":            {},
	"history_search":  {},
	"history_read":    {},
	"enter_plan_mode": {},
	"exit_plan_mode":  {},
}

// DefaultEditTools are auto-allowed in acceptEdits mode unless denied/asked.
var DefaultEditTools = map[string]struct{}{
	"edit":  {},
	"write": {},
}

// Engine evaluates tool invocations against layered permission rules, modes,
// and sandbox auto-allow settings.
// Mirrors hasPermissionsToUseTool in src/utils/permissions/permissions.ts.
type Engine struct {
	mu     sync.RWMutex
	policy Policy
}

// NewEngine creates an Engine with policy (defaulting empty Mode to ModeDefault).
func NewEngine(policy Policy) *Engine {
	if policy.Mode == "" {
		policy.Mode = ModeDefault
	}
	return &Engine{policy: policy}
}

// Mode returns the active permission mode.
func (e *Engine) Mode() Mode {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.policy.Mode
}

// SetMode changes the active permission mode.
func (e *Engine) SetMode(mode Mode) {
	if mode == "" {
		mode = ModeDefault
	}
	e.mu.Lock()
	e.policy.Mode = mode
	e.mu.Unlock()
}

// SetPlanFilePath sets the sole markdown plan file path allowed for edit/write
// while the engine is in ModePlan.
func (e *Engine) SetPlanFilePath(path string) {
	e.mu.Lock()
	e.policy.PlanFilePath = strings.TrimSpace(path)
	e.mu.Unlock()
}

// AddAllowRule appends a dynamic allow rule (e.g., when the user chooses "allow for session").
func (e *Engine) AddAllowRule(r Rule) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, existing := range e.policy.AllowRules {
		if existing == r {
			return
		}
	}
	e.policy.AllowRules = append(e.policy.AllowRules, r)
}

// AddDenyRule appends a deny rule.
func (e *Engine) AddDenyRule(r Rule) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.policy.DenyRules = append(e.policy.DenyRules, r)
}

// AddAskRule appends an ask rule.
func (e *Engine) AddAskRule(r Rule) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.policy.AskRules = append(e.policy.AskRules, r)
}

// Evaluate applies the strict priority chain:
//  1. Explicit Deny rules (always win, even in bypassPermissions)
//  2. Plan mode constrains even previously granted session rules.
//  3. Explicit Ask rules (downgraded to Deny in dontAsk mode)
//  4. Explicit Allow rules
//  5. Permission mode policy (bypassPermissions / plan / read-only / acceptEdits)
//  6. Sandbox auto-allow for sandboxed bash commands (AutoAllowBashIfSandboxed)
//  7. Fallback: Ask (or Deny in dontAsk mode)
func (e *Engine) Evaluate(req Request) Decision {
	e.mu.RLock()
	policy := e.policy
	e.mu.RUnlock()

	tool := strings.ToLower(strings.TrimSpace(req.ToolName))
	readOnly := req.ReadOnly()
	edit := !req.CustomImplementation && isEditTool(tool)

	// 1. Deny rules always win.
	for _, r := range policy.DenyRules {
		if r.Matches(tool, req.Subject) {
			return Decision{
				Behavior:    BehaviorDeny,
				Reason:      fmt.Sprintf("blocked by deny rule %q", r.String()),
				MatchedRule: r.String(),
				Source:      "deny_rule",
			}
		}
	}

	// Asking for approval must not turn a prohibited plan-time action into an allow.
	if policy.Mode == ModePlan && !readOnly &&
		!(edit && isPlanFileMatch(req.Subject, policy.PlanFilePath)) {
		return Decision{Behavior: BehaviorDeny, Reason: fmt.Sprintf("tool %q is blocked in plan mode (read-only except plan file)", tool), Source: "mode"}
	}

	// 3. Ask rules require confirmation (or deny in dontAsk mode).
	for _, r := range policy.AskRules {
		if r.Matches(tool, req.Subject) {
			if policy.Mode == ModeDontAsk {
				return Decision{
					Behavior:    BehaviorDeny,
					Reason:      fmt.Sprintf("dontAsk mode rejects ask rule %q", r.String()),
					MatchedRule: r.String(),
					Source:      "ask_rule",
				}
			}
			return Decision{
				Behavior:    BehaviorAsk,
				Reason:      fmt.Sprintf("requires approval by ask rule %q", r.String()),
				MatchedRule: r.String(),
				Source:      "ask_rule",
			}
		}
	}

	// Explicit host access must never inherit a sandbox or session grant.
	if req.HostReason != "" {
		if policy.Mode == ModeDontAsk {
			return Decision{Behavior: BehaviorDeny, Reason: "host execution requires approval", Source: "mode"}
		}
		return Decision{Behavior: BehaviorAsk, Reason: "host execution requires approval", Source: "host_request"}
	}
	// 4. Explicit Allow rules.
	for _, r := range policy.AllowRules {
		if r.Matches(tool, req.Subject) {
			return Decision{
				Behavior:    BehaviorAllow,
				Reason:      fmt.Sprintf("allowed by rule %q", r.String()),
				MatchedRule: r.String(),
				Source:      "allow_rule",
			}
		}
	}

	// 5. Mode-level policies.
	switch policy.Mode {
	case ModeBypassPermissions:
		return Decision{
			Behavior: BehaviorAllow,
			Reason:   "allowed by bypassPermissions mode",
			Source:   "mode",
		}
	case ModePlan:
		if readOnly {
			return Decision{
				Behavior: BehaviorAllow,
				Reason:   "read-only tool allowed in plan mode",
				Source:   "mode",
			}
		}
		// All other plan-time actions were blocked before evaluating rules.
		return Decision{Behavior: BehaviorAllow, Reason: "plan file write allowed in plan mode", Source: "mode"}
	}

	if readOnly {
		return Decision{
			Behavior: BehaviorAllow,
			Reason:   "read-only tool auto-allowed",
			Source:   "mode",
		}
	}

	if policy.Mode == ModeAcceptEdits && edit {
		return Decision{
			Behavior: BehaviorAllow,
			Reason:   "file edit auto-allowed in acceptEdits mode",
			Source:   "mode",
		}
	}

	// 6. Sandbox linkage: auto-allow sandboxed bash commands when enabled.
	if edit && req.Sandboxed && req.BuiltinEditPath != "" && policy.Mode == ModeDefault {
		return Decision{Behavior: BehaviorAllow, Reason: "workspace-confined edit", Source: "sandbox"}
	}
	if tool == "bash" && req.Sandboxed && policy.AutoAllowBashIfSandboxed {
		return Decision{
			Behavior: BehaviorAllow,
			Reason:   "sandboxed bash command auto-allowed",
			Source:   "sandbox",
		}
	}

	// 7. Default fallback.
	if policy.Mode == ModeDontAsk {
		return Decision{
			Behavior: BehaviorDeny,
			Reason:   fmt.Sprintf("dontAsk mode rejects unapproved tool %q", tool),
			Source:   "default",
		}
	}
	return Decision{
		Behavior: BehaviorAsk,
		Reason:   fmt.Sprintf("tool %q requires user approval", tool),
		Source:   "default",
	}
}

// ReadOnly is shared by policy evaluation and the execution-time plan gate.
func (r Request) ReadOnly() bool {
	if r.GuardedBuiltin || r.CustomImplementation {
		return r.GuardedBuiltin
	}
	_, ok := DefaultReadOnlyTools[strings.ToLower(strings.TrimSpace(r.ToolName))]
	return ok
}

func isEditTool(tool string) bool {
	_, ok := DefaultEditTools[tool]
	return ok
}

func isPlanFileMatch(subject, planFile string) bool {
	if strings.TrimSpace(subject) == "" || strings.TrimSpace(planFile) == "" {
		return false
	}
	return filepath.Clean(subject) == filepath.Clean(planFile)
}
