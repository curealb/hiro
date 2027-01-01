package codingagent

import (
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/tui"
)

func TestCompactionCommandRegisteredWithPreviewMetadata(t *testing.T) {
	var found *BuiltinSlashCommand
	for _, cmd := range BuiltinSlashCommands() {
		if cmd.Name == "compaction" {
			c := cmd
			found = &c
			break
		}
	}
	if found == nil {
		t.Fatalf("expected /compaction in BuiltinSlashCommands()")
	}
	if found.Hidden {
		t.Fatalf("expected /compaction to be visible in autocomplete preview")
	}
	if !found.TakesArguments {
		t.Fatalf("expected /compaction to accept strategy argument")
	}
	if found.ArgumentHint == "" {
		t.Fatalf("expected non-empty ArgumentHint for preview")
	}
	if found.Description == "" {
		t.Fatalf("expected non-empty Description for preview")
	}
}

func TestCompactionArgCompletionsIncludeDescriptions(t *testing.T) {
	m := &InteractiveMode{}
	items := m.compactionArgCompletions("")
	if len(items) != 2 {
		t.Fatalf("expected 2 compaction strategy completions, got %d", len(items))
	}
	for _, item := range items {
		if item.Value == "" || item.Label == "" || item.Description == "" {
			t.Fatalf("expected value, label, and description on completion item: %+v", item)
		}
	}

	filtered := m.compactionArgCompletions("multi")
	if len(filtered) != 1 || filtered[0].Value != string(CompactionStrategyMultiTier) {
		t.Fatalf("expected 'multi' to match multi-tier strategy, got %+v", filtered)
	}
	if desc := filtered[0].Description; !strings.Contains(desc, "session notes") || strings.Contains(desc, "micro-compact") {
		t.Fatalf("unexpected CLI multi-tier description: %q", desc)
	}
}

func TestCompactionCommandHeadlessInspectAndSwitch(t *testing.T) {
	reg := NewSlashRegistry()
	active := CompactionStrategyFullSummary
	var outputs []string

	sc := &SlashContext{
		Append:                func(s string) { outputs = append(outputs, s) },
		GetCompactionStrategy: func() CompactionStrategy { return active },
		SetCompactionStrategy: func(s CompactionStrategy) { active = s },
	}

	if err := reg.DispatchHeadless(sc, "/compaction", nil); err != nil {
		t.Fatalf("inspect failed: %v", err)
	}
	if len(outputs) != 1 || !strings.Contains(outputs[0], "Current compaction strategy: full-summary") || !strings.Contains(outputs[0], "multi-tier") {
		t.Fatalf("unexpected inspect output: %v", outputs)
	}

	outputs = nil
	if err := reg.DispatchHeadless(sc, "/compaction multi-tier", nil); err != nil {
		t.Fatalf("switch to multi-tier failed: %v", err)
	}
	if active != CompactionStrategyMultiTier {
		t.Fatalf("expected strategy=multi-tier, got %q", active)
	}
	if len(outputs) != 1 || !strings.Contains(outputs[0], "Compaction strategy: multi-tier") {
		t.Fatalf("unexpected switch output: %v", outputs)
	}

	for _, invalid := range []string{"summary", "layered", "unknown"} {
		if err := reg.DispatchHeadless(sc, "/compaction "+invalid, nil); err == nil || active != CompactionStrategyMultiTier {
			t.Fatalf("expected %q to be rejected without changing strategy, got active=%q err=%v", invalid, active, err)
		}
	}
	if err := reg.DispatchHeadless(sc, "/compaction full-summary", nil); err != nil || active != CompactionStrategyFullSummary {
		t.Fatalf("switch to full-summary failed: active=%q err=%v", active, err)
	}
}

func TestCompactionCommandInteractiveSelector(t *testing.T) {
	reg := NewSlashRegistry()
	active := CompactionStrategyFullSummary
	var status string
	var seenItems []tui.SelectItem

	sc := &SlashContext{
		Append:                func(string) {},
		ShowStatus:            func(msg string) { status = msg },
		GetCompactionStrategy: func() CompactionStrategy { return active },
		SetCompactionStrategy: func(s CompactionStrategy) { active = s },
		ShowSelectList: func(title, subtitle string, items []tui.SelectItem, current string) (string, bool) {
			seenItems = items
			if current != string(CompactionStrategyFullSummary) {
				t.Errorf("expected current=%q, got %q", CompactionStrategyFullSummary, current)
			}
			return string(CompactionStrategyMultiTier), true
		},
	}

	if err := reg.Dispatch(sc, "/compaction", nil); err != nil {
		t.Fatalf("interactive dispatch failed: %v", err)
	}
	if len(seenItems) != 2 {
		t.Fatalf("expected 2 selector options, got %d", len(seenItems))
	}
	for _, item := range seenItems {
		if item.Description == "" {
			t.Fatalf("expected description on selector item %+v", item)
		}
	}
	if active != CompactionStrategyMultiTier {
		t.Fatalf("expected strategy=multi-tier after selector choice, got %q", active)
	}
	if !strings.Contains(status, "multi-tier") {
		t.Fatalf("expected status message mentioning multi-tier, got %q", status)
	}
}
