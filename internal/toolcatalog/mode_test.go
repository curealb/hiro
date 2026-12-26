package toolcatalog

import (
	"testing"

	"github.com/Pi-in-Go/PiG/coding/extension"
)

func TestToolSearchModes(t *testing.T) {
	t.Setenv("ENABLE_TOOL_SEARCH", "false")
	tools := []extension.ToolInfo{{Name: "task", Description: "list"}}
	for _, tc := range []struct {
		mode   string
		window int
		want   bool
	}{
		{"", 100, false}, {"true", 0, true}, {"false", 1, false},
		{"auto", 20, true}, {"auto", 21, false}, {"auto:1", 200, true},
		{"auto:0", 0, true}, {"auto:100", 1, false}, {"auto", 0, false},
	} {
		if !ValidMode(tc.mode) || Enabled(tc.mode, tc.window, tools) != tc.want {
			t.Errorf("%+v", tc)
		}
	}
	t.Setenv("ENABLE_TOOL_SEARCH", "")
	if !Enabled("", 0, tools) || Enabled("true", 20, nil) || ValidMode("auto:-1") || ValidMode("auto:101") || ValidMode("automatic") {
		t.Fatal("invalid mode or empty catalog")
	}
}
