// Package analysis defines the settings for local, read-only analysis sessions.
package analysis

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/Pi-in-Go/PiG/internal/toolcatalog"
)

// Config contains user defaults for a new analysis session. Selecting the
// mode and sample directory is a session action, never a settings side effect.
type Config struct {
	Read       ReadConfig     `json:"read"`
	Sandbox    SandboxConfig  `json:"sandbox"`
	Results    ResultConfig   `json:"results"`
	Tools      []string       `json:"tools"`
	ToolSearch string         `json:"toolSearch"`
	Skills     SkillConfig    `json:"skills"`
	Agents     AgentConfig    `json:"agents"`
	External   ExternalConfig `json:"external"`
}

type AgentConfig struct {
	MaxAgents     int  `json:"maxAgents"`     // Concurrent agents, including nested work.
	MaxDepth      int  `json:"maxDepth"`      // The first layer below the main agent is 1.
	MaxTurns      int  `json:"maxTurns"`      // Model calls per assignment, 0 for unlimited.
	MaxTotalTurns int  `json:"maxTotalTurns"` // Shared across a parent prompt, 0 for unlimited.
	MaxRetained   int  `json:"maxRetained"`   // Includes idle agents, 0 for unlimited.
	AutoWake      bool `json:"autoWake"`
}

var agentMemory = sync.OnceValue(agentMemoryBytes)

// Environment values provide startup defaults only. A saved user setting
// or an explicit session selection takes precedence.
func defaultAgents(memory uint64) AgentConfig {
	concurrency := 32
	if memory > 4<<30 {
		concurrency = 64
	}
	return AgentConfig{
		MaxAgents: positiveEnv("CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS", concurrency),
		MaxDepth:  positiveEnv("CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH", 3),
		AutoWake:  true,
	}
}

func positiveEnv(name string, fallback int) int {
	if n, err := strconv.ParseUint(os.Getenv(name), 10, strconv.IntSize-1); err == nil && n > 0 {
		return int(n)
	}
	return fallback
}

type ReadConfig struct {
	DefaultLines int  `json:"defaultLines"`
	MaxLines     int  `json:"maxLines"`
	MaxBytes     int  `json:"maxBytes"`
	Deduplicate  bool `json:"deduplicate"`
}

// SandboxConfig exposes resource limits only. Filesystem and network
// isolation are fixed properties of analysis mode.
type SandboxConfig struct {
	TimeoutSeconds int `json:"timeoutSeconds"`
	MaxMemoryMiB   int `json:"maxMemoryMiB"`
	MaxConcurrency int `json:"maxConcurrency"`
	TempSpaceMiB   int `json:"tempSpaceMiB"`
}

type ResultConfig struct {
	InlineTokenBudget int `json:"inlineTokenBudget"`
	BatchTokenBudget  int `json:"batchTokenBudget"`
	MaxArtifactMiB    int `json:"maxArtifactMiB"`
	SessionStorageMiB int `json:"sessionStorageMiB"`
}

type SkillConfig struct {
	Sources            []string `json:"sources"`
	Enabled            []string `json:"enabled"`
	ImplicitInvocation bool     `json:"implicitInvocation"`
}

// ToolNames returns the full set from which analysis sessions may select.
func ToolNames() []string {
	return append(defaultTools(),
		"spawn_agent", "send_message", "read_mailbox", "task_create", "task_get", "task_list", "task_update", "followup_task", "list_agents", "wait_agent", "interrupt_agent", "close_agent",
		"exec_command", "write_stdin", "apply_patch",
		"list_mcp_resources", "list_mcp_resource_templates", "read_mcp_resource", "web_search",
	)
}

// Expensive delegation, background jobs, report revisions and connections
// to other services require explicit selection.
func defaultTools() []string {
	return []string{
		"read", "grep", "find", "ls",
		"file_info", "binary_info", "hex_view", "strings_view", "log_view",
		"read_artifact", "save_report", "view_image", "update_plan",
		"request_user_input", "load_skill",
		"read_many", "directory_tree", "compare_files", "search_files",
		"search_history", "cache_result", "compact_context",
	}
}

// DefaultConfig returns independent lists so a session can adjust its selection.
func DefaultConfig() Config {
	return Config{
		Read: ReadConfig{
			DefaultLines: 2000, MaxLines: 10000, MaxBytes: 256 << 10, Deduplicate: true,
		},
		Sandbox: SandboxConfig{
			TimeoutSeconds: 30, MaxMemoryMiB: 2048, MaxConcurrency: 4, TempSpaceMiB: 256,
		},
		Results: ResultConfig{
			InlineTokenBudget: 16000, BatchTokenBudget: 32000, MaxArtifactMiB: 32, SessionStorageMiB: 512,
		},
		Tools:    defaultTools(),
		Agents:   defaultAgents(agentMemory()),
		External: ExternalConfig{MCPServers: []MCPServer{}},
		Skills: SkillConfig{
			Sources: []string{"builtin"},
			Enabled: []string{
				"builtin:binary-overview", "builtin:elf-analysis", "builtin:pe-analysis",
				"builtin:decompiled-reader", "builtin:log-analysis", "builtin:binary-comparison",
				"builtin:code-scout", "builtin:analysis-report",
			},
		},
	}
}

