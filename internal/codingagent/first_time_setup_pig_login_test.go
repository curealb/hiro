//go:build !pig_strip_pig_login

package codingagent

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/coding/piglogin"
	"github.com/Pi-in-Go/PiG/tui"
)

// A fresh setup starts on the default sprite. One Down must select a different one.
func nextSetupSprite(t *testing.T) piglogin.Variant {
	t.Helper()
	sprites := piglogin.All()
	if len(sprites) < 2 {
		t.Fatalf("need at least two sprites to test selection, got %d", len(sprites))
	}
	if active := piglogin.Active().ID; sprites[0].ID != active || sprites[1].ID == active {
		t.Fatalf("expected a distinct sprite after %q, got %q and %q", active, sprites[0].ID, sprites[1].ID)
	}
	return sprites[1]
}

// The dialog's logo is the pig head, never Pi's SETUP_LOGO_LINES; the sprite step previews the highlighted sprite's head.
func TestFirstTimeSetupLogoIsThePigHeadAndPreviewsTheSprite(t *testing.T) {
	pinTrueColorCapabilities(t)
	t.Setenv("PIG_HOME", t.TempDir())
	piglogin.Refresh()
	next := nextSetupSprite(t)
	c := NewFirstTimeSetupComponent(FirstTimeSetupOptions{})
	mode := tui.ActiveTheme().GetColorMode()
	rendered := strings.Join(c.Render(100), "\n")
	if strings.Contains(rendered, "██████") {
		t.Fatalf("dialog draws Pi's SETUP_LOGO_LINES:\n%s", rendered)
	}
	if !containsHead(rendered, piglogin.HeadLines(piglogin.Active(), mode)) {
		t.Fatalf("sprite step does not draw the active sprite's head")
	}
	c.HandleInput(setupDown)
	if !containsHead(strings.Join(c.Render(100), "\n"), piglogin.HeadLines(next, mode)) {
		t.Fatalf("sprite step does not preview %s's head", next.ID)
	}
}

// The sprite step follows the theme step, lists the built-in sprites then extension sprites, and submits the choice.
func TestFirstTimeSetupSpriteStepListsExtensionSpritesAndSubmits(t *testing.T) {
	t.Setenv("PIG_HOME", t.TempDir())
	piglogin.Refresh()
	firstTimeSetupExtensionSprite(t)
	var result *FirstTimeSetupResult
	c := NewFirstTimeSetupComponent(FirstTimeSetupOptions{OnSubmit: func(r FirstTimeSetupResult) { result = &r }})
	text := firstTimeSetupText(c)
	if !strings.Contains(text, "Pick a sprite.") {
		t.Fatalf("first step is not the sprite step:\n%s", text)
	}
	// The list scrolls: each sprite shows when highlighted, the built-in ones first, then the extension's.
	all := piglogin.All()
	if all[len(all)-1].ID != "blue-pig" {
		t.Fatalf("extension sprite is not after the built-in sprites: %v", all)
	}
	for i := range len(all) {
		if i > 0 {
			c.HandleInput(setupDown)
		}
		text = firstTimeSetupText(c)
		want := all[i].Name + ": " + all[i].Tagline
		if !strings.Contains(text, "→ "+want) {
			t.Fatalf("sprite step row %d does not highlight %q:\n%s", i, want, text)
		}
	}
	c.HandleInput(setupDown)
	if !strings.Contains(firstTimeSetupText(c), "→ "+piglogin.CreateOption) {
		t.Fatal("the last item is not Create your own...")
	}
	c.HandleInput(setupDown)
	if !strings.Contains(firstTimeSetupText(c), "→ "+piglogin.CreateOption) {
		t.Fatal("selection moved past the last item")
	}
	c.HandleInput("k")
	c.HandleInput(setupEnter)
	if !strings.Contains(firstTimeSetupText(c), "Opt-in to anonymous usage data sharing?") {
		t.Fatalf("third step is not the analytics step:\n%s", firstTimeSetupText(c))
	}
	c.HandleInput(setupDown)
	c.HandleInput(setupEnter)
	want := FirstTimeSetupResult{Sprite: "blue-pig", ShareAnalytics: false}
	if result == nil || *result != want {
		t.Fatalf("result = %+v, want %+v", result, want)
	}
}

