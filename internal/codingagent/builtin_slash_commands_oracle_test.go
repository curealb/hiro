package codingagent

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"slices"
	"testing"

	"github.com/Pi-in-Go/PiG/internal/coding/pigversion"
)

// pi: packages/coding-agent/src/core/slash-commands.ts

// core/slash-commands.ts BUILTIN_SLASH_COMMANDS against pinned Pi: the same commands in the same order with the same descriptions and
// argument hints, which /help and the autocomplete popup show. /share (D64) and /bug (D62) differ on purpose.
func TestBuiltinSlashCommandsMatchPi(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), "node", "testdata/builtin_slash_commands.mjs", pigversion.UpstreamPackageVersion)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("Pi oracle: %v\n%s", err, &stderr)
	}
	type commandSpec struct{ Name, Description, ArgumentHint string }
	var expected []commandSpec
	if err := json.Unmarshal(output, &expected); err != nil {
		t.Fatal(err)
	}
	// A build that strips the changelog has no /changelog: Pi's list without it.
	expected = slices.DeleteFunc(expected, func(command commandSpec) bool {
		return strippedFeatureCommand(command.Name)
	})
	// Hiro renames Pi's /quit and adds a separate strategy selector.
	for i, spec := range expected {
		if spec.Name == "quit" {
			expected[i].Name, expected[i].Description = "exit", "Exit "+AppName
		}
	}
	compact := slices.IndexFunc(expected, func(c commandSpec) bool { return c.Name == "compact" })
	if compact < 0 {
		t.Fatal("pinned Pi has no /compact")
	}
	expected = slices.Insert(expected, compact+1, commandSpec{
		Name: "compaction", Description: "Switch context compaction strategy (full-summary / multi-tier)", ArgumentHint: "<strategy>",
	})
	divergent := map[string]bool{"share": true, "bug": true}
	var got []BuiltinSlashCommand
	for _, command := range BuiltinSlashCommands() {
		if !command.Hidden {
			got = append(got, command)
		}
	}
	for len(got) > 0 && len(got[len(got)-1].Name) > 6 && got[len(got)-1].Name[:6] == "probe-" {
		got = got[:len(got)-1]
	}
	if len(got) != len(expected) {
		t.Fatalf("%d visible commands, want %d", len(got), len(expected))
	}
	for i, want := range expected {
		command := got[i]
		if command.Name != want.Name {
			t.Errorf("command %d = /%s, want /%s", i, command.Name, want.Name)
			continue
		}
		if divergent[want.Name] {
			if command.ArgumentHint != want.ArgumentHint && want.Name == "bug" {
				t.Errorf("/bug argument hint %q, Pi %q", command.ArgumentHint, want.ArgumentHint)
			}
			continue
		}
		if command.Description != want.Description || command.ArgumentHint != want.ArgumentHint {
			t.Errorf("/%s: PiG %q hint %q, Pi %q hint %q", want.Name, command.Description, command.ArgumentHint, want.Description, want.ArgumentHint)
		}
	}
}

// Pi 2a46c420 (#11532): /import keeps the session ID and working directory, /resume resumes another session.
func TestBuiltinSlashCommandsCarryPi2a46c420Descriptions(t *testing.T) {
	want := map[string]string{
		"import": "Import a JSONL session, preserving its ID and working directory",
		"resume": "Resume another session",
	}
	for _, command := range BuiltinSlashCommands() {
		if description, ok := want[command.Name]; ok {
			if command.Description != description {
				t.Errorf("/%s description = %q, want %q", command.Name, command.Description, description)
			}
			delete(want, command.Name)
		}
	}
	for name := range want {
		t.Errorf("/%s is not a built-in command", name)
	}
}
