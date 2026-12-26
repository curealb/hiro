package toolsearch

import (
	"slices"
	"strings"

	"github.com/Pi-in-Go/PiG/coding/extension"
	"github.com/Pi-in-Go/PiG/internal/jsstring"
)

// Search returns up to limit distinct tools from the caller's authorized candidates.
// It does not change exposure or activate tools. Explicit selection uses registry names
// in request order. A bare name (case insensitive) takes precedence over keyword search.
func Search(query string, candidates []extension.ToolInfo, limit int) []extension.ToolInfo {
	query = jsstring.Trim(query)
	if query == "" || limit <= 0 || len(candidates) == 0 {
		return nil
	}
	byName := make(map[string]extension.ToolInfo, len(candidates))
	names := make([]string, 0, len(candidates))
	for _, tool := range candidates {
		if _, seen := byName[tool.Name]; !seen && tool.Name != "" {
			byName[tool.Name] = tool
			names = append(names, tool.Name)
		}
	}
	var found []extension.ToolInfo
	add := func(name string) bool {
		if tool, ok := byName[name]; ok {
			found = append(found, tool)
			delete(byName, name)
		}
		return len(found) == limit
	}
	if prefix, list, ok := strings.Cut(query, ":"); ok && strings.EqualFold(prefix, "select") {
		for name := range strings.SplitSeq(list, ",") {
			if add(jsstring.Trim(name)) {
				break
			}
		}
		return found
	}
	for _, name := range names {
		if strings.EqualFold(name, query) {
			return []extension.ToolInfo{byName[name]}
		}
	}
	lower := strings.ToLower(query)
	if strings.HasPrefix(lower, "mcp__") && lower != "mcp__" {
		for _, name := range names {
			if strings.HasPrefix(strings.ToLower(name), lower) && add(name) {
				break
			}
		}
		if len(found) > 0 {
			return found
		}
	}

	var required []string
	for _, field := range strings.Fields(query) {
		if term, ok := strings.CutPrefix(field, "+"); ok && term != "" {
			required = append(required, strings.ToLower(term))
		}
	}
	docs := make([]Document, 0, len(names))
	for _, name := range names {
		tool := byName[name]
		doc := CreateDocument(tool, tool.Namespace)
		if len(required) == 0 || matchesRequired(doc, required) {
			docs = append(docs, doc)
		}
	}
	for _, match := range NewBm25Ranker().Rank(query, docs, limit) {
		if add(match.Name) {
			return found
		}
	}
	// A required substring can match a name without scoring a whole BM25
	// token (for example, +git in github). Keep those after ranked matches.
	if len(required) > 0 {
		for _, doc := range docs {
			if add(doc.Name) {
				break
			}
		}
	}
	return found
}

func matchesRequired(doc Document, required []string) bool {
	name := strings.ToLower(doc.Name)
	var metadata []string
	for _, term := range required {
		if strings.Contains(name, term) {
			continue
		}
		if metadata == nil {
			metadata = Tokenize(doc.Text + " " + doc.NamespaceText)
		}
		terms := Tokenize(term)
		if len(terms) == 0 || slices.ContainsFunc(terms, func(t string) bool { return !slices.Contains(metadata, t) }) {
			return false
		}
	}
	return true
}
