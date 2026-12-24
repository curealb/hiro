package permissions

import (
	"fmt"
	"path/filepath"
	"strings"
)

// Rule matches tool invocations using Claude Code's "Tool" or "Tool(pattern)" syntax.
// Mirrors PermissionRuleValue in src/utils/permissions/permissionRuleParser.ts.
type Rule struct {
	ToolName string
	Pattern  string
}

// ParseRule parses a rule string such as "bash", "bash(go test:*)", or "edit(internal/**)".
// Escaped parentheses (\(, \)) inside the pattern are unescaped.
func ParseRule(raw string) (Rule, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return Rule{}, fmt.Errorf("permissions: empty rule")
	}

	openIdx := findFirstUnescaped(s, '(')
	if openIdx == -1 {
		return Rule{ToolName: strings.ToLower(s)}, nil
	}
	closeIdx := findLastUnescaped(s, ')')
	if closeIdx <= openIdx || closeIdx != len(s)-1 {
		return Rule{}, fmt.Errorf("permissions: malformed rule %q", raw)
	}

	toolName := strings.ToLower(strings.TrimSpace(s[:openIdx]))
	if toolName == "" {
		return Rule{}, fmt.Errorf("permissions: rule %q missing tool name", raw)
	}
	content := unescapeRuleContent(strings.TrimSpace(s[openIdx+1 : closeIdx]))
	return Rule{ToolName: toolName, Pattern: content}, nil
}

// MustParseRules parses a slice of rule strings, returning the first error encountered.
func MustParseRules(raws []string) ([]Rule, error) {
	out := make([]Rule, 0, len(raws))
	for _, raw := range raws {
		r, err := ParseRule(raw)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

// String renders r back into canonical "tool" or "tool(pattern)" form.
func (r Rule) String() string {
	if r.Pattern == "" {
		return r.ToolName
	}
	return fmt.Sprintf("%s(%s)", r.ToolName, escapeRuleContent(r.Pattern))
}

// Matches reports whether r applies to a call of toolName targeting subject
// (e.g. shell command for bash, file path for read/edit/write).
func (r Rule) Matches(toolName, subject string) bool {
	if !strings.EqualFold(r.ToolName, strings.TrimSpace(toolName)) {
		return false
	}
	pattern := strings.TrimSpace(r.Pattern)
	if pattern == "" || pattern == "*" {
		return true
	}

	sub := strings.TrimSpace(subject)
	if sub == "" {
		return false
	}

	// Prefix rule: "go test:*" matches "go test" or "go test ./..."
	if strings.HasSuffix(pattern, ":*") {
		prefix := strings.TrimSpace(strings.TrimSuffix(pattern, ":*"))
		if prefix == "" {
			return true
		}
		if sub == prefix {
			return true
		}
		if strings.HasPrefix(sub, prefix) {
			next := sub[len(prefix)]
			if next == ' ' || next == '\t' || next == '\n' || next == '/' {
				return true
			}
		}
		return false
	}

	// Recursive directory glob: "internal/**" matches "internal/a/b.go"
	if strings.HasSuffix(pattern, "/**") {
		dir := strings.TrimSuffix(pattern, "/**")
		cleanSub := filepath.ToSlash(filepath.Clean(sub))
		cleanDir := filepath.ToSlash(filepath.Clean(dir))
		return cleanSub == cleanDir || strings.HasPrefix(cleanSub, cleanDir+"/")
	}

	// Standard glob match (filepath.Match) on both full subject and base name.
	if strings.ContainsAny(pattern, "*?[") {
		slashSub := filepath.ToSlash(sub)
		slashPat := filepath.ToSlash(pattern)
		if ok, _ := filepath.Match(slashPat, slashSub); ok {
			return true
		}
		if !strings.Contains(slashPat, "/") {
			if ok, _ := filepath.Match(slashPat, filepath.Base(slashSub)); ok {
				return true
			}
		}
		return false
	}

	return sub == pattern
}

func escapeRuleContent(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `(`, `\(`)
	s = strings.ReplaceAll(s, `)`, `\)`)
	return s
}

func unescapeRuleContent(s string) string {
	s = strings.ReplaceAll(s, `\(`, `(`)
	s = strings.ReplaceAll(s, `\)`, `)`)
	s = strings.ReplaceAll(s, `\\`, `\`)
	return s
}

func findFirstUnescaped(s string, target byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' {
			i++
			continue
		}
		if s[i] == target {
			return i
		}
	}
	return -1
}

func findLastUnescaped(s string, target byte) int {
	last := -1
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' {
			i++
			continue
		}
		if s[i] == target {
			last = i
		}
	}
	return last
}
