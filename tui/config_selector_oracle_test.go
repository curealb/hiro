package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Pi-in-Go/PiG/internal/coding/pigversion"
	"github.com/Pi-in-Go/PiG/tui/widthx"
)

type configOracleResource struct {
	Path     string               `json:"path"`
	Enabled  bool                 `json:"enabled"`
	Metadata configOracleMetadata `json:"metadata"`
}

type configOracleMetadata struct {
	Source  string `json:"source"`
	Scope   string `json:"scope"`
	Origin  string `json:"origin"`
	BaseDir string `json:"baseDir,omitempty"`
}

type configOracleResolved struct {
	Extensions []configOracleResource `json:"extensions"`
	Skills     []configOracleResource `json:"skills"`
	Prompts    []configOracleResource `json:"prompts"`
	Themes     []configOracleResource `json:"themes"`
}

type configOracleProbe struct {
	Resolved             map[string]configOracleResolved `json:"resolved"`
	AgentDir             string                          `json:"agentDir"`
	Width                int                             `json:"width"`
	Height               int                             `json:"height,omitempty"`
	WriteScope           string                          `json:"writeScope"`
	ProjectModeAvailable bool                            `json:"projectModeAvailable"`
	Bindings             map[string][]string             `json:"bindings,omitempty"`
	Keys                 []string                        `json:"keys"`
}

type configOracleStep struct {
	Cancelled int `json:"cancelled"`
	Exited    int `json:"exited"`
}

type configOracleResult struct {
	Steps  []configOracleStep `json:"steps"`
	Frames [][]string         `json:"frames"`
	Crash  *string            `json:"crash"`
}

func configOracleItems(resolved configOracleResolved) []ResourceItem {
	var items []ResourceItem
	add := func(kind ResourceType, resources []configOracleResource) {
		for _, r := range resources {
			items = append(items, ResourceItem{Path: r.Path, Enabled: r.Enabled, ResourceType: kind, Scope: r.Metadata.Scope, Origin: r.Metadata.Origin, Source: r.Metadata.Source, BaseDir: r.Metadata.BaseDir})
		}
	}
	add(ResourceExtensions, resolved.Extensions)
	add(ResourceSkills, resolved.Skills)
	add(ResourcePrompts, resolved.Prompts)
	add(ResourceThemes, resolved.Themes)
	return items
}

func configOracleResource1(path string, enabled bool, source, scope, origin, baseDir string) configOracleResource {
	return configOracleResource{Path: path, Enabled: enabled, Metadata: configOracleMetadata{Source: source, Scope: scope, Origin: origin, BaseDir: baseDir}}
}

