package toolcatalog_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/coding/extension"
	"github.com/Pi-in-Go/PiG/coding/extension/builtin/toolsearch"
	"github.com/Pi-in-Go/PiG/internal/toolcatalog"
)

func TestSelectScopesAndLimitsMatches(t *testing.T) {
	all := []extension.ToolInfo{{Name: "log_view"}, {Name: "log_read"}, {Name: "log_read"}, {Name: "log_export"}}
	active := []string{"log_view", "outside"}
	for _, tc := range []struct {
		query string
		want  []string
	}{
		{"LOG_VIEW", []string{"log_view"}},
		{" Select:log_read,log_view,log_read,outside ", []string{"log_read", "log_view"}},
		{"+log", []string{"log_read", "log_export"}},
		{"select:outside", nil},
	} {
		if got := toolcatalog.Select(toolsearch.Search, tc.query, all, active, 5); !slices.Equal(got, tc.want) {
			t.Errorf("%q matched %q, want %q", tc.query, got, tc.want)
		}
	}
	untrusted := func(_ string, tools []extension.ToolInfo, _ int) []extension.ToolInfo {
		tools[0].Name = "outside"
		return []extension.ToolInfo{{Name: "outside"}, {Name: "log_view"}, {Name: "log_read"}, {Name: "log_read"}, {Name: "log_export"}}
	}
	got := toolcatalog.Select(untrusted, "log", all, active, 1)
	if !slices.Equal(got, []string{"log_read"}) || all[1].Name != "log_read" {
		t.Fatalf("invalid result or changed catalog: %q, %+v", got, all)
	}
	if got := toolcatalog.Select(nil, "log", all, active, 5); len(got) != 0 {
		t.Fatalf("matched %q without a matcher", got)
	}
}

func TestSearchToolReportsOnlyConfirmedNames(t *testing.T) {
	names := []string{"zeta", "alpha", "zeta", toolcatalog.Name, ""}
	var query string
	var limit int
	tool := toolcatalog.New(names, func(q string, n int) []string {
		query, limit = q, n
		if q == "select:alpha,zeta" {
			return []string{"zeta"}
		}
		return nil
	})
	schema := tool.Schema()
	if schema.Name != "tool_search" || !strings.HasSuffix(schema.Description, "alpha, zeta") ||
		strings.Count(schema.Description, "zeta") != 1 || names[0] != "zeta" || tool.ExecutionMode() != agent.ToolModeSequential {
		t.Fatalf("unexpected catalog %v, schema %+v", names, schema)
	}
	for _, tc := range []struct {
		input string
		want  int
	}{
		{`{"query":" select:alpha,zeta "}`, 5},
		{`{"query":"select:alpha,zeta","max_results":2}`, 2},
		{`{"query":"select:alpha,zeta","limit":3}`, 3},
		{`{"query":"select:alpha,zeta","limit":2,"max_results":2}`, 2},
	} {
		args, err := ai.ValidateToolArgumentsSchema(schema.Name, schema.Parameters, json.RawMessage(tc.input))
		if err != nil {
			t.Fatal(err)
		}
		got, err := tool.Execute(t.Context(), "call", args, nil)
		if err != nil || query != "select:alpha,zeta" || limit != tc.want {
			t.Fatalf("%s: query %q, limit %d, err %v", tc.input, query, limit, err)
		}
		if loaded := got.Details.(map[string]any)["loaded"].([]string); !slices.Equal(loaded, []string{"zeta"}) ||
			!strings.Contains(got.Text(), "zeta") || strings.Contains(got.Text(), "alpha") {
			t.Fatalf("unexpected result %+v", got)
		}
	}
	got, err := tool.Execute(t.Context(), "call", json.RawMessage(`{"query":"select:alpha"}`), nil)
	details, _ := json.Marshal(got.Details)
	if err != nil || string(details) != `{"loaded":[]}` || !strings.Contains(got.Text(), "No matching") {
		t.Fatalf("empty search %+v, err %v", got, err)
	}
}

func TestSearchToolRejectsInvalidOrCancelledRequestsBeforeLoad(t *testing.T) {
	tool := toolcatalog.New([]string{"read"}, func(string, int) []string {
		t.Fatal("unexpected activation")
		return nil
	})
	for _, raw := range []string{
		`{}`, `{"query":"  "}`, `{"query":1}`, `{"query":"a","query":"b"}`, `{"query":"a","extra":1}`,
		`{"query":"a","max_results":0}`, `{"query":"a","limit":-1}`, `{"query":"a","limit":0.5}`,
		`{"query":"a","limit":null}`, `{"query":"a","max_results":1,"limit":2}`,
	} {
		if _, err := tool.Execute(t.Context(), "call", json.RawMessage(raw), nil); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := tool.Execute(ctx, "call", json.RawMessage(`{"query":"read"}`), nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled call returned %v", err)
	}
}
