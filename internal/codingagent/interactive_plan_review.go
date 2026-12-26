package codingagent

import (
	"context"
	"fmt"
	"strings"
	"unicode"

	"github.com/Pi-in-Go/PiG/tui"
	"github.com/Pi-in-Go/PiG/tui/widthx"
)

type planReviewKey struct{}

// WithPlanReview selects a scrollable review for the host's plan submission.
// Ordinary extension confirmations keep their existing dialog contract.
func WithPlanReview(ctx context.Context) context.Context {
	return context.WithValue(ctx, planReviewKey{}, true)
}

type planReview struct {
	height              func() int
	title, body         string
	width, offset, rows int
	lines               []string
	no, done, cancelled bool
}

func (r *planReview) Invalidate() { r.lines = nil }

// The fullscreen transcript otherwise consumes PgUp and PgDn before the dialog.
func (r *planReview) CapturesViewportInput() bool { return true }

func (r *planReview) Render(width int) []string {
	width = max(1, width)
	if r.lines == nil || width != r.width {
		r.lines = tui.WrapText(r.body, width)
		r.width = width
	}
	r.rows = max(1, r.height()-extensionDialogReservedLines-minExtensionDialogChatLines-4)
	r.offset = min(r.offset, max(0, len(r.lines)-r.rows))
	end := min(len(r.lines), r.offset+r.rows)
	cut := func(text string) string { return widthx.TruncateToWidth(text, width, "…", false) }
	lines := []string{tui.ActiveTheme().Fg("accent", cut(r.title))}
	lines = append(lines, r.lines[r.offset:end]...)
	if len(r.lines) > r.rows {
		lines = append(lines, cut(fmt.Sprintf("%d–%d / %d   PgUp / PgDn 翻页", r.offset+1, end, len(r.lines))))
	}
	choice := "❯ Yes    No"
	if r.no {
		choice = "  Yes  ❯ No"
	}
	return append(lines, cut(choice+"    ↑↓ 选择    Enter 确认    Esc 取消"))
}

func (r *planReview) HandleInput(key string) {
	kb := tui.GetTUIKeybindings()
	switch {
	case kb.Matches(key, tui.KBSelectCancel):
		r.cancelled, r.done = true, true
	case kb.Matches(key, tui.KBSelectConfirm) || key == "\n":
		r.done = true
	case kb.Matches(key, tui.KBSelectPageUp):
		r.offset = max(0, r.offset-r.rows)
	case kb.Matches(key, tui.KBSelectPageDown):
		r.offset = min(max(0, len(r.lines)-r.rows), r.offset+r.rows)
	case kb.Matches(key, tui.KBSelectDown) || kb.Matches(key, tui.KBSelectUp):
		r.no = !r.no
	}
}

// Never interpret terminal instructions embedded in model-supplied Markdown.
func reviewText(text string) string {
	var out strings.Builder
	for _, ch := range text {
		switch {
		case ch == '\n':
			out.WriteRune(ch)
		case ch == '\t':
			out.WriteString("    ")
		case unicode.IsControl(ch) || unicode.Is(unicode.Bidi_Control, ch):
			fmt.Fprintf(&out, "\\u%04x", ch)
		default:
			out.WriteRune(ch)
		}
	}
	return out.String()
}

func (u *ExtUIContext) confirmPlan(ctx context.Context, title, message string) (bool, error) {
	r := &planReview{height: func() int { return u.m.tuiInst.Height() }, title: title, body: reviewText(message)}
	value, err := u.runDialog(ctx, r, r.HandleInput, func() (string, bool, bool) {
		choice := "Yes"
		if r.no {
			choice = "No"
		}
		return choice, r.done, r.cancelled
	}, dialogCountdown{}, DialogBlockedStatus(tui.ProgramStatusKindPermission, title))
	return value == "Yes", err
}
