package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/coding/extension"
)

// The auth help names Hiro's command (D2), where Pi's printAuthCommandHelp names `pi`.
func TestAuthHelpNamesPig(t *testing.T) {
	for line := range strings.SplitSeq(authCommandHelp, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "pi ") {
			t.Errorf("auth help names pi: %q", line)
		}
	}
	if !strings.Contains(authCommandHelp, "  hiro auth print-api-key ") {
		t.Errorf("auth help lacks `hiro auth print-api-key`:\n%s", authCommandHelp)
	}
}

// `hiro extension --help` lists every flag `hiro extension init` accepts, --login included.
func TestExtensionHelpListsInitLogin(t *testing.T) {
	for _, flag := range []string{"--name", "--lang", "--login", "--isolated", "--force", "--json"} {
		if !strings.Contains(extensionCommandHelp, " ["+flag) {
			t.Errorf("extension help lacks %s:\n%s", flag, extensionCommandHelp)
		}
	}
}

// `hiro --help` lists Hiro's working top-level commands.
func TestHelpListsPigCommands(t *testing.T) {
	var out bytes.Buffer
	printHelp(&out, false)
	for _, cmd := range []string{"hiro web ", "hiro login ", "hiro logout ", "hiro reload ", "hiro package ", "hiro extension upgrade ", "hiro diagnose "} {
		if !strings.Contains(out.String(), "\n  "+cmd) {
			t.Errorf("hiro --help does not list %q", strings.TrimSpace(cmd))
		}
	}
}

// An extension may describe a different executable or a legacy path.
func TestHelpPreservesExtensionDescriptions(t *testing.T) {
	const description = "Import data from ~/.pig/agent with  pig import"
	var out bytes.Buffer
	printHelp(&out, false, extension.ExtensionFlag{Name: "import-data", Description: description})
	if !strings.Contains(out.String(), description+"\n") {
		t.Errorf("help changed extension description %q", description)
	}
}