// Setup runs on its own startup screen before the interactive TUI, as Pi's showFirstTimeSetup does (main.ts:672-676), and
// saves the theme, the analytics opt-in and the highlighted sprite.
// Pi: packages/coding-agent/src/core/settings-manager.ts:1151 (SettingsManager.getEnableAnalytics).
func TestShowFirstTimeSetupSavesTheChoiceBeforeTheTUI(t *testing.T) {
	restoreTUIKeybindings(t)
	restoreStartupTheme(t)
	pigHome, cwd := t.TempDir(), t.TempDir()
	t.Setenv("PIG_HOME", pigHome)
	piglogin.Refresh()
	t.Cleanup(func() { piglogin.Refresh() })
	agentDir := filepath.Join(pigHome, "agent")
	settings := NewSettingsManager(cwd, agentDir)
	want := nextSetupSprite(t)
	keys := []string{setupDown, setupEnter, setupEnter}
	result, err := showFirstTimeSetupWith(settings, StartupUIOptions{AgentDir: agentDir}, tui.NewWithOutput(io.Discard, 100, 30), keysStartupTerminal{keys})
	if err != nil {
		t.Fatal(err)
	}
	if result == nil || result.Sprite != want.ID || !result.ShareAnalytics {
		t.Fatalf("result = %+v, want sprite %q and analytics enabled", result, want.ID)
	}
	if got := settings.GetThemeSetting(); got != nil {
		t.Fatalf("saved theme = %v, want nil (default system theme)", got)
	}
	if !settings.GetEnableAnalytics() {
		t.Fatal("analytics opt-in was not saved")
	}
	if got := piglogin.LoadVariant(pigHome).ID; got != want.ID {
		t.Fatalf("saved sprite = %q, want %q", got, want.ID)
	}
	if got := piglogin.Active().ID; got != want.ID {
		t.Fatalf("active sprite = %q, want %q", got, want.ID)
	}
}

