package analysis

import (
	"fmt"
	"slices"
	"strings"
)

// CodingConfig is independent of the defaults for read-only sample sessions.
// The four overlapping file tools stay under the native coding tool registry.
type CodingConfig struct {
	Config
	AgentTools []string `json:"agentTools"`
	AgentModel string   `json:"agentModel"`
}

func CodingToolNames() []string {
	return slices.DeleteFunc(append(ToolNames(), "enter_plan_mode", "exit_plan_mode"), func(name string) bool {
		switch name {
		case "read", "grep", "find", "ls":
			return true
		}
		return false
	})
}

func ChildToolNames() []string {
	return []string{"read", "grep", "find", "ls", "edit", "write", "bash"}
}

func DefaultCodingConfig() CodingConfig {
	cfg := DefaultConfig()
	cfg.Tools = []string{
		"spawn_agent", "send_message", "read_mailbox", "task_create", "task_get", "task_list", "task_update", "followup_task", "list_agents", "wait_agent", "interrupt_agent", "close_agent",
		"update_plan", "request_user_input", "load_skill", "enter_plan_mode", "exit_plan_mode",
	}
	return CodingConfig{Config: cfg, AgentTools: []string{"read", "grep", "find", "ls"}}
}

func (c CodingConfig) Validate() error {
	if err := c.Config.validate(CodingToolNames()); err != nil {
		return err
	}
	if slices.Contains(c.Tools, "enter_plan_mode") != slices.Contains(c.Tools, "exit_plan_mode") {
		return fmt.Errorf("enter_plan_mode and exit_plan_mode must be enabled together")
	}
	if c.AgentModel != "" {
		provider, id, ok := strings.Cut(c.AgentModel, "/")
		if !ok || provider == "" || id == "" || strings.ContainsAny(c.AgentModel, " \t\r\n") {
			return fmt.Errorf("codingTools.agentModel: expected provider/id")
		}
	}
	if c.AgentTools == nil {
		return fmt.Errorf("codingTools.agentTools must be an array")
	}
	for i, name := range c.AgentTools {
		if !slices.Contains(ChildToolNames(), name) || slices.Contains(c.AgentTools[:i], name) {
			return fmt.Errorf("codingTools.agentTools: invalid or duplicate tool %q", name)
		}
	}
	return nil
}

func (c CodingConfig) Clone() CodingConfig {
	c.Tools = slices.Clone(c.Tools)
	c.AgentTools = slices.Clone(c.AgentTools)
	c.Skills.Sources = slices.Clone(c.Skills.Sources)
	c.Skills.Enabled = slices.Clone(c.Skills.Enabled)
	c.External.MCPServers = slices.Clone(c.External.MCPServers)
	return c
}
