package toolcatalog

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"math"
	"slices"
	"strings"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
)

// Name is the model-facing tool name.
const Name = "tool_search"

const defaultLimit = 5

type searchTool struct {
	description string
	load        func(string, int) []string
}

// New advertises names only. The owning session rechecks its current catalog,
// activates the selected tools and returns only names actually available.
func New(names []string, load func(query string, limit int) []string) agent.AgentTool {
	names = slices.Clone(names)
	slices.Sort(names)
	names = slices.DeleteFunc(slices.Compact(names), func(n string) bool { return n == "" || n == Name })
	return &searchTool{
		description: "Load deferred tools before calling them. Use select:name1,name2 for exact names, a bare tool name, an mcp__server prefix, keywords, or +required keywords. Choose from " + strings.Join(names, ", "),
		load:        load,
	}
}

func (*searchTool) Name() string                           { return Name }
func (*searchTool) Label() string                          { return Name }
func (*searchTool) ExecutionMode() agent.ToolExecutionMode { return agent.ToolModeSequential }
func (t *searchTool) Schema() ai.ToolSchema {
	return ai.ToolSchema{Name: Name, Description: t.description, Parameters: map[string]any{
		"type": "object", "required": []string{"query"}, "additionalProperties": false,
		"properties": map[string]any{
			"query":       map[string]any{"type": "string", "minLength": 1},
			"max_results": map[string]any{"type": "integer", "minimum": 1, "description": "Maximum results (default 5)."},
			"limit":       map[string]any{"type": "integer", "minimum": 1, "description": "Alias for max_results."},
		},
	}}
}

func parseInput(raw json.RawMessage) (string, int, error) {
	var input struct {
		Query      string          `json:"query"`
		MaxResults json.RawMessage `json:"max_results"`
		Limit      json.RawMessage `json:"limit"`
	}
	if err := jsonv2.Unmarshal(raw, &input, jsonv2.RejectUnknownMembers(true)); err != nil {
		return "", 0, err
	}
	query := strings.TrimSpace(input.Query)
	if query == "" {
		return "", 0, errors.New("query must not be empty")
	}
	var limit float64
	for _, value := range []json.RawMessage{input.MaxResults, input.Limit} {
		if len(value) == 0 {
			continue
		}
		var n float64
		if err := json.Unmarshal(value, &n); err != nil || n <= 0 || n != math.Trunc(n) {
			return "", 0, errors.New("max_results or limit must be a positive integer")
		}
		if limit != 0 && n != limit {
			return "", 0, errors.New("max_results and limit disagree")
		}
		limit = n
	}
	if limit == 0 {
		limit = defaultLimit
	}
	return query, int(min(limit, math.MaxInt32)), nil
}

func (t *searchTool) Execute(ctx context.Context, _ string, raw json.RawMessage, _ agent.ToolUpdateCallback) (agent.AgentToolResult, error) {
	query, limit, err := parseInput(raw)
	if err != nil {
		return agent.AgentToolResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return agent.AgentToolResult{}, err
	}
	if t.load == nil {
		return agent.AgentToolResult{}, errors.New("tool search is unavailable")
	}
	loaded := t.load(query, limit)
	text := "No matching tools found."
	if len(loaded) == 0 {
		loaded = []string{}
	} else {
		text = "You can now call " + strings.Join(loaded, ", ")
	}
	return agent.AgentToolResult{
		Content: []ai.ToolResultMessageContent{ai.TextContent{Text: text}},
		Details: map[string]any{"loaded": loaded},
	}, nil
}
