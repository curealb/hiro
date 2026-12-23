package piglogin

import (
	"image/color"
	"math"
	"strings"

	"github.com/Pi-in-Go/PiG/tui"
)

// TextMarkWidth is the cell width of the text mark. It is as wide as Pi's logo (pi-logo.ts, 4 cells), so key hints beside
// it wrap where Pi's do.
const TextMarkWidth = 4

const (
	markReset = "\x1b[0m"
	markBold  = "\x1b[1m"
)

func markColor(value color.RGBA) tui.Color {
	// The channels are bytes, inside the 0..255 range NewRgbColor accepts.
	c, err := tui.NewRgbColor(float64(value.R), float64(value.G), float64(value.B))
	if err != nil {
		panic(err)
	}
	return c
}

// markLetterRows are the Ramp rows that color H, i, r, o.
var markLetterRows = [4]int{6, 7, 8, 9}

// minMarkContrast is the least WCAG contrast a letter color must have against both white and black.
const minMarkContrast = 3.0 // pig divergence (D2): Hiro's own text-mark colors.

func luminance(c color.RGBA) float64 {
	lin := func(v uint8) float64 {
		x := float64(v) / 255
		if x <= 0.03928 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	//portlint:allow fusedmuladd D2: PiG's own text-mark contrast test, no Pi counterpart; a last-bit change cannot cross minMarkContrast for the ramp's colors
	return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
}

// legibleOnLightAndDark reports whether c reads on both a white and a black background.
func legibleOnLightAndDark(c color.RGBA) bool {
	l := luminance(c)
	return 1.05/(l+0.05) >= minMarkContrast && (l+0.05)/0.05 >= minMarkContrast
}

// markLetterColor is the color of letter n (0..3 for H, i, r, o).
func markLetterColor(logo Logo, n int) color.RGBA {
	if c := logo.Ramp[markLetterRows[n]]; legibleOnLightAndDark(c) {
		return c
	}
	return logo.Period
}

// TextMark is the one-line "Hiro" mark for a terminal that cannot draw the pixel art.
func TextMark(variant Variant, mode tui.TerminalColorMode) string {
	logo := LogoFor(variant)
	var b strings.Builder
	b.WriteString(markBold)
	for n, letter := range "Hiro" {
		b.WriteString(tui.ForegroundAnsi(markColor(markLetterColor(logo, n)), mode))
		b.WriteRune(letter)
	}
	b.WriteString(markReset)
	return b.String()
}
