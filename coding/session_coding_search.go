package coding

import (
	"encoding/json"
	"slices"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/coding/extension"
	"github.com/Pi-in-Go/PiG/internal/mcpshared"
	"github.com/Pi-in-Go/PiG/internal/toolcatalog"
)

// codingSearch is model-only. It owns no execution permissions for a match.
// A child can use its own catalog without changing the parent's declarations.
type codingSearch struct{ agent.AgentTool }

func isCodingSearch(t agent.AgentTool) bool {
	_, ok := t.(*codingSearch)
	return ok
}

// Check before constructing the runner so children cannot restore a search
// entry the parent excluded. Each agent still uses its own window for auto.
func (r *sessionToolRegistry) allowsCodingSearch() bool {
	info := extension.ToolInfo{Name: toolcatalog.Name, SourceInfo: syntheticToolSource(toolcatalog.Name, "builtin")}
	if !r.filter.AllowsTool(info) || slices.Contains(r.defaultToolModifiers, "-tool_search") {
		return false
	}
	prev, ok := r.entry(toolcatalog.Name)
	return !ok || isCodingSearch(prev.tool) || prev.registration.SourceInfo.Path == "builtin:tool-search"
}

// Set only the exposure of hiro tools. Native tools, explicit MCP exposure
// choices and other extensions keep their own registration policies.
func (c *codingTools) installSearch(s *Session, r *sessionToolRegistry) *codingSearch {
	if c.match == nil || !r.allowsCodingSearch() {
		return nil
	}
	var candidates []extension.ToolInfo
	var names []string
	for _, e := range r.base {
		if !isManagedCodingTool(e.tool) || e.tool.Name() == "spawn_agent" || e.tool.Name() == "wait_agent" {
			continue
		}
		def := e.registration.Definition
		names = append(names, def.Name)
		candidates = append(candidates, extension.ToolInfo{Name: def.Name, Description: def.Description, Parameters: def.Parameters})
	}
	var window int
	if m := s.Model(); m != nil {
		window = m.Capabilities.ContextWindow
	}
	enabled := toolcatalog.Enabled(c.cfg.ToolSearch, window, candidates)
	if enabled == (c.search != nil) {
		return c.search
	}
	r.base = slices.DeleteFunc(slices.Clone(r.base), func(e sessionToolEntry) bool { return isCodingSearch(e.tool) })
	for i, e := range r.base {
		if isManagedCodingTool(e.tool) && slices.Contains(names, e.tool.Name()) {
			exposure := extension.ToolExposureDirect
			if enabled {
				exposure = extension.ToolExposureDeferred
			}
			r.base[i].registration.Definition.Exposure = exposure
		}
	}
	if !enabled {
		return nil
	}
	search := c.newSearch(s, names)
	def := builtinToolDefinition(search)
	def.Exposure = extension.ToolExposureModelOnly
	def.PromptSnippet = "Discover available tools and load their definitions before use"
	def.ReachesTools = func(json.RawMessage) extension.ToolReach { return extension.ToolReach{All: true} }
	r.base = append(r.base, sessionToolEntry{tool: search, registration: extension.RegisteredTool{Definition: def, SourceInfo: syntheticToolSource(toolcatalog.Name, "builtin")}})
	return search
}

// searchCatalogLocked reads the admitted registry on every loadout change.
// MCP servers can connect, disconnect or change exposure after startup.
func (s *Session) searchCatalogLocked() []extension.ToolInfo {
	hidden := s.loadout.hidden.Load()
	var all []extension.ToolInfo
	for _, e := range s.toolRegistry.entries {
		d := e.registration.Definition
		if d.Exposure != extension.ToolExposureDeferred && d.Exposure != extension.ToolExposureCodemode {
			continue
		}
		if hidden != nil {
			if _, skip := (*hidden)[d.Name]; skip {
				continue
			}
		}
		if !s.toolMayBeActiveLocked(d) || !mcpshared.IsMcpInputSchemaDeclarable(d.Parameters) {
			continue
		}
		info := scopeInfo(e)
		info.Description, info.Parameters = d.Description, d.Parameters
		all = append(all, info)
	}
	return all
}

// Bind a snapshot of the names, not the definitions, to this request. Keep
// it stable across searches to avoid invalidating an unchanged prompt prefix.
func (s *Session) bindCodingSearchLocked() agent.AgentTool {
	c := s.codingTools.Load()
	var names []string
	for _, t := range s.searchCatalogLocked() {
		names = append(names, t.Name)
	}
	return c.newSearch(s, names)
}

func (c *codingTools) newSearch(s *Session, names []string) *codingSearch {
	owner := s.ID()
	return &codingSearch{toolcatalog.New(names, func(query string, limit int) []string {
		return c.load(s, owner, query, limit)
	})}
}

