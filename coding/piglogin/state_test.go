package piglogin_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Pi-in-Go/PiG/coding/piglogin"
)

var wantIDs = []string{
	"hiro", "hiro-blink", "hiro-walk", "hiro-run", "hiro-wave",
	"hiro-cheer", "hiro-tired", "hiro-sleepy", "hiro-greet",
}

func TestCatalogueHasEverySpriteInOrder(t *testing.T) {
	var ids []string
	for _, variant := range piglogin.Variants {
		ids = append(ids, variant.ID)
		if variant.Name == "" || variant.Tagline == "" {
			t.Errorf("%s has no name or tagline", variant.ID)
		}
	}
	if !slices.Equal(ids, wantIDs) {
		t.Fatalf("ids = %v, want %v", ids, wantIDs)
	}
	if piglogin.DefaultID != "hiro" || piglogin.Default().ID != "hiro" {
		t.Fatalf("default = %q / %q, want hiro", piglogin.DefaultID, piglogin.Default().ID)
	}
}

func TestByIDAndFindVariant(t *testing.T) {
	for _, id := range wantIDs {
		variant, ok := piglogin.ByID(id)
		if !ok || variant.ID != id {
			t.Errorf("ByID(%q) = %q, %v", id, variant.ID, ok)
		}
		if got := piglogin.FindVariant(id); got.ID != id {
			t.Errorf("FindVariant(%q) = %q", id, got.ID)
		}
	}
	if _, ok := piglogin.ByID("nope"); ok {
		t.Error("ByID found an unknown sprite")
	}
	if got := piglogin.FindVariant("nope"); got.ID != piglogin.DefaultID {
		t.Errorf("FindVariant(unknown) = %q, want the default", got.ID)
	}
}

func TestVariantStateDefaultsAndPersists(t *testing.T) {
	root := t.TempDir()
	if got := piglogin.LoadVariant(root); got.ID != piglogin.DefaultID {
		t.Fatalf("default variant = %q", got.ID)
	}
	if err := piglogin.SaveVariant(root, "hiro-wave"); err != nil {
		t.Fatal(err)
	}
	if got := piglogin.LoadVariant(root); got.ID != "hiro-wave" {
		t.Fatalf("persisted variant = %q, want hiro-wave", got.ID)
	}
	if want := filepath.Join(root, "state", "pig-standard", "login.json"); piglogin.StatePath(root) != want {
		t.Fatalf("state path = %s, want %s", piglogin.StatePath(root), want)
	}
	data, err := os.ReadFile(piglogin.StatePath(root))
	if err != nil || string(data) != "{\"variant\":\"hiro-wave\"}\n" {
		t.Fatalf("state file = %q, %v", data, err)
	}
	info, err := os.Stat(piglogin.StatePath(root))
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); !onlyOwner(mode) {
		t.Fatalf("state mode = %o, want owner-only", mode)
	}
}

func TestUnreadableSavedSelectionFallsBackToDefault(t *testing.T) {
	for name, content := range map[string]string{"unknown id": `{"variant":"unknown"}`, "malformed": `{`, "empty": ``, "wrong type": `{"variant":7}`} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			path := piglogin.StatePath(root)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := piglogin.LoadVariant(root); got.ID != piglogin.DefaultID {
				t.Fatalf("variant = %q, want the default", got.ID)
			}
		})
	}
}

// The picker follows the same config root as the terminal and browser.
func TestSpriteStateFollowsTheConfigRoot(t *testing.T) {
	home := t.TempDir()
	xdg := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("HIRO_HOME", "")
	t.Setenv("PIG_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", xdg)
	if err := piglogin.Activate("hiro-sleepy"); err != nil {
		t.Fatal(err)
	}
	want := piglogin.StatePath(filepath.Join(xdg, "hiro"))
	if _, err := os.Stat(want); err != nil {
		t.Fatalf("selection not saved under the XDG config root: %v", err)
	}
	if got := piglogin.Active().ID; got != "hiro-sleepy" {
		t.Fatalf("Active = %q, want hiro-sleepy", got)
	}
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	if err := piglogin.Activate(piglogin.DefaultID); err == nil {
		t.Fatal("Activate succeeded without a home directory")
	}
	if got := piglogin.Active().ID; got != piglogin.DefaultID {
		t.Fatalf("Active without a config root = %q, want the default", got)
	}
}

func TestActivateSavesAndSelects(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HIRO_HOME", root)
	piglogin.Refresh()
	if got := piglogin.Active(); got.ID != piglogin.DefaultID {
		t.Fatalf("active = %q before any selection", got.ID)
	}
	if err := piglogin.Activate("hiro-greet"); err != nil {
		t.Fatal(err)
	}
	if got := piglogin.Active(); got.ID != "hiro-greet" {
		t.Fatalf("active = %q after Activate(hiro-greet)", got.ID)
	}
	if got := piglogin.LoadVariant(root); got.ID != "hiro-greet" {
		t.Fatalf("saved = %q, want hiro-greet", got.ID)
	}
	if err := piglogin.Activate("nope"); err == nil {
		t.Fatal("Activate accepted an unknown sprite")
	}
	if got := piglogin.Active(); got.ID != "hiro-greet" {
		t.Fatalf("a rejected Activate changed the active sprite to %q", got.ID)
	}
}

func TestActiveFollowsAnotherWriterAfterRefresh(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HIRO_HOME", root)
	piglogin.Refresh()
	if err := piglogin.SaveVariant(root, "hiro-sleepy"); err != nil {
		t.Fatal(err)
	}
	piglogin.Refresh()
	if got := piglogin.Active(); got.ID != "hiro-sleepy" {
		t.Fatalf("active = %q after Refresh, want hiro-sleepy", got.ID)
	}
	other := t.TempDir()
	t.Setenv("HIRO_HOME", other)
	if got := piglogin.Active(); got.ID != piglogin.DefaultID {
		t.Fatalf("active = %q under another HIRO_HOME, want the default", got.ID)
	}
}

func writeFile(path string) error { return os.WriteFile(path, []byte("x"), 0o600) }
