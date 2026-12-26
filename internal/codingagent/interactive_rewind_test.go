package codingagent

import (
	"slices"
	"testing"
)

func TestInteractiveRewind(t *testing.T) {
	m := newSwitchTuiProbe(t)
	var got []string
	m.opts.RewindFiles = func(arg string) (string, error) {
		got = append(got, arg)
		return "sample", nil
	}
	m.handleSubmit(t.Context(), "/rewind")
	m.handleSubmit(t.Context(), "/rewind id.tip")
	m.isCompacting = true
	m.handleSubmit(t.Context(), "/rewind id.tip")
	if !slices.Equal(got, []string{"", "id.tip"}) {
		t.Fatal(got)
	}
}

func TestInteractivePlan(t *testing.T) {
	m := newSwitchTuiProbe(t)
	m.slashRegistry = NewSlashRegistry()
	var modes []bool
	m.opts.SetCodingPlan = func(active bool) error { modes = append(modes, active); return nil }
	m.handleSubmit(t.Context(), "/plan")
	m.handleSubmit(t.Context(), "/plan cancel")
	m.isCompacting = true
	m.handleSubmit(t.Context(), "/plan")
	if !slices.Equal(modes, []bool{true, false}) {
		t.Fatal(modes)
	}
}
