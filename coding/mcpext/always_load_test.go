package mcpext_test

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/Pi-in-Go/PiG/coding/extension"
	"github.com/Pi-in-Go/PiG/coding/mcpext"
)

func TestMCPAlwaysLoad(t *testing.T) {
	list := func() []map[string]any {
		var tools []map[string]any
		for _, name := range []string{"eager", "hidden", "deferred", "pinned", "invalid", "off", "text", "other"} {
			meta := map[string]any{"anthropic/alwaysLoad": true}
			properties := map[string]any{}
			switch name {
			case "invalid":
				properties["bad name"] = map[string]any{"type": "string"}
			case "off":
				meta["anthropic/alwaysLoad"] = false
			case "text":
				meta["anthropic/alwaysLoad"] = "true"
			case "other":
				meta = map[string]any{"anthropic/alwaysload": true}
			}
			tools = append(tools, map[string]any{
				"name": name, "_meta": meta, "description": name,
				"inputSchema": map[string]any{"type": "object", "properties": properties},
			})
		}
		return tools
	}
	t.Run("registration and manager use the same fallback", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "mcp.json")
		overrides := extension.NewOrderedExposures("hidden", "hidden", "deferred", "deferred", "pin*", "codemode")
		if _, err := mcpext.AddMcpServerConfig(path, "docs", extension.McpServerConfig{URL: "http://unused.invalid", ToolExposure: overrides}); err != nil {
			t.Fatal(err)
		}
		load := func() extension.McpServerConfig {
			cfg := mcpext.LoadMcpConfig(mcpext.LoadOptions{AgentDir: dir})
			if len(cfg.Servers) != 1 || len(cfg.Errors) > 0 {
				t.Fatalf("config = %+v", cfg)
			}
			return cfg.Servers[0].Config
		}
		config := load()
		h := setupSession(t, config.Exposure, list, setupOptions{toolExposure: config.ToolExposure, configPath: path})
		h.start()
		for _, tool := range list() {
			name := tool["name"].(string)
			want := extension.ToolExposureDeferred
			switch name {
			case "eager":
				want = extension.ToolExposureDirect
			case "hidden":
				want = extension.ToolExposureHidden
			case "invalid":
				want = extension.ToolExposureCodemode
			}
			def, ok := h.host.tool("mcp__docs__" + name)
			if !ok || def.Exposure != want || slices.Contains(h.host.GetActiveTools(), def.Name) != (want == extension.ToolExposureDirect) {
				t.Errorf("%s exposure = %q, want %q, active %v", name, def.Exposure, want, h.host.GetActiveTools())
			}
		}
		ui := &scriptedUI{answers: []string{"docs", "tools", "", "exposure", "codemode", "", ""}}
		if err := h.ext.Manage(t.Context(), ui, h.ctx); err != nil {
			t.Fatal(err)
		}
		items := itemsOf(ui.menus[2])
		if !slices.Contains(items, "eager|eager|[direct] eager") || !slices.Contains(items, "invalid|invalid|invalid") {
			t.Errorf("manager items = %v", items)
		}
		if load().Exposure != extension.McpExposureCodemode || slices.Contains(h.host.GetActiveTools(), "mcp__docs__eager") {
			t.Fatal("saving codemode did not pin the implicit default both on disk and in the current session")
		}
		if calls := h.calls.all(); len(calls) != 0 {
			t.Fatalf("discovery executed tools: %v", calls)
		}
	})
	for _, exposure := range []extension.McpExposure{extension.McpExposureHidden, extension.McpExposureDeferred, extension.McpExposureCodemode} {
		t.Run(string(exposure), func(t *testing.T) {
			h := setupSession(t, exposure, list, setupOptions{})
			h.start()
			def, ok := h.host.tool("mcp__docs__eager")
			if !ok || def.Exposure != mcpext.ToToolExposure(exposure) || slices.Contains(h.host.GetActiveTools(), def.Name) {
				t.Fatalf("metadata overrode %q: registered %v exposure %q", exposure, ok, def.Exposure)
			}
		})
	}
}