// Esc skips setup: nothing is saved.
func TestShowFirstTimeSetupSkipSavesNothing(t *testing.T) {
	restoreStartupTheme(t)
	restoreTUIKeybindings(t)
	pigHome, cwd := t.TempDir(), t.TempDir()
	t.Setenv("PIG_HOME", pigHome)
	piglogin.Refresh()
	t.Cleanup(func() { tui.SetTheme("dark"); piglogin.Refresh() })
	agentDir := filepath.Join(pigHome, "agent")
	result, err := showFirstTimeSetupWith(NewSettingsManager(cwd, agentDir), StartupUIOptions{AgentDir: agentDir}, tui.NewWithOutput(io.Discard, 100, 30), keysStartupTerminal{[]string{setupEnter, setupDown, setupEsc}})
	if err != nil || result != nil {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
	if SettingsFileExists(agentDir) {
		t.Fatal("skipped setup wrote settings.json")
	}
	if _, err := os.Stat(piglogin.StatePath(pigHome)); err == nil {
		t.Fatal("skipped setup saved a sprite")
	}
}

// The highlighted sprite stays visible on the analytics step and its ID is submitted.
func TestFirstTimeSetupKeepsTheHighlightedSpriteThroughAnalyticsAndSubmit(t *testing.T) {
	pinTrueColorCapabilities(t)
	t.Setenv("PIG_HOME", t.TempDir())
	piglogin.Refresh()
	want := nextSetupSprite(t)
	var got *FirstTimeSetupResult
	c := NewFirstTimeSetupComponent(FirstTimeSetupOptions{OnSubmit: func(r FirstTimeSetupResult) { got = &r }})
	mode := tui.ActiveTheme().GetColorMode()
	c.HandleInput(setupDown)
	head := piglogin.HeadLines(want, mode)
	text := firstTimeSetupText(c)
	if !strings.Contains(text, "→ "+want.Name+": ") {
		t.Fatalf("sprite step does not highlight %q:\n%s", want.Name, text)
	}
	if !containsHead(strings.Join(c.Render(100), "\n"), head) {
		t.Fatalf("sprite step does not preview %q", want.ID)
	}
	c.HandleInput(setupEnter)
	if !containsHead(strings.Join(c.Render(100), "\n"), head) {
		t.Fatalf("analytics step does not draw %q", want.ID)
	}
	c.HandleInput(setupEnter)
	if got == nil || got.Sprite != want.ID {
		t.Fatalf("submitted %+v, want sprite %q", got, want.ID)
	}
}

func TestFirstTimeSetupFallsBackWhenSavedSpriteIsMissing(t *testing.T) {
	home := t.TempDir()
	t.Setenv("PIG_HOME", home)
	if err := piglogin.SaveVariant(home, "removed-sprite"); err != nil {
		t.Fatal(err)
	}
	piglogin.Refresh()
	t.Cleanup(piglogin.Refresh)

	var got *FirstTimeSetupResult
	c := NewFirstTimeSetupComponent(FirstTimeSetupOptions{OnSubmit: func(r FirstTimeSetupResult) { got = &r }})
	want := piglogin.Default()
	if text := firstTimeSetupText(c); !strings.Contains(text, "→ "+want.Name+": ") {
		t.Fatalf("missing saved sprite should highlight %q:\n%s", want.Name, text)
	}
	c.HandleInput(setupEnter)
	c.HandleInput(setupEnter)
	if got == nil || got.Sprite != want.ID {
		t.Fatalf("submitted %+v, want default sprite %q", got, want.ID)
	}
}

// "Create your own..." in the sprite step shows how to create a sprite, keeps the active sprite and continues setup: it
// starts no model turn and saves no sprite.
func TestFirstTimeSetupCreateYourOwnShowsTheHintAndKeepsTheSprite(t *testing.T) {
	restoreStartupTheme(t)
	restoreTUIKeybindings(t)
	pigHome, cwd := t.TempDir(), t.TempDir()
	t.Setenv("PIG_HOME", pigHome)
	piglogin.Refresh()
	t.Cleanup(func() { tui.SetTheme("dark"); piglogin.Refresh() })
	agentDir := filepath.Join(pigHome, "agent")
	settings := NewSettingsManager(cwd, agentDir)
	c := NewFirstTimeSetupComponent(FirstTimeSetupOptions{})
	for range len(piglogin.All()) {
		c.HandleInput(setupDown)
	}
	text := firstTimeSetupText(c)
	if !strings.Contains(text, "→ "+piglogin.CreateOption) || !strings.Contains(strings.Join(strings.Fields(text), " "), piglogin.CreateHint) {
		t.Fatalf("Create your own... does not show the hint:\n%s", text)
	}
	var keys []string
	for range len(piglogin.All()) {
		keys = append(keys, setupDown)
	}
	keys = append(keys, setupEnter, setupEnter)
	result, err := showFirstTimeSetupWith(settings, StartupUIOptions{AgentDir: agentDir}, tui.NewWithOutput(io.Discard, 100, 30), keysStartupTerminal{keys})
	if err != nil {
		t.Fatal(err)
	}
	if result == nil || result.Sprite != "" || !result.ShareAnalytics {
		t.Fatalf("result = %+v, want no sprite and a finished setup", result)
	}
	if _, err := os.Stat(piglogin.StatePath(pigHome)); err == nil {
		t.Fatal("Create your own... saved a sprite")
	}
	if got, want := piglogin.Active().ID, piglogin.Default().ID; got != want {
		t.Fatalf("active sprite = %q, want %q", got, want)
	}
}

// first-time-setup.ts: analytics opt-in text and options, key hints with "finish", → marker and clamped j/k/newline navigation.
func TestFirstTimeSetupRendersPisStepsAndNavigates(t *testing.T) {
	t.Setenv("PIG_HOME", t.TempDir())
	piglogin.Refresh()
	var submitted []FirstTimeSetupResult
	c := NewFirstTimeSetupComponent(FirstTimeSetupOptions{
		OnSubmit: func(result FirstTimeSetupResult) { submitted = append(submitted, result) },
	})
	rule := strings.Repeat("─", 100)
	hint := func(confirm string) string {
		return " ↑↓ navigate  enter " + confirm + "  escape/ctrl+c skip setup"
	}
	equal := func(label string, got, want []string) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Fatalf("%s:\n got %q\nwant %q", label, got, want)
		}
	}
	c.HandleInput("\n") // sprite -> analytics
	analytics := func(share, dont string) []string {
		return []string{
			" Welcome to Hiro, the minimal coding agent.", "",
			" Opt-in to anonymous usage data sharing?",
			" Opting in stores a tracking identifier in settings.json and enables anonymous",
			" usage analytics. This helps us to better debug, reproduce, and resolve issues",
			" and bugs within Hiro. You can observe what is shared using /privacy and make",
			" changes anytime in settings.json.", "",
			share, dont, "", hint("finish"), "", rule,
		}
	}
	equal("analytics step", firstTimeSetupBody(t, c), analytics(" → Share anonymous usage data", "   Don't share"))
	c.HandleInput("k")
	equal("k clamps at first analytics option", firstTimeSetupBody(t, c), analytics(" → Share anonymous usage data", "   Don't share"))
	c.HandleInput("j")
	c.HandleInput("j")
	equal("analytics selection clamps", firstTimeSetupBody(t, c), analytics("   Share anonymous usage data", " → Don't share"))
	c.HandleInput("\n")
	if len(submitted) != 1 || submitted[0].ShareAnalytics {
		t.Fatalf("submitted = %+v, want one result with no analytics", submitted)
	}
}

