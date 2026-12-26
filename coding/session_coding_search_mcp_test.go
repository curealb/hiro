//go:build !pig_strip_mcp && !pig_strip_codemode && !pig_strip_tool_search

package coding

import (
	"slices"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/coding/extension"
	"github.com/Pi-in-Go/PiG/internal/analysis"
)

func TestCodingSearchMCP(t *testing.T) {
	h := setupMCP(t, extension.McpExposureDeferred, nil, mcpSessionOptions{defaultTools: true,
		toolExposure: extension.NewOrderedExposures("fail", "hidden", "shot", "direct")})
	cfg := analysis.DefaultCodingConfig()
	cfg.ToolSearch = "true"
	configureSearch(t, h.session, cfg)
	desc := searchTool(t, h.session).Schema().Description
	if !strings.Contains(desc, "mcp__docs__search") || !strings.Contains(desc, "task_list") || strings.Contains(desc, "mcp__docs__fail") || strings.Contains(desc, "mcp__docs__shot") {
		t.Fatal(desc)
	}
	h.respond(
		mcpToolCalls(mcpToolCall{"tool_search", ai.JsonObject{"query": "select:mcp__docs__search,mcp__docs__fail,task_list", "max_results": 3}}),
		mcpToolCalls(mcpToolCall{"mcp__docs__search", ai.JsonObject{"query": "notes"}}),
		mcpDone(),
	)
	h.prompt(t, "look up notes")
	requireEqual(t, "result", mcpText(h.toolResult(t, "mcp__docs__search")), "notes guide\nnotes faq")
	names := h.declaredToolNames()
	if !slices.Contains(names, "mcp__docs__shot") || slices.Contains(names, "mcp__docs__fail") || !slices.Contains(names, "task_list") || slices.Contains(names, "task_get") {
		t.Fatal(names)
	}
	previous := h.session.Inner()
	if err := h.session.NewSession(""); err != nil {
		t.Fatal(err)
	}
	fresh := h.session.ActiveToolNames()
	if slices.Contains(fresh, "mcp__docs__search") || slices.Contains(fresh, "task_list") || !slices.Contains(fresh, "mcp__docs__shot") {
		t.Fatalf("new session has wrong MCP loadout: %v", fresh)
	}
	h.session.ReplaceInner(previous)
	restored := h.session.ActiveToolNames()
	if !slices.Contains(restored, "mcp__docs__search") || !slices.Contains(restored, "task_list") || slices.Contains(restored, "mcp__docs__fail") {
		t.Fatalf("lost discoveries on return: %v", restored)
	}
	cfg.ToolSearch = "false"
	configureSearch(t, h.session, cfg)
	if !slices.Contains(h.session.ActiveToolNames(), "tool_search") {
		t.Fatal("switching hiro to direct declarations disabled the MCP discovery entry")
	}
	h.respond(mcpDone())
	h.prompt(t, "record the direct tools alongside the legacy MCP search entry")
	cfg.ToolSearch = "true"
	configureSearch(t, h.session, cfg)
	if err := h.session.restoreToolsFromTranscript(); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(h.session.ActiveToolNames(), "task_get") || !slices.Contains(h.session.ActiveToolNames(), "mcp__docs__search") {
		t.Fatal("a PiG-only search entry must not promote every hiro tool")
	}
}
