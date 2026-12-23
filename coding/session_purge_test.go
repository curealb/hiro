//go:build !pig_strip_purge

package coding

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/coding/extension"
	"github.com/Pi-in-Go/PiG/coding/extension/builtin"
	"github.com/Pi-in-Go/PiG/coding/extension/factoryload"
	"github.com/Pi-in-Go/PiG/coding/extension/host/inproc"
)

type purgeProvider struct {
	transcriptCaptureProvider
	id string
}

func (p *purgeProvider) ID() string { return p.id }

func TestPurgeFollowsProviderAcrossModelSwitches(t *testing.T) {
	services, _, cwd, dir := sessionManagerFixture(t)
	entry, err := builtin.Resolve("builtin:purge", builtin.Options{Purge: services.SettingsManager()})
	if err != nil {
		t.Fatal(err)
	}
	runtime := extension.CreateExtensionRuntime()
	ext, err := factoryload.LoadExtensionFromFactory(entry.Factory, cwd, extension.CreateEventBus(), runtime, entry.Path())
	if err != nil {
		t.Fatal(err)
	}
	runner := inproc.NewRunner([]extension.Extension{ext}, cwd, runtime)
	deepseek := &purgeProvider{id: "deepseek"}
	other := &purgeProvider{id: "other"}
	model := fakeModelWithProvider(deepseek)
	model.ID = "deepseek-test"
	otherModel := fakeModelWithProvider(other)
	otherModel.ID = model.ID // A matching model ID alone must never opt in.
	const original = "original instructions"
	session, err := NewSession(services, SessionOptions{Model: model, Runner: runner, SystemPrompt: original})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()
	send := func(provider *purgeProvider, want string) {
		t.Helper()
		n := len(provider.requests)
		if _, err := session.Send(t.Context(), "probe"); err != nil {
			t.Fatal(err)
		}
		if len(provider.requests) != n+1 {
			t.Fatalf("provider %s received %d new requests", provider.id, len(provider.requests)-n)
		}
		messages := provider.requests[n].Messages()
		if got := ai.GetCurrentSystemPrompt(messages); got != want {
			t.Fatalf("%s prompt %q, want %q", provider.id, got, want)
		}
		if len(ai.GetCurrentTools(messages)) == 0 {
			t.Fatal("provider lost tool definitions")
		}
		if _, active := session.Agent().SystemPromptOverride(); active {
			t.Fatal("prompt override survived the run")
		}
	}
	source := filepath.Join(dir, "my prompt.md")
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(source, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(args string) {
		t.Helper()
		if !runner.ExecuteCommand(t.Context(), "purge", args) {
			t.Fatal("missing /purge")
		}
	}
	write("---\nname: First\n---\nfirst {{cwd}}")
	run("deepseek source " + source)
	send(deepseek, original)
	run("deepseek on")
	path := strings.ReplaceAll(cwd, `\`, "/")
	suffix := "\n\nCurrent working directory: " + path
	send(deepseek, "first "+path+suffix)
	if err := session.SetModel(otherModel); err != nil {
		t.Fatal(err)
	}
	send(other, original)
	source = filepath.Join(dir, "purge", "deepseek", "second.md")
	if err := os.MkdirAll(filepath.Dir(source), 0o700); err != nil {
		t.Fatal(err)
	}
	write("---\nid: second\nmodel: ['*']\n---\nsecond")
	run("deepseek use second")
	if err := session.SetModel(model); err != nil {
		t.Fatal(err)
	}
	send(deepseek, "second"+suffix)
	write("")
	send(deepseek, original) // A failed read must not reuse a stale override.
	write("third")
	run("deepseek off")
	send(deepseek, original)
	if len(deepseek.requests[4].Messages()) < 12 {
		t.Fatal("switching prompts dropped earlier turns")
	}
}