// startup-ui.ts showFirstTimeSetup: setTheme and setEnableAnalytics queue their writes, and a failure is recorded on the startup settings
// manager after main.ts:670 collected its diagnostics, so a settings file that cannot be written fails nothing and prints nothing.
func TestShowFirstTimeSetupReportsNoSettingsWriteFailure(t *testing.T) {
	restoreStartupTheme(t)
	restoreTUIKeybindings(t)
	pigHome, cwd := t.TempDir(), t.TempDir()
	t.Setenv("PIG_HOME", pigHome)
	piglogin.Refresh()
	t.Cleanup(func() { tui.SetTheme("dark"); piglogin.Refresh() })
	agentDir := filepath.Join(pigHome, "agent")
	if err := os.MkdirAll(agentDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentDir, "settings.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := showFirstTimeSetupWith(NewSettingsManager(cwd, agentDir), StartupUIOptions{AgentDir: agentDir}, tui.NewWithOutput(io.Discard, 100, 30), keysStartupTerminal{[]string{setupEnter, setupEnter}})
	if err != nil {
		t.Fatalf("setup err = %v, want none: Pi records the settings write failure and reports nothing", err)
	}
	if result == nil {
		t.Fatal("setup returned no result")
	}
}

// These tests select a theme and install keybindings, so TestThemeTestsRestoreTheProcessTheme and TestStartupPromptTestsRestoreTheProcessKeybindings run them too; a build that strips what they need does not link them, and neither does it have the entries.
func init() {
	themeRestoringTests["TestShowFirstTimeSetupSavesTheChoiceBeforeTheTUI"] = TestShowFirstTimeSetupSavesTheChoiceBeforeTheTUI
	themeRestoringTests["TestShowFirstTimeSetupSkipSavesNothing"] = TestShowFirstTimeSetupSkipSavesNothing
	themeRestoringTests["TestFirstTimeSetupCreateYourOwnShowsTheHintAndKeepsTheSprite"] = TestFirstTimeSetupCreateYourOwnShowsTheHintAndKeepsTheSprite
	themeRestoringTests["TestShowFirstTimeSetupReportsNoSettingsWriteFailure"] = TestShowFirstTimeSetupReportsNoSettingsWriteFailure
	startupKeybindingTests["TestShowFirstTimeSetupSavesTheChoiceBeforeTheTUI"] = TestShowFirstTimeSetupSavesTheChoiceBeforeTheTUI
	startupKeybindingTests["TestShowFirstTimeSetupSkipSavesNothing"] = TestShowFirstTimeSetupSkipSavesNothing
	startupKeybindingTests["TestFirstTimeSetupCreateYourOwnShowsTheHintAndKeepsTheSprite"] = TestFirstTimeSetupCreateYourOwnShowsTheHintAndKeepsTheSprite
	startupKeybindingTests["TestShowFirstTimeSetupReportsNoSettingsWriteFailure"] = TestShowFirstTimeSetupReportsNoSettingsWriteFailure
}
