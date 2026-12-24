package permissions

import (
	"context"
	"fmt"
	"strings"
)

// ApprovalChoice is the user/caller response to an interactive permission prompt.
type ApprovalChoice string

const (
	ChoiceAllowOnce    ApprovalChoice = "allow_once"
	ChoiceAllowSession ApprovalChoice = "allow_session"
	ChoiceDeny         ApprovalChoice = "deny"
)

// PromptResult is returned by a Prompter when Engine.Evaluate produces BehaviorAsk.
type PromptResult struct {
	Choice      ApprovalChoice
	Reason      string
	SessionRule *Rule // optional override for ChoiceAllowSession; nil uses SuggestRule(req)
}

// Prompter asks a user or host UI to approve or reject a tool invocation.
type Prompter interface {
	Prompt(ctx context.Context, req Request, decision Decision) (PromptResult, error)
}

// PrompterFunc adapts a plain function to Prompter.
type PrompterFunc func(ctx context.Context, req Request, decision Decision) (PromptResult, error)

func (f PrompterFunc) Prompt(ctx context.Context, req Request, decision Decision) (PromptResult, error) {
	return f(ctx, req, decision)
}

// SuggestRule derives a sensible default session allow rule for req when the
// user selects ChoiceAllowSession without supplying an explicit rule.
func SuggestRule(req Request) Rule {
	tool := strings.ToLower(strings.TrimSpace(req.ToolName))
	subject := strings.TrimSpace(req.Subject)
	if subject == "" {
		return Rule{ToolName: tool}
	}

	if tool == "bash" {
		fields := strings.Fields(subject)
		switch {
		case len(fields) >= 2 && !strings.HasPrefix(fields[1], "-"):
			// e.g. "go test ./..." -> "go test:*"
			return Rule{ToolName: tool, Pattern: fields[0] + " " + fields[1] + ":*"}
		case len(fields) >= 1:
			return Rule{ToolName: tool, Pattern: fields[0] + ":*"}
		}
	}

	return Rule{ToolName: tool, Pattern: subject}
}

// Approver combines a rule Engine with an optional interactive Prompter and
// persists session-scoped approvals back into Engine.AllowRules.
type Approver struct {
	Engine   *Engine
	Prompter Prompter
}

// NewApprover creates an Approver backed by engine and prompter.
func NewApprover(engine *Engine, prompter Prompter) *Approver {
	return &Approver{
		Engine:   engine,
		Prompter: prompter,
	}
}

// Authorize evaluates req and, when BehaviorAsk is returned, consults Prompter.
// Missing prompter or prompt errors fail closed with BehaviorDeny.
func (a *Approver) Authorize(ctx context.Context, req Request) (Decision, error) {
	if a == nil || a.Engine == nil {
		return Decision{Behavior: BehaviorAllow, Reason: "no permission engine configured", Source: "default"}, nil
	}

	dec := a.Engine.Evaluate(req)
	if dec.Behavior != BehaviorAsk {
		return dec, nil
	}

	if a.Prompter == nil {
		return Decision{
			Behavior:    BehaviorDeny,
			Reason:      fmt.Sprintf("approval required for %q but no prompter is configured", req.ToolName),
			MatchedRule: dec.MatchedRule,
			Source:      "prompt_unavailable",
		}, nil
	}

	res, err := a.Prompter.Prompt(ctx, req, dec)
	if err != nil {
		return Decision{
			Behavior:    BehaviorDeny,
			Reason:      fmt.Sprintf("approval prompt failed: %v", err),
			MatchedRule: dec.MatchedRule,
			Source:      "prompt_error",
		}, err
	}

	switch res.Choice {
	case ChoiceAllowOnce:
		return Decision{
			Behavior: BehaviorAllow,
			Reason:   "approved once by user",
			Source:   "prompt_once",
		}, nil
	case ChoiceAllowSession:
		rule := SuggestRule(req)
		if res.SessionRule != nil {
			rule = *res.SessionRule
		}
		a.Engine.AddAllowRule(rule)
		return Decision{
			Behavior:    BehaviorAllow,
			Reason:      fmt.Sprintf("approved for session (added rule %q)", rule.String()),
			MatchedRule: rule.String(),
			Source:      "prompt_session",
		}, nil
	default:
		reason := strings.TrimSpace(res.Reason)
		if reason == "" {
			reason = fmt.Sprintf("user denied tool %q", req.ToolName)
		}
		return Decision{
			Behavior:    BehaviorDeny,
			Reason:      reason,
			MatchedRule: dec.MatchedRule,
			Source:      "prompt_deny",
		}, nil
	}
}
