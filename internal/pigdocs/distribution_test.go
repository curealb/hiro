package pigdocs

import (
	"strings"
	"testing"
)

func TestPigletDocsPreserveRemoteAddAndPublishedBinarySurface(t *testing.T) {
	data, err := Read("piglets.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, required := range []string{
		"pig piglet add npm:@acme/review@^1.0.0",
		"pig piglet add git:https://github.com/acme/review.git@v2.0.0",
		"<name>.origin.json", "`pig.piglet`", "`PIG_OFFLINE`", "`PI_OFFLINE`",
		"--to github --repo", "--yes",
		"pig piglet pull github:", "pig piglet update ",
	} {
		if !strings.Contains(text, required) {
			t.Errorf("piglets.md missing shipped distribution guidance %q", required)
		}
	}
	if strings.Contains(text, "pig piglet publish <name> --to npm|github") {
		t.Error("GitHub publication is still listed as planned")
	}
}

func TestPigletDistributionSummariesDoNotCallShippedCommandsPlanned(t *testing.T) {
	for _, name := range []string{"piglets.md", "piglet-lifecycle.md", "packages.md", "publishing.md", "commands.md"} {
		t.Run(name, func(t *testing.T) {
			data, err := Read(name)
			if err != nil {
				t.Fatal(err)
			}
			text := string(data)
			for _, stale := range []string{
				"Remote npm/Git registration, publication, pull, Piglet-specific update, locked records, and Piglet Image production are planned",
				"The publish, pull, and Piglet-specific update commands are not available",
				"### Planned (not in this release): npm and Git Piglet registration",
				"pig piglet --help` does not list them yet",
			} {
				if strings.Contains(text, stale) {
					t.Errorf("stale distribution claim %q", stale)
				}
			}
		})
	}
}
