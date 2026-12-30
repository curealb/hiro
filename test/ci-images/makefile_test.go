package ciimages

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestHiroMakeTargets(t *testing.T) {
	prerequisites, recipes := makeDatabase(t)
	for target, want := range map[string][]string{
		"check":            {"build", "test", "vet"},
		"web-test":         {"build"},
		"journeys":         {"build", "pin-check"},
		"journeys-changed": {"journeys"},
		"test-sdk-ts":      {"pin-check"},
		"test-go-modules":  {"test-sdk-go"},
	} {
		for _, dep := range want {
			if !slices.Contains(prerequisites[target], dep) {
				t.Errorf("make %s is missing prerequisite %s", target, dep)
			}
		}
	}
	for _, target := range []string{"build", "windows", "install"} {
		if !strings.Contains(recipes[target], "./cmd/hiro") {
			t.Errorf("make %s does not build cmd/hiro", target)
		}
	}
	for _, setting := range []string{"GOOS=windows", "GOARCH=amd64", "CGO_ENABLED=0"} {
		if !strings.Contains(recipes["windows"], setting) {
			t.Errorf("make windows is missing %s", setting)
		}
	}
	// A local build or test should never prepare the upstream checkout.
	for _, target := range []string{"build", "windows", "test", "vet"} {
		if len(prerequisites[target]) != 0 || strings.Contains(recipes[target], "prepare-parity") {
			t.Errorf("unexpected setup for make %s: %v %s", target, prerequisites[target], recipes[target])
		}
	}
	root := repoRoot(t)
	input := regexp.MustCompile(`(?:^|\s|")((?:\./)?(?:automation|configs)/[A-Za-z0-9_./-]+)`)
	for target, recipe := range recipes {
		for _, match := range input.FindAllStringSubmatch(recipe, -1) {
			if _, err := os.Stat(filepath.Join(root, match[1])); err != nil {
				t.Errorf("make %s: %v", target, err)
			}
		}
	}
}

func TestInstallersUseLockedNpmDependencies(t *testing.T) {
	_, recipes := makeDatabase(t)
	const installer = "automation/dev/prepare-parity.sh"
	if !strings.Contains(recipes["parity-deps"], installer) {
		t.Fatalf("make parity-deps must run %s", installer)
	}
	root := repoRoot(t)
	data, err := os.ReadFile(filepath.Join(root, installer))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `npm --prefix "$package" ci --ignore-scripts`) {
		t.Errorf("%s must install from the lockfile with scripts disabled", installer)
	}
	for _, dir := range []string{"extensions/sdk-ts", "ai/testdata/sdk"} {
		if _, err := os.Stat(filepath.Join(root, dir, "package-lock.json")); err != nil {
			t.Error(err)
		}
	}
}

// makeDatabase reads make's own database (make -qp): each target's prerequisites and its recipe (unexpanded, one line per
// recipe line). Reading the database instead of the rule text keeps the checks valid wherever a rule lives.
func makeDatabase(t *testing.T) (prerequisites map[string][]string, recipes map[string]string) {
	t.Helper()
	out, err := exec.Command("make", "-C", repoRoot(t), "-qp").Output()
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 { // -q exits 1 when targets are out of date, which is the normal case
			t.Fatalf("make -qp: %v", err)
		}
	}
	return parseMakeDatabase(string(out))
}

// parseMakeDatabase reads each target's prerequisites and recipe from make's printed database (make -p). A line
// "target: VAR = value" (also := and the other assignment operators) sets a target-specific variable; its words are not
// prerequisites.
func parseMakeDatabase(database string) (prerequisites map[string][]string, recipes map[string]string) {
	prerequisites, recipes = map[string][]string{}, map[string]string{}
	current := ""
	for line := range strings.SplitSeq(database, "\n") {
		if recipe, ok := strings.CutPrefix(line, "\t"); ok && current != "" {
			recipes[current] += recipe + "\n"
			continue
		}
		if line == "" {
			current = ""
			continue
		}
		target, rest, ok := strings.Cut(line, ":")
		if !ok || strings.ContainsAny(target, " \t=%#$") {
			continue
		}
		if strings.Contains(rest, "=") {
			current = ""
			continue
		}
		current = target
		prerequisites[target] = append(prerequisites[target], strings.Fields(rest)...)
	}
	return prerequisites, recipes
}

func TestMakePrerequisitesSkipTargetSpecificVariables(t *testing.T) {
	got, recipes := parseMakeDatabase("# Files\nparity-bin: parity-deps node-runtime\nparity-bin: TOOL := parity-deps\ndrift: LC_ALL := C\ndrift: parity-deps interface-deps\nX := 1\n\t@echo a: b\n")
	if want := []string{"parity-deps", "node-runtime"}; !slices.Equal(got["parity-bin"], want) {
		t.Errorf("parity-bin prerequisites = %q, want %q", got["parity-bin"], want)
	}
	if want := []string{"parity-deps", "interface-deps"}; !slices.Equal(got["drift"], want) {
		t.Errorf("drift prerequisites = %q, want %q", got["drift"], want)
	}
	if len(got) != 2 {
		t.Errorf("targets = %v, want parity-bin and drift", got)
	}
	if want := "@echo a: b\n"; recipes["drift"] != want {
		t.Errorf("drift recipe = %q, want %q", recipes["drift"], want)
	}
}

// readMakeSources returns the root Makefile followed by the fragments it
// includes from automation/make, so assertions hold wherever a rule lives.
func readMakeSources(t *testing.T, root string) string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(root, "automation", "make", "*.mk"))
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, path := range append([]string{filepath.Join(root, "Makefile")}, paths...) {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(data)
		b.WriteString("\n")
	}
	return b.String()
}
