package subagent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Source identifies where an agent definition was loaded from.
type Source string

const (
	SourceBuiltIn Source = "built-in"
	SourceUser    Source = "user"
	SourceProject Source = "project"
)

const (
	// DefaultAgentName is used when a caller omits subagent_type.
	DefaultAgentName = "general-purpose"
)

// Definition describes a specialized subagent role, its system prompt, tool
// boundaries, and execution limits.
// Mirrors Claude Code's AgentDefinition in src/tools/AgentTool/loadAgentsDir.ts.
type Definition struct {
	Name            string
	Description     string
	SystemPrompt    string
	Tools           []string // nil means all allowed tools; non-nil restricts to this allowlist
	DisallowedTools []string // tool names explicitly blocked for this agent
	MaxTurns        int      // 0 means use runner default
	Model           string   // "inherit" (default) or explicit model id/alias
	Background      bool     // default to background execution when supported
	Source          Source
	FilePath        string
}

// LoadError records a non-fatal parse error for an agent markdown file.
type LoadError struct {
	FilePath string
	Err      error
}

// BuiltInDefinitions returns the default built-in subagent roles.
// Mirrors Claude Code's general-purpose, Explore, and Plan built-in agents.
func BuiltInDefinitions() []Definition {
	return []Definition{
		{
			Name:        DefaultAgentName,
			Description: "General-purpose agent for researching complex questions, exploring code, and executing multi-step tasks.",
			SystemPrompt: strings.TrimSpace(`
You are a focused subagent executing a delegated task in an isolated context.
Work autonomously using the available tools, verify your findings against actual files,
and return a concise, concrete final answer for the parent agent.
`),
			Tools:    nil,
			MaxTurns: 50,
			Model:    "inherit",
			Source:   SourceBuiltIn,
		},
		{
			Name:        "explore",
			Description: "Fast read-only agent for exploring codebases, finding files, searching symbols, and answering architecture questions.",
			SystemPrompt: strings.TrimSpace(`
You are a read-only codebase exploration subagent.
Do not modify files. Search and read only what is needed, cite exact file paths and symbol names,
and return a clear, concise summary of your findings to the parent agent.
`),
			DisallowedTools: []string{"edit", "write", "subagent"},
			MaxTurns:        30,
			Model:           "inherit",
			Source:          SourceBuiltIn,
		},
		{
			Name:        "plan",
			Description: "Read-only architecture and planning agent for designing step-by-step implementation plans and identifying critical files.",
			SystemPrompt: strings.TrimSpace(`
You are a read-only planning subagent.
Inspect the codebase to understand existing conventions and constraints, then produce a concise,
actionable step-by-step plan listing the critical files to create or modify. Do not edit files.
`),
			DisallowedTools: []string{"edit", "write", "subagent"},
			MaxTurns:        30,
			Model:           "inherit",
			Source:          SourceBuiltIn,
		},
	}
}

// Registry stores subagent definitions keyed by name.
type Registry struct {
	defs map[string]Definition
}

// NewRegistry creates a registry preloaded with BuiltInDefinitions.
func NewRegistry() *Registry {
	r := &Registry{defs: make(map[string]Definition)}
	for _, def := range BuiltInDefinitions() {
		r.Register(def)
	}
	return r
}

// Register adds or overrides a definition by its trimmed Name.
func (r *Registry) Register(def Definition) {
	if r == nil {
		return
	}
	def.Name = strings.TrimSpace(def.Name)
	if def.Name == "" {
		return
	}
	if r.defs == nil {
		r.defs = make(map[string]Definition)
	}
	r.defs[def.Name] = def
}

// Get looks up a definition by exact name.
func (r *Registry) Get(name string) (Definition, bool) {
	if r == nil {
		return Definition{}, false
	}
	def, ok := r.defs[strings.TrimSpace(name)]
	return def, ok
}

// List returns all registered definitions sorted alphabetically by Name.
func (r *Registry) List() []Definition {
	if r == nil || len(r.defs) == 0 {
		return nil
	}
	out := make([]Definition, 0, len(r.defs))
	for _, def := range r.defs {
		out = append(out, def)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Name < out[j].Name
	})
	return out
}

// LoadRegistry builds a Registry by layering definitions in priority order:
// built-in < user (<agentDir>/agents/*.md) < project (<cwd>/.hiro/agents/*.md).
// Malformed markdown files with a `name` field are returned in loadErrors without
// aborting the rest of the load.
func LoadRegistry(agentDir, cwd string) (*Registry, []LoadError) {
	reg := NewRegistry()
	var errs []LoadError

	if strings.TrimSpace(agentDir) != "" {
		errs = append(errs, reg.loadDir(filepath.Join(agentDir, "agents"), SourceUser)...)
	}
	if strings.TrimSpace(cwd) != "" {
		errs = append(errs, reg.loadDir(filepath.Join(cwd, ".hiro", "agents"), SourceProject)...)
	}
	return reg, errs
}