// The read/merge/write must be one loadout operation, including calls made
// concurrently with extension refresh. An old tool handle cannot re-enable a
// revoked selection or mutate another session.
func (c *codingTools) load(s *Session, owner, query string, limit int) []string {
	s.loadout.applyMu.Lock()
	defer s.loadout.applyMu.Unlock()
	s.toolRegistryMu.Lock()
	defer s.toolRegistryMu.Unlock()
	entry, ok := s.toolRegistry.entry(toolcatalog.Name)
	active := s.ActiveToolNames()
	if c == nil || s.ID() != owner || s.codingTools.Load() != c || !ok || entry.tool != c.search || !slices.Contains(active, toolcatalog.Name) {
		return nil
	}
	names := toolcatalog.Select(c.match, query, s.searchCatalogLocked(), active, limit)
	next := slices.Clone(active)
	for _, name := range names {
		if !slices.Contains(next, name) {
			next = append(next, name)
		}
	}
	if len(next) != len(active) {
		s.setActiveToolsByName(next)
		active = s.ActiveToolNames()
	}
	hidden := s.HiddenDeclarationNames()
	return slices.DeleteFunc(names, func(n string) bool {
		return !slices.Contains(active, n) || slices.Contains(hidden, n)
	})
}

// Legacy PiG's MCP-only tool_search declares query and limit. Only the
// combined catalog includes max_results and tracks hiro discoveries.
func isCodingSearchSchema(t ai.ToolSchema) bool {
	if t.Name != toolcatalog.Name {
		return false
	}
	properties, _ := t.Parameters["properties"].(map[string]any)
	_, combined := properties["max_results"]
	return combined
}

// A legacy transcript declared every enabled tool. Its declarations are not
// evidence of discovery. A transcript that used search records the learned
// subset as ordinary tool deltas, even across compaction.
func (r *sessionToolRegistry) codingLoadout(active, learned []string) []string {
	var next []string
	for _, name := range active {
		if e, ok := r.entry(name); !ok || !isCodingEntry(e) {
			next = append(next, name)
		}
	}
	for _, e := range r.entries {
		if isCodingEntry(e) && (toolActivatesOnRegistration(e.registration.Definition) || slices.Contains(learned, e.tool.Name())) {
			next = append(next, e.tool.Name())
		}
	}
	// Turning off hiro search does not change the MCP server's exposure.
	// Its startup hook will not rerun when the user changes this setting.
	if e, ok := r.entry(toolcatalog.Name); ok && e.registration.SourceInfo.Path == "builtin:tool-search" && !slices.Contains(next, toolcatalog.Name) {
		for _, candidate := range r.entries {
			if candidate.registration.Definition.Exposure == extension.ToolExposureDeferred {
				next = append(next, toolcatalog.Name)
				break
			}
		}
	}
	return next
}

// Replacing a branch must also forget discoveries from extensions, including
// MCP. Leave direct tools under the host's control. Servers still connecting
// may register a previously discovered tool after this replay.
func (s *Session) restoreDiscoveriesLocked(active, restored []string) []string {
	s.pendingToolNames = nil
	s.restoredToolNames = restored
	active = slices.DeleteFunc(active, func(name string) bool {
		def, ok := s.toolDefinitionLocked(name)
		return ok && !toolIsDeclarable(def)
	})
	for _, name := range restored {
		def, ok := s.toolDefinitionLocked(name)
		if !ok {
			if s.toolRegistry.isAllowedTool(name) {
				s.addPendingTools([]string{name})
			}
			continue
		}
		if !toolIsDeclarable(def) && s.toolMayBeActiveLocked(def) {
			active = append(active, name)
		}
	}
	return active
}

// A model change can cross an auto threshold. Updating the registry in
// place preserves the runner, permission hooks and worker lifetimes.
func (s *Session) refreshCodingSearch(replaced bool) error {
	if s.codingTools.Load() == nil {
		return nil
	}
	s.loadout.applyMu.Lock()
	defer s.loadout.applyMu.Unlock()
	s.toolRegistryMu.Lock()
	defer s.toolRegistryMu.Unlock()
	c := s.codingTools.Load()
	if c == nil {
		return nil
	}
	r := s.toolRegistry
	search := c.installSearch(s, &r)
	if search != c.search {
		if err := r.refresh(s.currentRunner()); err != nil {
			return err
		}
		c.search = search
		s.toolRegistry = r
		s.tools = r.tools()
		s.refreshPartialArgToolsLocked()
	} else if !replaced || search == nil {
		// With direct declarations there is no discovery replay to rebind
		// handles. Refresh the active plan actions for the new session log.
		if replaced && slices.Contains(c.cfg.Tools, "enter_plan_mode") {
			s.setActiveToolsByName(s.ActiveToolNames())
		}
		return nil
	}
	active := s.ActiveToolNames()
	// The stock search extension has the same name. Only drop the one
	// supplied by this session when switching to direct declarations.
	if search == nil {
		active = slices.DeleteFunc(active, func(n string) bool { return n == toolcatalog.Name })
	}
	var learned []string
	if replaced {
		s.restoredCodingSearch = false
		if systems, err := replayedTranscript(s.Inner()); err == nil {
			for _, t := range ai.BorrowedCurrentTools(systems) {
				learned = append(learned, t.Name)
				s.restoredCodingSearch = s.restoredCodingSearch || isCodingSearchSchema(t)
			}
		}
		active = s.restoreDiscoveriesLocked(active, learned)
		if !s.restoredCodingSearch {
			learned = nil
		}
	}
	s.setActiveToolsByName(r.codingLoadout(active, learned))
	return nil
}