// config-selector.ts ConfigSelectorComponent/ResourceList against pinned Pi: group/subgroup layout and labels, item display names,
// up/down/page navigation over item rows only, search filtering, space/enter toggling, Escape/Ctrl+C callbacks and Tab switching
// of the write scope; the callbacks after each key and every frame's rows must agree byte for byte (colours included; only Pi's .pi/ directory is read as .hiro/).
func TestConfigSelectorMatchesPi(t *testing.T) {
	user := func(path string, enabled bool) configOracleResource {
		return configOracleResource1(path, enabled, "local", "user", "top-level", "")
	}
	pkg := func(path string, enabled bool, scope string) configOracleResource {
		return configOracleResource1(path, enabled, "npm:@acme/pack", scope, "package", "/work/pack")
	}
	auto := func(path string, enabled bool, scope string) configOracleResource {
		return configOracleResource1(path, enabled, "auto", scope, "top-level", "/work/auto")
	}
	small := configOracleResolved{
		Extensions: []configOracleResource{user("/agent/extensions/zeta.ts", true), user("/agent/extensions/alpha/index.ts", false), pkg("/work/pack/extensions/tool.ts", true, "user"), configOracleResource1("builtin:cursor", true, "builtin", "user", "top-level", "")},
		Skills:     []configOracleResource{user("/agent/skills/review/SKILL.md", true), auto("/work/auto/skills/lint.md", false, "user")},
		Prompts:    []configOracleResource{user("/agent/prompts/fix.md", true)},
		Themes:     []configOracleResource{user("/agent/themes/solar.json", false)},
	}
	projectSmall := configOracleResolved{
		Extensions: []configOracleResource{configOracleResource1("/proj/.hiro/extensions/zeta.ts", true, "local", "project", "top-level", ""), pkg("/work/pack/extensions/tool.ts", false, "project")},
		Skills:     []configOracleResource{auto("/work/proj/skills/deep/SKILL.md", true, "project")},
	}
	var large configOracleResolved
	for i := range 14 {
		large.Extensions = append(large.Extensions, user(fmt.Sprintf("/agent/extensions/ext%02d/index.ts", i), i%3 != 0))
	}
	for i := range 9 {
		large.Skills = append(large.Skills, pkg(fmt.Sprintf("/work/pack/skills/skill%d/SKILL.md", i), i%2 == 0, "user"))
	}
	for i := range 6 {
		large.Prompts = append(large.Prompts, auto(fmt.Sprintf("/work/auto/prompts/p%d.md", i), true, "user"))
	}
	resolveds := []map[string]configOracleResolved{
		{"global": {}, "project": {}},
		{"global": small, "project": projectSmall},
		{"global": large, "project": small},
	}
	// Left and Home leave the query as it is: Pi 5bcf370a5 (#12334) keeps the selection for them.
	base := []string{"\x1b[D", "\x1b[H", "\x1b[A", "\x1b[A", "\x1b[B", "\x1b[B", "\x1b[B", "\x1b[5~", "\x1b[6~", "\x1b", "\x03", "\x7f", "e", "x", "s", "k", "p", "t", "a", "/", ".", "\x15", "\x17", "z", "l", "\x1b[200~ex \x1b[201~", "\x1b[200~\u0130\x1b[201~", "\x1b[200~ Ex\x1b[201~", "\u0130"}
	// Pi derives a project override from the SettingsManager's project settings and Pig carries it on the item (OnOverride persists it),
	// so project-scope toggles are not comparable here: toggle keys only run in global scope, Tab only where no toggle can follow in project scope.
	toggling := append(append([]string{}, base...), " ", " ", "\r")
	switching := append(append([]string{}, base...), "\t", "\t")
	rng := rand.New(rand.NewSource(20261010))
	var probes []configOracleProbe
	for _, resolved := range resolveds {
		for _, height := range []int{0, 12, 40} {
			for _, bindings := range []map[string][]string{nil, {"tui.select.cancel": {"escape"}}, {"tui.select.cancel": {"ctrl+g"}, "tui.select.confirm": {"ctrl+y"}, "tui.select.up": {"ctrl+p"}, "tui.select.down": {"ctrl+n"}, "tui.select.pageUp": {"ctrl+b"}, "tui.select.pageDown": {"ctrl+f"}}} {
				for _, mode := range []struct {
					scope    string
					avail    bool
					alphabet []string
				}{{"global", true, toggling}, {"global", false, append(append([]string{}, toggling...), "\t", "\t")}, {"global", true, switching}, {"project", true, switching}} {
					for range 6 {
						keys := make([]string, 4+rng.Intn(36))
						for i := range keys {
							keys[i] = mode.alphabet[rng.Intn(len(mode.alphabet))]
							if bindings != nil && rng.Intn(5) == 0 {
								rebound := []string{"\x07", "\x19", "\x10", "\x0e", "\x02", "\x06"}
								if mode.scope == "project" || len(mode.alphabet) == len(switching) {
									rebound = append(rebound[:1], rebound[2:]...) // no rebound confirm key where a project toggle could follow
								}
								keys[i] = rebound[rng.Intn(len(rebound))]
							}
						}
						probes = append(probes, configOracleProbe{Resolved: resolved, AgentDir: "/agent", Width: 100, Height: height, WriteScope: mode.scope, ProjectModeAvailable: mode.avail, Bindings: bindings, Keys: keys})
					}
				}
			}
		}
	}
	input, err := json.Marshal(probes)
	if err != nil {
		t.Fatal(err)
	}
	// The oracle runs with --single-threaded because Node can deadlock in its own shutdown. process.exit, called as soon as the 16.7 MB
	// result is written, joins the V8 worker threads in DisposePlatform; a worker that is compiling baseline code can be parked in
	// CollectionBarrier::AwaitCollectionBackground, waiting for a collection only the main thread can run, and the join never returns
	// (nodejs/node#64274, nodejs/node#54918). Windows runs of this test hung that way after "oracle: written", exit event already fired.
	// With no V8 background threads no job can park there.
	//
	// The oracle also prints a stage line on stderr at least every 32 probes. A run is stuck when no stage line arrives for 2 minutes,
	// and the failure shows the last stage it reached.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "--single-threaded", "testdata/config_selector.mjs", pigversion.UpstreamPackageVersion)
	cmd.WaitDelay = 10 * time.Second // after a kill, a descendant holding the pipes does not keep Output waiting
	cmd.Stdin = bytes.NewReader(input)
	stderr := &oracleStages{progress: make(chan struct{}, 1)}
	cmd.Stderr = stderr
	stalled := make(chan struct{})
	go func() {
		timer := time.NewTimer(2 * time.Minute)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-stderr.progress:
				timer.Reset(2 * time.Minute)
			case <-timer.C:
				close(stalled)
				cancel()
				return
			}
		}
	}()
	output, err := cmd.Output()
	if err != nil {
		select {
		case <-stalled:
			t.Fatalf("Pi oracle: no stage line for 2 minutes: %v\n%s", err, stderr)
		default:
			t.Fatalf("Pi oracle: %v\n%s", err, stderr)
		}
	}
	var expected []configOracleResult
	if err := json.Unmarshal(output, &expected); err != nil {
		t.Fatal(err)
	}
	prepareConfigProbes(t)
	SetCapabilities(TerminalCapabilities{TrueColor: true})
	SetTheme("dark") // the Pi fixture renders with the dark theme
	failures, crashes := 0, 0
	reached := map[string]int{}
	for i, probe := range probes {
		step, diff := checkConfigProbe(probe, expected[i])
		if expected[i].Crash != nil {
			crashes++
		}
		if step.Cancelled > 0 {
			reached["cancel"]++
		}
		if step.Exited > 0 {
			reached["exit"]++
		}
		if diff != "" {
			if failures++; failures <= 3 {
				t.Errorf("probe %d scope=%s avail=%v h=%d keys=%q\n%s", i, probe.WriteScope, probe.ProjectModeAvailable, probe.Height, probe.Keys, diff)
			}
		}
	}
	if reached["cancel"] == 0 || reached["exit"] == 0 {
		t.Errorf("probes never reached cancel/exit: %v", reached)
	}
	t.Logf("%d probes, %d failures, %d Pi crashes, reached %v", len(probes), failures, crashes, reached)
}

