package piglogin_test

import (
	"image/color"
	"math"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/coding/piglogin"
	"github.com/Pi-in-Go/PiG/tui"
	"github.com/Pi-in-Go/PiG/tui/widthx"
)

const reset = "\x1b[0m"

func rgb(t *testing.T, c color.RGBA) tui.Color {
	t.Helper()
	value, err := tui.NewRgbColor(float64(c.R), float64(c.G), float64(c.B))
	if err != nil {
		t.Fatal(err)
	}
	return value
}

// letter is the expected color of letter n (0..3 for H, i, r, o): ramp rows 6 to 9, or the period color where those are too pale for a light background.
func letter(logo piglogin.Logo, n int) color.RGBA {
	c := logo.Ramp[6+n]
	l := lum(c)
	if 1.05/(l+0.05) >= 3 && (l+0.05)/0.05 >= 3 {
		return c
	}
	return logo.Period
}

func lum(c color.RGBA) float64 {
	lin := func(v uint8) float64 {
		x := float64(v) / 255
		if x <= 0.03928 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
}

// The text mark must fit the four-cell slot in both terminal color modes.
func TestTextMarkIsALegibleOneLineHiro(t *testing.T) {
	if piglogin.TextMarkWidth != 4 {
		t.Fatalf("TextMarkWidth = %d, want Pi's logo width 4", piglogin.TextMarkWidth)
	}
	for _, variant := range piglogin.Variants {
		for _, mode := range []tui.TerminalColorMode{tui.TerminalColorModeTrueColor, tui.TerminalColorMode256} {
			mark := piglogin.TextMark(variant, mode)
			logo := piglogin.LogoFor(variant)
			fg := func(c color.RGBA) string { return tui.ForegroundAnsi(rgb(t, c), mode) }
			want := "\x1b[1m" + fg(letter(logo, 0)) + "H" + fg(letter(logo, 1)) + "i" + fg(letter(logo, 2)) + "r" + fg(letter(logo, 3)) + "o" + reset
			if mark != want {
				t.Errorf("%s/%s: text mark = %q, want %q", variant.ID, mode, mark, want)
			}
			if widthx.VisibleWidth(mark) != piglogin.TextMarkWidth {
				t.Errorf("%s/%s: text mark is %d cells wide", variant.ID, mode, widthx.VisibleWidth(mark))
			}
			if mode == tui.TerminalColorMode256 && strings.Contains(mark, "38;2;") {
				t.Errorf("%s: 256-color text mark contains a truecolor sequence", variant.ID)
			}
		}
	}
}

func TestDefaultTextMarkUsesTheHiroRamp(t *testing.T) {
	mark := piglogin.TextMark(piglogin.Default(), tui.TerminalColorModeTrueColor)
	want := "\x1b[1m\x1b[38;2;217;119;6mH\x1b[38;2;199;103;7mi\x1b[38;2;180;83;9mr\x1b[38;2;158;71;12mo" + reset
	if mark != want {
		t.Fatalf("text mark = %q, want the four amber letters of Hiro", mark)
	}
}

func TestTextMarkLettersAreLegibleOnLightAndDark(t *testing.T) {
	for _, variant := range piglogin.Variants {
		logo := piglogin.LogoFor(variant)
		for n := range piglogin.TextMarkWidth {
			l := lum(letter(logo, n))
			if 1.05/(l+0.05) < 3 || (l+0.05)/0.05 < 3 {
				t.Errorf("%s letter %d is not legible on both backgrounds", variant.ID, n)
			}
		}
	}
}

// Every sprite draws a distinct login: no two catalogue entries share their mascot pixels and palette.
func TestSpritesDiffer(t *testing.T) {
	seen := map[string]string{}
	for _, variant := range piglogin.Variants {
		definition := piglogin.LoginDefinitionFor(variant)
		var key strings.Builder
		key.WriteString(strings.Join(definition.Mascot, "\n"))
		for _, row := range append(append([]string(nil), definition.Hero...), definition.Mascot...) {
			for i := range len(row) {
				key.WriteString(definition.Palette[string(row[i])])
			}
		}
		if other, dup := seen[key.String()]; dup {
			t.Errorf("%s and %s draw the same login", variant.ID, other)
		}
		seen[key.String()] = variant.ID
	}
}
