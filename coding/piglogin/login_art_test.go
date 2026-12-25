package piglogin

import (
	"strings"
	"testing"
)

func TestHiroWordmarkPalette(t *testing.T) {
	for _, variant := range Variants {
		logo := LogoFor(variant)
		if logo.Ramp[0] != rgb(0xFE, 0xF3, 0xC7) || logo.Ramp[logoRows-1] != rgb(0x78, 0x35, 0x0F) ||
			logo.Shadow != rgb(0x2B, 0x1D, 0x12) || logo.Period != rgb(0xE0, 0x7A, 0x24) {
			t.Errorf("%s has the wrong Hiro wordmark colors", variant.ID)
		}
	}
}

func TestHeroDrawsHiroWithPeriodInsideTheGrid(t *testing.T) {
	definition := LoginDefinitionFor(Default())
	var periodCells int
	for y, row := range definition.Hero {
		periodCells += strings.Count(row, string(heroPeriodKey))
		if y >= logoRows+1 && strings.Trim(row, ".") != "" {
			t.Fatalf("hero row %d below the shadow draws pixels: %q", y, row)
		}
	}
	if periodCells != 6 {
		t.Fatalf("period has %d pixels, want a 2x3 dot", periodCells)
	}
	if !strings.Contains(definition.Hero[logoRows-1], strings.Repeat(string(heroPeriodKey), 2)) {
		t.Fatalf("period is not on the baseline row: %q", definition.Hero[logoRows-1])
	}
}

// Every set pixel of a glyph is drawn in its ramp color (the period in the period color), and the pixel one down and one right
// of it is the drop shadow unless another glyph pixel is there. No other cell is drawn. The rule is computed from the glyph
// bitmaps alone, for every wordmark variant.
func TestHeroPixelsAreTheGlyphsAndTheirDropShadow(t *testing.T) {
	for _, variant := range Variants {
		logo := LogoFor(variant)
		hero, palette := heroFor(logo)
		type cell struct{ x, y int }
		glyph := map[cell]heroGlyph{}
		rowOf := map[cell]int{}
		for _, g := range heroGlyphs {
			for y, row := range g.rows {
				for x := range len(row) {
					if row[x] == '1' {
						glyph[cell{g.x + x, g.y + y}] = g
						rowOf[cell{g.x + x, g.y + y}] = g.y + y
					}
				}
			}
		}
		if len(glyph) == 0 {
			t.Fatal("no glyph pixels")
		}
		for y, row := range hero {
			for x := range len(row) {
				c := cell{x, y}
				symbol := string(row[x])
				switch g, isGlyph := glyph[c]; {
				case isGlyph && g.period:
					if row[x] != heroPeriodKey || palette[symbol] != rgbaHex(logo.Period) {
						t.Errorf("%s: period pixel (%d,%d) is %q %s", variant.ID, x, y, symbol, palette[symbol])
					}
				case isGlyph:
					if want := rgbaHex(logo.Ramp[rowOf[c]]); palette[symbol] != want || row[x] == '.' || row[x] == heroShadow {
						t.Errorf("%s: glyph pixel (%d,%d) is %q %s, want ramp row %d %s", variant.ID, x, y, symbol, palette[symbol], rowOf[c], want)
					}
				default:
					_, shadowed := glyph[cell{x - 1, y - 1}]
					want := byte('.')
					if shadowed {
						want = heroShadow
					}
					if row[x] != want {
						t.Errorf("%s: cell (%d,%d) is %q, want %q", variant.ID, x, y, row[x], want)
					}
				}
			}
		}
		if palette[string(heroShadow)] != rgbaHex(logo.Shadow) {
			t.Errorf("%s: shadow color %s, want %s", variant.ID, palette[string(heroShadow)], rgbaHex(logo.Shadow))
		}
	}
}

// The sprite and the wordmark share a palette without recoloring one another.
func TestMascotSymbolsDoNotRecolorTheWordmark(t *testing.T) {
	for _, variant := range Variants {
		definition := LoginDefinitionFor(variant)
		hero, heroPalette := heroFor(LogoFor(variant))
		for _, row := range hero {
			for i := range len(row) {
				symbol := string(row[i])
				if symbol == "." {
					continue
				}
				if got, want := definition.Palette[symbol], heroPalette[symbol]; got != want {
					t.Fatalf("%s: hero symbol %q is %s, want the wordmark's %s", variant.ID, symbol, got, want)
				}
			}
		}
	}
}

func TestEveryVariantProducesCompleteLoginDefinition(t *testing.T) {
	for _, variant := range Variants {
		definition := LoginDefinitionFor(variant)
		if len(definition.Brand) != 5 || len(definition.Hero) != 14 || len(definition.Mascot) != 14 {
			t.Fatalf("%s grid heights = brand %d, hero %d, mascot %d", variant.ID, len(definition.Brand), len(definition.Hero), len(definition.Mascot))
		}
		for _, row := range definition.Brand {
			if len(row) != 41 {
				t.Fatalf("%s brand width = %d, want 41", variant.ID, len(row))
			}
		}
		for _, row := range definition.Hero {
			if len(row) != 32 {
				t.Fatalf("%s hero width = %d, want 32", variant.ID, len(row))
			}
		}
		for _, row := range definition.Mascot {
			if len(row) != 16 {
				t.Fatalf("%s mascot width = %d, want 16", variant.ID, len(row))
			}
		}
	}
}

func TestNoVariantDrawsTheSmallBrandWordmark(t *testing.T) {
	for _, variant := range Variants {
		definition := LoginDefinitionFor(variant)
		for y, row := range definition.Brand {
			if strings.Trim(row, ".") != "" {
				t.Fatalf("%s brand row %d draws pixels: %q", variant.ID, y, row)
			}
		}
	}
}

// Every catalogue entry keeps the shared 16-by-14 grid, so a game can crop and
// scale any sprite from the same source.
func TestEveryVariantSpriteIsTheSharedGrid(t *testing.T) {
	for _, variant := range Variants {
		rows := MascotSpriteFor(variant)
		if len(rows) != 14 {
			t.Fatalf("%s sprite height = %d, want 14", variant.ID, len(rows))
		}
		for y, row := range rows {
			if len(row) != 16 {
				t.Fatalf("%s sprite row %d width = %d, want 16", variant.ID, y, len(row))
			}
		}
	}
}

// An unknown or empty ID resolves to the default sprite, never to a zero value.
func TestFindVariantFallsBackToDefault(t *testing.T) {
	for _, id := range []string{"", "unknown-sprite"} {
		if got := FindVariant(id); got.ID != DefaultID {
			t.Fatalf("FindVariant(%q) = %q, want %q", id, got.ID, DefaultID)
		}
	}
	if _, ok := ByID("unknown-sprite"); ok {
		t.Fatal("ByID accepted an unknown sprite")
	}
}

// Every symbol a sprite draws resolves to a color, and '.' is transparent.
func TestEveryVariantPaletteCoversItsSprite(t *testing.T) {
	for _, variant := range Variants {
		palette := MascotPalette(variant)
		if palette['.'].A != 0 {
			t.Fatalf("%s: '.' is not transparent", variant.ID)
		}
		for y, row := range MascotSpriteFor(variant) {
			for x := range len(row) {
				if _, ok := palette[row[x]]; !ok {
					t.Fatalf("%s: symbol %q at (%d,%d) has no palette color", variant.ID, row[x], x, y)
				}
			}
		}
	}
}
