//go:build !pig_strip_tool_search && !pig_strip_node_extensions

package cli

import (
	"path/filepath"
	"slices"
	"testing"
)

// Read the provider request after each mode has bound its extensions and
// selected a loadout. The terminal rebuilds its tools during initialization.
func TestCodingSearchCLI(t *testing.T) {
	if testing.Short() {
		t.Skip("builds hiro and launches a terminal")
	}
	t.Setenv("ENABLE_TOOL_SEARCH", "true")
	for _, tc := range []struct {
		mode  string
		api   string
		open  func(*testing.T) *scopeProvider
		flags []string
		want  []string
	}{
		{"print", "openai-completions", newScopeProvider, []string{"--tools", "read,task_list,tool_search"}, []string{"read", "tool_search"}},
		{"json", "anthropic-messages", newAnthropicScopeProvider, []string{"--tools", "read,task_list,tool_search", "--exclude-tools", "tool_search"}, []string{"read", "task_list"}},
		{"interactive", "openai-completions", newScopeProvider, []string{"--tools", "read,task_list,tool_search"}, []string{"read", "tool_search"}},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			provider := tc.open(t)
			home, dir := toolOrderFixture(t, provider, tc.api)
			flags := append([]string{"-e", filepath.Join(dir, "scoped.mjs")}, tc.flags...)
			names := firstRequestToolsIn(t, provider, home, dir, tc.mode, flags...)
			if !slices.Equal(names, tc.want) {
				t.Fatalf("got %v, want %v", names, tc.want)
			}
		})
	}
}
