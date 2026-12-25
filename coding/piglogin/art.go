package piglogin

import "image/color"

// Logo colors the hero "Hiro." wordmark.
type Logo struct {
	// Ramp colors the letter rows from top to bottom.
	Ramp [logoRows]color.RGBA
	// Shadow is the one-pixel drop shadow below and right of every glyph.
	Shadow color.RGBA
	// Period colors the trailing period, the accent of the wordmark.
	Period color.RGBA
}

// logoRows is the height of the hero glyphs in pixels.
const logoRows = 12

var letterH = []string{
	"11...11",
	"11...11",
	"11...11",
	"11...11",
	"11...11",
	"1111111",
	"1111111",
	"11...11",
	"11...11",
	"11...11",
	"11...11",
	"11...11",
}

var letterI = []string{
	"111",
	"111",
	"111",
	"...",
	"111",
	"111",
	"111",
	"111",
	"111",
	"111",
	"111",
	"111",
}

var letterR = []string{
	"......",
	"......",
	"......",
	"......",
	"11.111",
	"111111",
	"111...",
	"11....",
	"11....",
	"11....",
	"11....",
	"11....",
}

var letterO = []string{
	".......",
	".......",
	".......",
	".......",
	".11111.",
	"111.111",
	"11...11",
	"11...11",
	"11...11",
	"11...11",
	"111.111",
	".11111.",
}

var letterPeriod = []string{
	"11",
	"11",
	"11",
}

// heroGlyph places one glyph of the "Hiro." wordmark in the 32-by-14 hero grid.
type heroGlyph struct {
	rows   []string
	x, y   int
	period bool
}

var heroGlyphs = []heroGlyph{
	{rows: letterH, x: 0},
	{rows: letterI, x: 9},
	{rows: letterR, x: 14},
	{rows: letterO, x: 21},
	{rows: letterPeriod, x: 29, y: logoRows - 3, period: true},
}
