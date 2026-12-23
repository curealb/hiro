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

	filtered := m.compactionArgCompletions("lay")
	if len(filtered) != 1 || filtered[0].Value != string(CompactionStrategyLayered) {
		t.Fatalf("expected 'lay' to match layered strategy, got %+v", filtered)
	}
}

func TestCompactionCommandHeadlessInspectAndSwitch(t *testing.T) {
	reg := NewSlashRegistry()
	active := CompactionStrategySummary
	var outputs []string

	sc := &SlashContext{
		Append:                func(s string) { outputs = append(outputs, s) },
		GetCompactionStrategy: func() CompactionStrategy { return active },
		SetCompactionStrategy: func(s CompactionStrategy) { active = s },
	}

	if err := reg.DispatchHeadless(sc, "/compaction", nil); err != nil {
		t.Fatalf("inspect failed: %v", err)
	}
	if len(outputs) != 1 || !strings.Contains(outputs[0], "Current compaction strategy: summary") || !strings.Contains(outputs[0], "layered") {
		t.Fatalf("unexpected inspect output: %v", outputs)
	}

	outputs = nil
	if err := reg.DispatchHeadless(sc, "/compaction layered", nil); err != nil {
		t.Fatalf("switch to layered failed: %v", err)
	}
	if active != CompactionStrategyLayered {
		t.Fatalf("expected strategy=layered, got %q", active)
	}
	if len(outputs) != 1 || !strings.Contains(outputs[0], "Compaction strategy: layered") {
		t.Fatalf("unexpected switch output: %v", outputs)
	}

	if err := reg.DispatchHeadless(sc, "/compaction unknown", nil); err == nil {
		t.Fatalf("expected error for unknown strategy")
	}
}

func TestCompactionCommandInteractiveSelector(t *testing.T) {
	reg := NewSlashRegistry()
	active := CompactionStrategySummary
	var status string
	var seenItems []tui.SelectItem

	sc := &SlashContext{
		Append:                func(string) {},
		ShowStatus:            func(msg string) { status = msg },
		GetCompactionStrategy: func() CompactionStrategy { return active },
		SetCompactionStrategy: func(s CompactionStrategy) { active = s },
		ShowSelectList: func(title, subtitle string, items []tui.SelectItem, current string) (string, bool) {
			seenItems = items
			if current != string(CompactionStrategySummary) {
				t.Errorf("expected current=%q, got %q", CompactionStrategySummary, current)
			}
			return string(CompactionStrategyLayered), true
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
	if active != CompactionStrategyLayered {
		t.Fatalf("expected strategy=layered after selector choice, got %q", active)
	}
	if !strings.Contains(status, "layered") {
		t.Fatalf("expected status message mentioning layered, got %q", status)
	}
}