// Validate checks a complete configuration before it is used or persisted.
func (c Config) Validate() error { return c.validate(ToolNames()) }

func (c Config) validate(tools []string) error {
	if !toolcatalog.ValidMode(c.ToolSearch) {
		return fmt.Errorf("toolSearch must be empty, true, false, auto or auto:0-100")
	}
	if c.Results.BatchTokenBudget < 1 {
		return fmt.Errorf("analysis.results.batchTokenBudget must be positive")
	}
	if c.Results.SessionStorageMiB < 1 {
		return fmt.Errorf("analysis.results.sessionStorageMiB must be positive")
	}
	if c.Agents.MaxAgents < 1 || c.Agents.MaxDepth < 1 {
		return fmt.Errorf("analysis.agents.maxAgents and maxDepth must be positive")
	}
	if c.Agents.MaxTurns < 0 || c.Agents.MaxTotalTurns < 0 {
		return fmt.Errorf("analysis.agents.maxTurns and maxTotalTurns must be nonnegative")
	}
	if c.Agents.MaxRetained != 0 && c.Agents.MaxRetained < c.Agents.MaxAgents {
		return fmt.Errorf("analysis.agents.maxRetained must be zero or at least maxAgents")
	}
	for _, limit := range []struct {
		field string
		value int
		max   int
	}{
		{"read.maxLines", c.Read.MaxLines, 10000},
		{"read.defaultLines", c.Read.DefaultLines, c.Read.MaxLines},
		{"read.maxBytes", c.Read.MaxBytes, 256 << 10},
		{"sandbox.timeoutSeconds", c.Sandbox.TimeoutSeconds, 120},
		{"sandbox.maxMemoryMiB", c.Sandbox.MaxMemoryMiB, 4096},
		{"sandbox.maxConcurrency", c.Sandbox.MaxConcurrency, 8},
		{"sandbox.tempSpaceMiB", c.Sandbox.TempSpaceMiB, 1024},
		{"results.inlineTokenBudget", c.Results.InlineTokenBudget, c.Results.BatchTokenBudget},
		{"results.maxArtifactMiB", c.Results.MaxArtifactMiB, min(64, c.Results.SessionStorageMiB)},
	} {
		if limit.value < 1 || limit.value > limit.max {
			return fmt.Errorf("analysis.%s must be between 1 and %d", limit.field, limit.max)
		}
	}
	if c.Skills.ImplicitInvocation {
		return fmt.Errorf("analysis.skills.implicitInvocation must be false")
	}
	for _, list := range []struct {
		field string
		items []string
	}{
		{"tools", c.Tools},
		{"skills.sources", c.Skills.Sources},
		{"skills.enabled", c.Skills.Enabled},
	} {
		if list.items == nil {
			return fmt.Errorf("analysis.%s must be an array", list.field)
		}
		seen := make(map[string]bool, len(list.items))
		for _, item := range list.items {
			if seen[item] {
				return fmt.Errorf("analysis.%s: duplicate entry %q", list.field, item)
			}
			seen[item] = true
		}
	}
	for _, name := range c.Tools {
		if !slices.Contains(tools, name) {
			return fmt.Errorf("analysis.tools: unsupported tool %q", name)
		}
	}
	if slices.Contains(c.Tools, "exec_command") != slices.Contains(c.Tools, "write_stdin") {
		return fmt.Errorf("exec_command and write_stdin must be enabled together")
	}
	if slices.Contains(c.Tools, "apply_patch") && !slices.Contains(c.Tools, "save_report") {
		return fmt.Errorf("apply_patch requires save_report")
	}
	if slices.Contains(c.Tools, "cache_result") && !slices.Contains(c.Tools, "read_artifact") {
		return fmt.Errorf("cache_result requires read_artifact")
	}
	if err := c.External.Validate(); err != nil {
		return err
	}
	for _, source := range c.Skills.Sources {
		switch source {
		case "builtin", "codex", "agents", "hiro", "project":
		default:
			return fmt.Errorf("analysis.skills.sources: unknown source %q", source)
		}
	}
	for _, id := range c.Skills.Enabled {
		source, name, ok := strings.Cut(id, ":")
		if !ok || !slices.Contains(c.Skills.Sources, source) || !validSkillDir(name) {
			return fmt.Errorf("analysis.skills.enabled: invalid or unavailable skill ID %q", id)
		}
	}
	return nil
}
