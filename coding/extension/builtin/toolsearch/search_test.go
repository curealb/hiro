package toolsearch_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/Pi-in-Go/PiG/coding/extension"
	"github.com/Pi-in-Go/PiG/coding/extension/builtin/toolsearch"
)

func TestSearchDeferredTools(t *testing.T) {
	tools := []extension.ToolInfo{
		{Name: "mcp__mail__send", Description: "Send a message."},
		{Name: "mcp__slack__list", Description: "List channels."},
		{Name: "mcp__slack__send", Description: "Send a message."},
		{Name: "mcp__slack__send", Description: "Duplicate."},
		{Name: "mcp__github__send", Description: "Send a notification."},
		{Name: "activity", Description: "Track Slack messages."},
		{Name: "activity_log", Description: "Track Slackbot messages."},
	}
	for _, tc := range []struct {
		query string
		limit int
		want  []string
	}{
		{" Select:activity_log, missing, activity_log, activity,mcp__mail__send ", 2, []string{"activity_log", "activity"}},
		{"select:activity_", 5, nil},
		{"select:,,", 5, nil},
		{"select:activity", 0, nil},
		{" AcTivity ", 5, []string{"activity"}},
		{"MCP__SLACK", 5, []string{"mcp__slack__list", "mcp__slack__send"}},
		{"mcp__slack", 1, []string{"mcp__slack__list"}},
		{"+SLACK send", 1, []string{"mcp__slack__send"}},
		{"+slack +message send", 5, []string{"mcp__slack__send", "activity"}},
		{"+git", 5, []string{"mcp__github__send"}},
		{"+missing send", 5, nil},
		{"  ", 5, nil},
	} {
		t.Run(tc.query, func(t *testing.T) {
			found := toolsearch.Search(tc.query, tools, tc.limit)
			var got []string
			for _, tool := range found {
				got = append(got, tool.Name)
				if tool.Description == "" || tool.Description == "Duplicate." {
					t.Errorf("lost original metadata for %s", tool.Name)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestToolSearchExplicitSelectionPreservesExposureAndActivation(t *testing.T) {
	tools := []extension.ToolInfo{
		{Name: "read", Exposure: extension.ToolExposureDirect},
		{Name: "read_logs", Exposure: extension.ToolExposureDeferred},
		{Name: "read_logs_backup", Exposure: extension.ToolExposureDeferred},
		{Name: "read_code", Exposure: extension.ToolExposureCodemode},
		{Name: "read_bad", Exposure: extension.ToolExposureDeferred, Parameters: json.RawMessage(`{"properties":{"$bad":{}}}`)},
	}
	active := []string{"other"}
	const selection = `{"query":"select:read,read_bad,read_code,read_code,read_logs"}`
	for _, tc := range []struct {
		input string
		want  []string
	}{
		{selection, []string{"read_code", "read_logs"}},
		{selection, nil},
		{`{"query":" READ_LOGS "}`, nil},
	} {
		result, err := executeToolSearch(t, tools, &active, tc.input)
		if err != nil {
			t.Fatal(err)
		}
		got := result.Details.(toolsearch.Details).Loaded
		if !slices.Equal(got, tc.want) || !slices.Equal(active, []string{"other", "read_code", "read_logs"}) {
			t.Fatalf("%s loaded %q, want %q, active %q", tc.input, got, tc.want, active)
		}
	}
}

func TestToolSearchDoesNotReportRejectedActivation(t *testing.T) {
	ctx := extension.WithContext(t.Context(), extension.NewContext("", nil, func() error { return nil }, extension.ContextActions{
		GetAllTools: func() []extension.ToolInfo {
			return []extension.ToolInfo{{Name: "logs", Exposure: extension.ToolExposureDeferred}}
		},
		GetActiveTools: func() []string { return []string{"read"} },
		SetActiveTools: func([]string) {}, // the host refused the change
	}))
	result, err := toolsearch.Definition().Execute(ctx, "call", json.RawMessage(`{"query":"select:logs"}`), nil)
	if err != nil || result.Text() != "No matching tools found." || len(result.Details.(toolsearch.Details).Loaded) != 0 {
		t.Fatalf("rejected activation returned %+v, %v", result, err)
	}
}
