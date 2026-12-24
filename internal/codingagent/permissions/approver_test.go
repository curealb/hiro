package permissions

import (
	"context"
	"testing"
)

func TestApproverSessionRulePersistenceAndFailClosed(t *testing.T) {
	engine := NewEngine(Policy{Mode: ModeDefault})

	// 1. No prompter -> fails closed with BehaviorDeny.
	noPrompt := NewApprover(engine, nil)
	dec, err := noPrompt.Authorize(context.Background(), Request{ToolName: "bash", Subject: "go test ./..."})
	if err != nil || dec.Behavior != BehaviorDeny || dec.Source != "prompt_unavailable" {
		t.Fatalf("expected fail-closed deny without prompter, got dec=%+v err=%v", dec, err)
	}

	// 2. AllowOnce permits one call without caching.
	var promptCalls int
	approver := NewApprover(engine, PrompterFunc(func(_ context.Context, req Request, _ Decision) (PromptResult, error) {
		promptCalls++
		if promptCalls == 1 {
			return PromptResult{Choice: ChoiceAllowOnce}, nil
		}
		if promptCalls == 2 {
			return PromptResult{Choice: ChoiceAllowSession}, nil
		}
		return PromptResult{Choice: ChoiceDeny, Reason: "blocked by user"}, nil
	}))

	dec, err = approver.Authorize(context.Background(), Request{ToolName: "bash", Subject: "go test ./agent"})
	if err != nil || dec.Behavior != BehaviorAllow || promptCalls != 1 {
		t.Fatalf("first call AllowOnce failed: dec=%+v err=%v calls=%d", dec, err, promptCalls)
	}

	// Second call prompts again -> ChoiceAllowSession adds "bash(go test:*)".
	dec, err = approver.Authorize(context.Background(), Request{ToolName: "bash", Subject: "go test ./coding"})
	if err != nil || dec.Behavior != BehaviorAllow || dec.MatchedRule != "bash(go test:*)" || promptCalls != 2 {
		t.Fatalf("second call AllowSession failed: dec=%+v err=%v calls=%d", dec, err, promptCalls)
	}

	// Third call matches cached session rule -> zero prompt!
	dec, err = approver.Authorize(context.Background(), Request{ToolName: "bash", Subject: "go test ./internal/..."})
	if err != nil || dec.Behavior != BehaviorAllow || dec.Source != "allow_rule" || promptCalls != 2 {
		t.Fatalf("third call should hit cached allow_rule without prompting: dec=%+v err=%v calls=%d", dec, err, promptCalls)
	}

	// Fourth call (different command) prompts and gets denied.
	dec, err = approver.Authorize(context.Background(), Request{ToolName: "bash", Subject: "rm foo.txt"})
	if err != nil || dec.Behavior != BehaviorDeny || dec.Reason != "blocked by user" || promptCalls != 3 {
		t.Fatalf("fourth call deny failed: dec=%+v err=%v calls=%d", dec, err, promptCalls)
	}
}
