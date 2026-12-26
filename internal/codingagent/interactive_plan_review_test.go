package codingagent

import (
	"strings"
	"testing"
)

func TestPlanReviewPages(t *testing.T) {
	height := 24
	r := &planReview{height: func() int { return height }, title: "review", body: reviewText("first\n" + strings.Repeat("scope\n", 60) + "last\x1b[2J")}
	view := func() string { return strings.Join(r.Render(90), "\n") }
	if first := view(); !strings.Contains(first, "first") || strings.Contains(first, "last") || !strings.Contains(first, "PgDn") || !strings.Contains(first, "Yes") {
		t.Fatal(first)
	}
	m := newFullscreenProbe(t)
	dialog := &extensionDialog{component: r, handle: r.HandleInput}
	m.pushExtensionDialog(dialog)
	defer m.finishExtensionDialog(dialog)
	key := func(data string) {
		if err := m.dispatchKey(t.Context(), data); err != nil {
			t.Fatal(err)
		}
	}
	for range 5 {
		key(pageDownKey)
	}
	if last := view(); !strings.Contains(last, "last\\u001b") || strings.Contains(last, "first") {
		t.Fatal(last)
	}
	height = 19
	if !strings.Contains(view(), "Yes") {
		t.Fatal("selector hidden on resize")
	}
	for range 9 {
		key("\x1b[5~")
	}
	if !strings.Contains(view(), "first") {
		t.Fatal(view())
	}
	key("\x1b[B")
	key("\r")
	if !r.done || !r.no || r.cancelled {
		t.Fatal("did not reject")
	}
}