func prepareConfigProbes(t *testing.T) {
	restoreKeybindingsAfterTest(t)
	previousCaps, previousKitty, previousTheme := GetCapabilities(), IsKittyProtocolActive(), ActiveTheme()
	SetKittyProtocolActive(false)
	t.Cleanup(func() {
		SetCapabilities(previousCaps)
		SetKittyProtocolActive(previousKitty)
		storeActiveTheme(previousTheme)
	})
}

// Mirror how hiro config initializes project items from global settings.
func newConfigOracleSelector(probe configOracleProbe) *ConfigSelectorComponent {
	global := configOracleItems(probe.Resolved["global"])
	projectItems := configOracleItems(probe.Resolved["project"])
	globalEnabled := map[string]bool{}
	for _, item := range global {
		globalEnabled[string(item.ResourceType)+":"+item.Path] = item.Enabled
	}
	for j := range projectItems {
		inherited, found := globalEnabled[string(projectItems[j].ResourceType)+":"+projectItems[j].Path]
		projectItems[j].Inherited = found || projectItems[j].Scope == "user"
		if !found && projectItems[j].Scope == "project" {
			inherited = true
		}
		projectItems[j].InheritedEnabled = inherited
		projectItems[j].Override = "inherit"
	}
	rows := probe.Height
	if rows == 0 {
		rows = 24
	}
	selector := NewScopedConfigSelector(BuildResourceGroups(global), BuildResourceGroups(projectItems), rows, probe.WriteScope, probe.ProjectModeAvailable)
	selector.OnOverride = func(*ResourceItem, string) error { return nil }
	return selector
}

// configScopeHintCells is the width of the widest scope hint row (the project scope's), in Hiro's wording.
const configScopeHintCells = 70

// configScopeHintRow is the scope hint's row in a frame: the spacer, the border, a spacer, the title row, then the hint.
const configScopeHintRow = 4

// Compare each frame before the next key can change the selector's render buffer.
func checkConfigProbe(probe configOracleProbe, want configOracleResult) (configOracleStep, string) {
	SetKeybindings(NewKeybindingsManager(TUIKeybindingDefinitionsFor(HostKeybindingPlatform()), probe.Bindings))
	selector := newConfigOracleSelector(probe)
	var step configOracleStep
	selector.OnCancel = func() { step.Cancelled++ }
	selector.OnExit = func() { step.Exited++ }

	frames := len(probe.Keys) + 1
	if want.Crash != nil && len(want.Steps) > 0 {
		frames = min(frames, len(want.Steps))
	}
	if len(want.Steps) != frames || len(want.Frames) != frames {
		return step, fmt.Sprintf("expected %d frames, Pi returned %d steps and %d frames", frames, len(want.Steps), len(want.Frames))
	}
	for k, frame := range want.Frames {
		if k > 0 {
			selector.HandleInput(probe.Keys[k-1])
		}
		if step != want.Steps[k] {
			return step, fmt.Sprintf("step %d: Hiro %+v, Pi %+v", k, step, want.Steps[k])
		}
		got := selector.Render(probe.Width)
		if len(got) != len(frame) {
			return step, fmt.Sprintf("frame %d: Hiro has %d rows, Pi has %d", k, len(got), len(frame))
		}
		for row, line := range got {
			// The longer .hiro/ path changes where the scope hint is truncated.
			if row == configScopeHintRow && probe.Width < configScopeHintCells {
				if widthx.VisibleWidth(line) > probe.Width {
					return step, fmt.Sprintf("frame %d row %d is wider than %d: %q", k, row, probe.Width, line)
				}
				continue
			}
			if line != strings.ReplaceAll(frame[row], ".pi/", ".hiro/") {
				return step, fmt.Sprintf("frame %d row %d\nHiro: %q\nPi:   %q", k, row, line, frame[row])
			}
		}
	}
	return step, ""
}

// oracleStages keeps the oracle's stderr for the failure message and signals each write as progress.
type oracleStages struct {
	mu       sync.Mutex
	buf      bytes.Buffer
	progress chan struct{}
}

func (s *oracleStages) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case s.progress <- struct{}{}:
	default:
	}
	return s.buf.Write(p)
}

func (s *oracleStages) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}
