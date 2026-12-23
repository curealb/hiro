package piglogin

import (
	"image/color"
	"maps"
)

// Variant is one entry in the Hiro sprite catalogue.
type Variant struct {
	ID      string
	Name    string
	Tagline string
	// Sprite is the 16-by-14 mascot drawn in the startup header and /sprite preview.
	Sprite           []string
	Body             color.RGBA
	Highlight        color.RGBA
	Snout            color.RGBA
	Blush            color.RGBA
	InnerEar         color.RGBA
	PaletteOverrides map[byte]color.RGBA
	// Logo colors the hero wordmark. Nil uses the classic gradient with the
	// accent in the variant's body color.
	Logo *Logo
}

var hiroLogoRamp = [logoRows]color.RGBA{
	{0xFE, 0xF3, 0xC7, 0xFF},
	{0xFD, 0xE6, 0x8A, 0xFF},
	{0xFC, 0xD3, 0x4D, 0xFF},
	{0xFB, 0xBF, 0x24, 0xFF},
	{0xF5, 0x9E, 0x0B, 0xFF},
	{0xE8, 0x8B, 0x0A, 0xFF},
	{0xD9, 0x77, 0x06, 0xFF},
	{0xC7, 0x67, 0x07, 0xFF},
	{0xB4, 0x53, 0x09, 0xFF},
	{0x9E, 0x47, 0x0C, 0xFF},
	{0x8A, 0x3C, 0x0E, 0xFF},
	{0x78, 0x35, 0x0F, 0xFF},
}

var hiroLogo = &Logo{
	Ramp:   hiroLogoRamp,
	Shadow: rgb(0x2B, 0x1D, 0x12),
	Period: rgb(0xE0, 0x7A, 0x24),
}

// Variants is the built-in Shinosawa Hiro sprite catalogue in /sprite order.
// The first entry is the default fallback.
var Variants = []Variant{
	{
		ID:               "hiro",
		Name:             "Shinosawa Hiro",
		Tagline:          "The minimal coding agent, in Go.",
		Sprite:           sprite_hiro,
		Body:             rgb(0xE0, 0x9A, 0x3E),
		PaletteOverrides: palette_hiro,
		Logo:             hiroLogo,
	},
	{
		ID:               "hiro-blink",
		Name:             "Hiro (Blink)",
		Tagline:          "Calm, focused, unbothered.",
		Sprite:           sprite_hiro_blink,
		Body:             rgb(0xE0, 0x9A, 0x3E),
		PaletteOverrides: palette_hiro_blink,
		Logo:             hiroLogo,
	},
	{
		ID:               "hiro-walk",
		Name:             "Hiro (Walk)",
		Tagline:          "Strolling through the codebase.",
		Sprite:           sprite_hiro_walk,
		Body:             rgb(0xE0, 0x9A, 0x3E),
		PaletteOverrides: palette_hiro_walk,
		Logo:             hiroLogo,
	},
	{
		ID:               "hiro-run",
		Name:             "Hiro (Run)",
		Tagline:          "Shipping before breakfast.",
		Sprite:           sprite_hiro_run,
		Body:             rgb(0xE0, 0x9A, 0x3E),
		PaletteOverrides: palette_hiro_run,
		Logo:             hiroLogo,
	},
	{
		ID:               "hiro-wave",
		Name:             "Hiro (Wave)",
		Tagline:          "Ready to pair program.",
		Sprite:           sprite_hiro_wave,
		Body:             rgb(0xE0, 0x9A, 0x3E),
		PaletteOverrides: palette_hiro_wave,
		Logo:             hiroLogo,
	},
	{
		ID:               "hiro-cheer",
		Name:             "Hiro (Cheer)",
		Tagline:          "All tests green.",
		Sprite:           sprite_hiro_cheer,
		Body:             rgb(0xE0, 0x9A, 0x3E),
		PaletteOverrides: palette_hiro_cheer,
		Logo:             hiroLogo,
	},
	{
		ID:               "hiro-tired",
		Name:             "Hiro (Faceplant)",
		Tagline:          "Debugging a race condition at 2am.",
		Sprite:           sprite_hiro_tired,
		Body:             rgb(0xE0, 0x9A, 0x3E),
		PaletteOverrides: palette_hiro_tired,
		Logo:             hiroLogo,
	},
	{
		ID:               "hiro-sleepy",
		Name:             "Hiro (Sleepy)",
		Tagline:          "Waiting on CI.",
		Sprite:           sprite_hiro_sleepy,
		Body:             rgb(0xE0, 0x9A, 0x3E),
		PaletteOverrides: palette_hiro_sleepy,
		Logo:             hiroLogo,
	},
	{
		ID:               "hiro-greet",
		Name:             "Hiro (Greet)",
		Tagline:          "Hey, what are we building?",
		Sprite:           sprite_hiro_greet,
		Body:             rgb(0xE0, 0x9A, 0x3E),
		PaletteOverrides: palette_hiro_greet,
		Logo:             hiroLogo,
	},
}

func rgb(r, g, b uint8) color.RGBA {
	return color.RGBA{R: r, G: g, B: b, A: 0xFF}
}

func flatRamp(value color.RGBA) [logoRows]color.RGBA {
	var ramp [logoRows]color.RGBA
	for i := range ramp {
		ramp[i] = value
	}
	return ramp
}

// LogoFor returns the wordmark colors for a variant.
func LogoFor(variant Variant) Logo {
	if variant.Logo != nil {
		return *variant.Logo
	}
	return Logo{Ramp: classicLogoRamp, Shadow: classicLogoShadow, Period: variant.Body}
}

// MascotPalette returns the resolved colors for every mascot symbol of a
// variant. '.' is transparent.
func MascotPalette(variant Variant) map[byte]color.RGBA { return paletteFor(variant) }

// MascotSpriteFor returns the variant-specific mascot or the standard Hiro mascot.
func MascotSpriteFor(variant Variant) []string {
	if len(variant.Sprite) > 0 {
		return variant.Sprite
	}
	return sprite_hiro
}

func paletteFor(variant Variant) map[byte]color.RGBA {
	palette := make(map[byte]color.RGBA, len(mascotPaletteBase)+len(variant.PaletteOverrides))
	maps.Copy(palette, mascotPaletteBase)
	palette['P'] = variant.Body
	palette['p'] = variant.Highlight
	palette['s'] = variant.Snout
	palette['b'] = variant.Blush
	palette['e'] = variant.InnerEar
	maps.Copy(palette, variant.PaletteOverrides)
	return palette
}

// Default returns the default sprite, the first catalogue entry.
func Default() Variant { return Variants[0] }

// ByID looks a sprite up by ID, among the built-in sprites and those extensions registered, and reports whether it exists.
func ByID(id string) (Variant, bool) {
	for _, variant := range Variants {
		if variant.ID == id {
			return variant, true
		}
	}
	return registeredByID(id)
}

// FindVariant looks up by ID. It returns the default when the ID is unknown.
func FindVariant(id string) Variant {
	if variant, ok := ByID(id); ok {
		return variant
	}
	return Default()
}
