package subagent

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestNewRegistryHasBuiltIns(t *testing.T) {
	reg := NewRegistry()

	for _, name := range []string{"general-purpose", "explore", "plan"} {
		def, ok := reg.Get(name)
		if !ok {
			t.Fatalf("missing built-in agent %q", name)
		}
		if def.Source != SourceBuiltIn {
			t.Fatalf("agent %q source = %q, want %q", name, def.Source, SourceBuiltIn)
		}
		if def.Description == "" || def.SystemPrompt == "" {
			t.Fatalf("agent %q should have non-empty description and system prompt", name)
		}
	}

	explore, _ := reg.Get("explore")
	if !slices.Contains(explore.DisallowedTools, "edit") || !slices.Contains(explore.DisallowedTools, "write") {
		t.Fatalf("explore should disallow edit and write, got %v", explore.DisallowedTools)
	}
}

func TestParseAgentMarkdown(t *testing.T) {
	raw := `---
name: security-reviewer
description: Review diffs for security issues
tools: read, grep, find
disallowedTools:
  - bash
  - edit
maxTurns: 12
model: sonnet
background: true
---
You are a strict security reviewer.
Focus on injection and auth bugs.
`
	def, ok, err := ParseAgentMarkdown(raw, "/tmp/security-reviewer.md", SourceProject)
	if err != nil {
		t.Fatalf("ParseAgentMarkdown returned error: %v", err)
	}
	if !ok {
		t.Fatal("expected ok = true")
	}
	if def.Name != "security-reviewer" {
		t.Fatalf("Name = %q", def.Name)
	}
	if !slices.Equal(def.Tools, []string{"read", "grep", "find"}) {
		t.Fatalf("Tools = %v", def.Tools)
	}
	if !slices.Equal(def.DisallowedTools, []string{"bash", "edit"}) {
		t.Fatalf("DisallowedTools = %v", def.DisallowedTools)
	}
	if def.MaxTurns != 12 || def.Model != "sonnet" || !def.Background {
		t.Fatalf("unexpected fields: maxTurns=%d model=%q bg=%v", def.MaxTurns, def.Model, def.Background)
	}
	if def.SystemPrompt != "You are a strict security reviewer.\nFocus on injection and auth bugs." {
		t.Fatalf("SystemPrompt = %q", def.SystemPrompt)
	}
}

func TestParseAgentMarkdownWildcardAndSkip(t *testing.T) {
	// Missing name -> silently skipped
	_, ok, err := ParseAgentMarkdown("---\ndescription: notes only\n---\nhello", "notes.md", SourceUser)
	if err != nil || ok {
		t.Fatalf("expected silent skip, got ok=%v err=%v", ok, err)
	}

	// Wildcard tools -> normalized to nil
	def, ok, err := ParseAgentMarkdown("---\nname: helper\ndescription: all tools\ntools: \"*\"\n---\nbody", "helper.md", SourceUser)
	if err != nil || !ok {
		t.Fatalf("expected valid parse, got ok=%v err=%v", ok, err)
	}
	if def.Tools != nil {
		t.Fatalf("expected wildcard tools to normalize to nil, got %v", def.Tools)
	}

	// Present name but missing description -> error
	_, ok, err = ParseAgentMarkdown("---\nname: broken\n---\nbody", "broken.md", SourceUser)
	if err == nil || ok {
		t.Fatalf("expected error for missing description, got ok=%v err=%v", ok, err)
	}
}

func TestLoadRegistryPrecedence(t *testing.T) {
	root := t.TempDir()
	agentDir := filepath.Join(root, "agent")
	cwd := filepath.Join(root, "repo")

	userAgents := filepath.Join(agentDir, "agents")
	projectAgents := filepath.Join(cwd, ".hiro", "agents")
	if err := os.MkdirAll(userAgents, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(projectAgents, 0o755); err != nil {
		t.Fatal(err)
	}

	// User overrides built-in "explore" and adds "reviewer".
	if err := os.WriteFile(filepath.Join(userAgents, "explore.md"), []byte("---\nname: explore\ndescription: user explore\n---\nuser prompt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userAgents, "reviewer.md"), []byte("---\nname: reviewer\ndescription: user reviewer\n---\nreview\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Project overrides user's "explore" and includes one invalid file.
	if err := os.WriteFile(filepath.Join(projectAgents, "explore.md"), []byte("---\nname: explore\ndescription: project explore\n---\nproject prompt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectAgents, "bad.md"), []byte("---\nname: bad\n---\nmissing desc\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	reg, loadErrs := LoadRegistry(agentDir, cwd)
	if len(loadErrs) != 1 {
		t.Fatalf("expected 1 load error, got %d: %v", len(loadErrs), loadErrs)
	}

	explore, ok := reg.Get("explore")
	if !ok || explore.Source != SourceProject || explore.Description != "project explore" {
		t.Fatalf("expected project override for explore, got %+v", explore)
	}
	reviewer, ok := reg.Get("reviewer")
	if !ok || reviewer.Source != SourceUser {
		t.Fatalf("expected user reviewer, got %+v", reviewer)
	}
}
