// Package toolcatalog provides tool discovery for a session's authorized tools.
// The host supplies the matcher so embedded clients need not link a search index.
package toolcatalog

import (
	"slices"
	"strings"

	"github.com/Pi-in-Go/PiG/coding/extension"
)

// MatchFunc ranks a read-only snapshot without activating its tools.
type MatchFunc func(string, []extension.ToolInfo, int) []extension.ToolInfo

// Select matches only the given catalog. A direct request for an already active
// tool can confirm its availability, but active tools never crowd out keyword hits.
func Select(match MatchFunc, query string, all []extension.ToolInfo, active []string, limit int) []string {
	query = strings.TrimSpace(query)
	if match == nil || query == "" || limit <= 0 {
		return nil
	}
	prefix, _, colon := strings.Cut(query, ":")
	explicit := colon && strings.EqualFold(prefix, "select")
	allowed := make(map[string]bool, len(all))
	candidates := make([]extension.ToolInfo, 0, len(all))
	for _, tool := range all {
		name := tool.Name
		if name == "" || name == Name || allowed[name] {
			continue
		}
		if !explicit && !strings.EqualFold(name, query) && slices.Contains(active, name) {
			continue
		}
		allowed[name] = true
		candidates = append(candidates, tool)
	}
	if len(candidates) == 0 {
		return nil
	}
	var selected []string
	for _, tool := range match(query, candidates, limit) {
		if allowed[tool.Name] {
			selected = append(selected, tool.Name)
			delete(allowed, tool.Name)
			if len(selected) == limit {
				break
			}
		}
	}
	return selected
}
