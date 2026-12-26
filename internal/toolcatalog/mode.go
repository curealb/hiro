package toolcatalog

import (
	"os"
	"strconv"
	"strings"

	"github.com/Pi-in-Go/PiG/coding/extension"
)

// The empty setting inherits ENABLE_TOOL_SEARCH. Explicit user and session
// settings win, so Web overrides do not require restarting the host.
func threshold(mode string) (int, bool) {
	switch mode {
	case "", "true":
		return 0, true
	case "false":
		return 100, true
	case "auto":
		return 10, true
	}
	value, ok := strings.CutPrefix(mode, "auto:")
	n, err := strconv.Atoi(value)
	return n, ok && err == nil && n >= 0 && n <= 100
}

func ValidMode(mode string) bool {
	_, valid := threshold(mode)
	return valid
}

// Enabled estimates the cost of just the deferrable definitions. Use the
// same local approximation for every provider, without sending tool metadata
// to a token counting service. A missing window cannot justify auto mode.
func Enabled(mode string, window int, tools []extension.ToolInfo) bool {
	if len(tools) == 0 {
		return false
	}
	if mode == "" {
		mode = strings.ToLower(strings.TrimSpace(os.Getenv("ENABLE_TOOL_SEARCH")))
		switch mode {
		case "1", "yes", "on":
			mode = "true"
		case "0", "no", "off":
			mode = "false"
		}
	}
	percent, valid := threshold(mode)
	if !valid || percent == 0 {
		return true
	}
	if percent == 100 || window <= 0 {
		return false
	}
	var size int64
	for _, t := range tools {
		size += int64(len(t.Name) + len(t.Description) + len(t.Parameters))
	}
	return size*100 >= int64(window)*4*int64(percent)
}
