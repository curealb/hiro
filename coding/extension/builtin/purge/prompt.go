// Package purge implements the strict prompt mode from ZiChuanLan/pi-purge.
// https://github.com/ZiChuanLan/pi-purge (v0.3.0)
package purge

import (
	"regexp"
	"strings"
)

const modeStrict = "strict"

var (
	cwdPlaceholder = regexp.MustCompile(`[ \t]*\{\{cwd\}\}[ \t]*`)
	trailingSpace  = regexp.MustCompile("[ \t]+\n")
)

// strictPrompt takes no host text. Only the configured instructions and the
// working directory enter the replacement sent to the provider.
func strictPrompt(body, cwd string) string {
	if cwd == "" {
		if !strings.Contains(body, "{{cwd}}") {
			return body
		}
		return trailingSpace.ReplaceAllString(cwdPlaceholder.ReplaceAllString(body, " "), "\n")
	}
	cwd = strings.ReplaceAll(cwd, `\`, "/")
	return strings.ReplaceAll(body, "{{cwd}}", cwd) + "\n\nCurrent working directory: " + cwd
}