func (r *Registry) loadDir(dir string, source Source) []LoadError {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return []LoadError{{FilePath: dir, Err: err}}
	}

	var errs []LoadError
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".md") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		raw, err := os.ReadFile(path)
		if err != nil {
			errs = append(errs, LoadError{FilePath: path, Err: err})
			continue
		}
		def, ok, err := ParseAgentMarkdown(string(raw), path, source)
		if err != nil {
			errs = append(errs, LoadError{FilePath: path, Err: err})
			continue
		}
		if !ok {
			continue
		}
		r.Register(def)
	}
	return errs
}

type agentFrontmatter struct {
	Name            string `yaml:"name"`
	Description     string `yaml:"description"`
	Tools           any    `yaml:"tools"`
	DisallowedTools any    `yaml:"disallowedTools"`
	MaxTurns        int    `yaml:"maxTurns"`
	Model           string `yaml:"model"`
	Background      bool   `yaml:"background"`
}

// ParseAgentMarkdown parses a Claude-style agent definition markdown file with
// YAML frontmatter. Files without frontmatter or without a `name` field are
// silently skipped (ok == false, err == nil).
func ParseAgentMarkdown(raw, filePath string, source Source) (Definition, bool, error) {
	fmRaw, body, hasFM := splitFrontmatter(raw)
	if !hasFM {
		return Definition{}, false, nil
	}

	var fm agentFrontmatter
	if err := yaml.Unmarshal([]byte(fmRaw), &fm); err != nil {
		return Definition{}, false, fmt.Errorf("parse agent frontmatter: %w", err)
	}

	name := strings.TrimSpace(fm.Name)
	if name == "" {
		return Definition{}, false, nil
	}
	desc := strings.TrimSpace(strings.ReplaceAll(fm.Description, `\n`, "\n"))
	if desc == "" {
		return Definition{}, false, fmt.Errorf("agent %q missing required description", name)
	}

	tools, err := parseToolList(fm.Tools, true)
	if err != nil {
		return Definition{}, false, fmt.Errorf("agent %q tools: %w", name, err)
	}
	disallowed, err := parseToolList(fm.DisallowedTools, false)
	if err != nil {
		return Definition{}, false, fmt.Errorf("agent %q disallowedTools: %w", name, err)
	}

	model := strings.TrimSpace(fm.Model)
	if model == "" {
		model = "inherit"
	}

	return Definition{
		Name:            name,
		Description:     desc,
		SystemPrompt:    strings.TrimSpace(body),
		Tools:           tools,
		DisallowedTools: disallowed,
		MaxTurns:        fm.MaxTurns,
		Model:           model,
		Background:      fm.Background,
		Source:          source,
		FilePath:        filePath,
	}, true, nil
}

func splitFrontmatter(raw string) (frontmatter, body string, ok bool) {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	if !strings.HasPrefix(normalized, "---\n") {
		return "", raw, false
	}
	rest := normalized[len("---\n"):]
	idx := strings.Index(rest, "\n---\n")
	if idx >= 0 {
		return rest[:idx], rest[idx+len("\n---\n"):], true
	}
	if strings.HasSuffix(rest, "\n---") {
		return rest[:len(rest)-len("\n---")], "", true
	}
	return "", raw, false
}

// parseToolList accepts nil, a comma-separated string, or a YAML list of strings.
// When allowWildcard is true, "*" normalizes to nil (all tools allowed).
func parseToolList(v any, allowWildcard bool) ([]string, error) {
	if v == nil {
		return nil, nil
	}
	var items []string
	switch x := v.(type) {
	case string:
		for _, part := range strings.Split(x, ",") {
			if p := strings.TrimSpace(part); p != "" {
				items = append(items, p)
			}
		}
	case []any:
		for _, elem := range x {
			s, ok := elem.(string)
			if !ok {
				return nil, fmt.Errorf("expected string entry, got %T", elem)
			}
			if p := strings.TrimSpace(s); p != "" {
				items = append(items, p)
			}
		}
	default:
		return nil, fmt.Errorf("expected string or list, got %T", v)
	}

	if allowWildcard {
		for _, item := range items {
			if item == "*" {
				return nil, nil
			}
		}
	}
	if len(items) == 0 {
		return []string{}, nil
	}
	return items, nil
}
