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
