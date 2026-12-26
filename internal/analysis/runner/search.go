package runner

import (
	"context"
	"encoding/json"
	"slices"
	"sync"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/coding/extension"
	"github.com/Pi-in-Go/PiG/internal/toolcatalog"
)

// installTools receives only the capabilities already granted to this agent.
// Each installation owns its loaded set, including siblings on the same team.
func (s *Session) installTools(a *agent.Agent, tools []agent.AgentTool) {
	a.SetPrepareNextTurnWithContext(nil)
	if s.search == nil {
		a.SetTools(tools)
		return
	}
	var initial []agent.AgentTool
	var names []string
	var catalog []extension.ToolInfo
	deferred := make(map[string]agent.AgentTool)
	for _, t := range tools {
		switch t.Name() {
		case "read", "grep", "find", "ls", "edit", "bash", "write", "spawn_agent", "wait_agent",
			"file_info", "binary_info", "hex_view", "strings_view", "log_view", "read_artifact", "save_report":
			initial = append(initial, t)
		default:
			schema := t.Schema()
			params, err := json.Marshal(schema.Parameters)
			if err != nil {
				initial = append(initial, t)
				continue
			}
			names = append(names, t.Name())
			catalog = append(catalog, extension.ToolInfo{Name: t.Name(), Description: schema.Description, Parameters: params})
			deferred[t.Name()] = t
		}
	}
	if !toolcatalog.Enabled(s.Config.ToolSearch, a.Model().Capabilities.ContextWindow, catalog) {
		a.SetTools(tools)
		return
	}

	var mu sync.Mutex
	var search agent.AgentTool
	search = toolcatalog.New(names, func(query string, limit int) []string {
		mu.Lock()
		defer mu.Unlock()
		current := a.Tools()
		if !slices.Contains(current, search) {
			return nil // A configuration change replaced this catalog.
		}
		active := make([]string, len(current))
		for i, t := range current {
			active[i] = t.Name()
		}
		found := toolcatalog.Select(s.search, query, catalog, active, limit)
		if s.coding != nil && s.coding.Enabled != nil {
			// A coding parent may have revoked a collaboration tool since launch.
			found = slices.DeleteFunc(found, func(name string) bool { return !s.coding.Enabled(name) })
		}
		for _, name := range found {
			if !slices.Contains(active, name) {
				current = append(current, deferred[name])
			}
		}
		if len(current) > len(active) {
			a.SetTools(current)
		}
		return found
	})
	a.SetTools(append(initial, search))
	// The loop snapshots its executable tools at the start of Send. Update
	// both declarations and dispatch on the next request, never mid-batch.
	a.SetPrepareNextTurnWithContext(func(_ context.Context, turn agent.PrepareNextTurnContext) (*agent.AgentLoopTurnUpdate, error) {
		next := a.Tools()
		if len(next) == len(turn.Context.Tools) {
			return nil, nil
		}
		turn.Context.Tools = next
		return &agent.AgentLoopTurnUpdate{Context: &turn.Context}, nil
	})
}
