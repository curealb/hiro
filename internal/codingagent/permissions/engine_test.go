package permissions

import "testing"

func TestParseRuleAndMatches(t *testing.T) {
	r1, err := ParseRule("Bash(go test:*)")
	if err != nil {
		t.Fatalf("ParseRule: %v", err)
	}
	if !r1.Matches("bash", "go test ./...") || !r1.Matches("bash", "go test") {
		t.Fatalf("expected prefix rule %q to match go test", r1.String())
	}
	if r1.Matches("bash", "go testing") {
		t.Fatalf("prefix rule %q must respect word boundary", r1.String())
	}

	r2, err := ParseRule("edit(internal/**)")
	if err != nil {
		t.Fatalf("ParseRule: %v", err)
	}
	if !r2.Matches("edit", "internal/codingagent/permissions/engine.go") || r2.Matches("edit", "coding/session.go") {
		t.Fatalf("unexpected recursive glob behavior for %q", r2.String())
	}

	// Escaped parentheses inside pattern.
	r3, err := ParseRule(`bash(python -c "print\(1\)")`)
	if err != nil {
		t.Fatalf("ParseRule escaped parens: %v", err)
	}
	if !r3.Matches("bash", `python -c "print(1)"`) {
		t.Fatalf("expected escaped parens rule to match, got pattern=%q", r3.Pattern)
	}
}

func TestEnginePriorityAndSandboxAutoAllow(t *testing.T) {
	denyRules, _ := MustParseRules([]string{"bash(rm -rf:*)", "read(*.env)"})
	askRules, _ := MustParseRules([]string{"bash(git push:*)"})
	allowRules, _ := MustParseRules([]string{"bash(go test:*)"})

	engine := NewEngine(Policy{
		Mode:                     ModeDefault,
		AutoAllowBashIfSandboxed: true,
		DenyRules:                denyRules,
		AskRules:                 askRules,
		AllowRules:               allowRules,
	})

	// 1. Deny always wins, even on read-only tool or sandboxed bash.
	if dec := engine.Evaluate(Request{ToolName: "read", Subject: "config/.env"}); dec.Behavior != BehaviorDeny {
		t.Fatalf("expected deny on .env, got %+v", dec)
	}
	if dec := engine.Evaluate(Request{ToolName: "bash", Subject: "rm -rf /", Sandboxed: true}); dec.Behavior != BehaviorDeny {
		t.Fatalf("expected deny on rm -rf even when sandboxed, got %+v", dec)
	}

	// 2. Ask rule overrides sandbox auto-allow.
	if dec := engine.Evaluate(Request{ToolName: "bash", Subject: "git push origin main", Sandboxed: true}); dec.Behavior != BehaviorAsk {
		t.Fatalf("expected ask on git push, got %+v", dec)
	}

	// 3. Explicit allow rule allows unsandboxed command.
	if dec := engine.Evaluate(Request{ToolName: "bash", Subject: "go test ./...", Sandboxed: false}); dec.Behavior != BehaviorAllow || dec.Source != "allow_rule" {
		t.Fatalf("expected allow_rule on go test, got %+v", dec)
	}
	host := Request{ToolName: "bash", Subject: "go test ./...", HostReason: "download missing modules"}
	if dec := engine.Evaluate(host); dec.Behavior != BehaviorAsk {
		t.Fatalf("explicit host access inherited a grant: %+v", dec)
	}
	if dec := engine.Evaluate(Request{ToolName: "edit", BuiltinEditPath: "/repo/test.go", Sandboxed: true}); dec.Source != "sandbox" {
		t.Fatalf("confined edit was not auto-approved: %+v", dec)
	}

	// 4. Sandboxed bash auto-allowed via AutoAllowBashIfSandboxed; unsandboxed asks.
	if dec := engine.Evaluate(Request{ToolName: "bash", Subject: "make build", Sandboxed: true}); dec.Behavior != BehaviorAllow || dec.Source != "sandbox" {
		t.Fatalf("expected sandbox auto-allow, got %+v", dec)
	}
	if dec := engine.Evaluate(Request{ToolName: "bash", Subject: "make build", Sandboxed: false}); dec.Behavior != BehaviorAsk {
		t.Fatalf("expected ask for unsandboxed bash, got %+v", dec)
	}

	// 5. Mode transitions: acceptEdits, plan, dontAsk, bypassPermissions.
	if dec := engine.Evaluate(Request{ToolName: "edit", Subject: "a.go"}); dec.Behavior != BehaviorAsk {
		t.Fatalf("default mode should ask on edit, got %+v", dec)
	}
	engine.SetMode(ModeAcceptEdits)
	if dec := engine.Evaluate(Request{ToolName: "edit", Subject: "a.go"}); dec.Behavior != BehaviorAllow {
		t.Fatalf("acceptEdits should allow edit, got %+v", dec)
	}
	engine.SetMode(ModePlan)
	if dec := engine.Evaluate(Request{ToolName: "edit", Subject: "a.go"}); dec.Behavior != BehaviorDeny {
		t.Fatalf("plan mode should deny edit, got %+v", dec)
	}
	if dec := engine.Evaluate(Request{ToolName: "read", Subject: "a.go"}); dec.Behavior != BehaviorAllow {
		t.Fatalf("plan mode should allow read, got %+v", dec)
	}
	engine.SetMode(ModeDontAsk)
	if dec := engine.Evaluate(host); dec.Behavior != BehaviorDeny {
		t.Fatalf("host request in dontAsk: %+v", dec)
	}
	if dec := engine.Evaluate(Request{ToolName: "edit", Subject: "a.go"}); dec.Behavior != BehaviorDeny {
		t.Fatalf("dontAsk mode should deny unapproved edit, got %+v", dec)
	}
	engine.SetMode(ModeBypassPermissions)
	if dec := engine.Evaluate(Request{ToolName: "edit", Subject: "a.go"}); dec.Behavior != BehaviorAllow {
		t.Fatalf("bypassPermissions should allow edit, got %+v", dec)
	}
	if dec := engine.Evaluate(Request{ToolName: "bash", Subject: "rm -rf /"}); dec.Behavior != BehaviorDeny {
		t.Fatalf("deny rule must still win under bypassPermissions, got %+v", dec)
	}
}

func TestPlanModeConstrainsExistingRules(t *testing.T) {
	e := NewEngine(Policy{Mode: ModePlan, PlanFilePath: "/tmp/plan.md",
		AllowRules: []Rule{{ToolName: "write"}}, AskRules: []Rule{{ToolName: "bash"}}})
	for _, r := range []Request{{ToolName: "write", Subject: "file.go"}, {ToolName: "bash", Subject: "echo ok", Sandboxed: true}} {
		if d := e.Evaluate(r); d.Behavior != BehaviorDeny {
			t.Errorf("plan mode: %+v", d)
		}
	}
	if e.Evaluate(Request{ToolName: "write", Subject: "/tmp/plan.md"}).Behavior != BehaviorAllow {
		t.Fatal("plan file blocked")
	}
	e.SetMode(ModeDefault)
	if e.Evaluate(Request{ToolName: "write", Subject: "file.go"}).Behavior != BehaviorAllow {
		t.Fatal("lost session approval")
	}
}
