package piglogin

import "image/color"

// Hand-crafted 16x14 pixel-art sprites for Shinosawa Hiro.
// Crisp 1px outlines, flat curated palette, and distinct 2x2 eyes so every
// sprite renders razor-sharp in 16x7 half-block terminal cells.

var hiroSharedPalette = map[byte]color.RGBA{
	'O': {0x2B, 0x1E, 0x1A, 0xFF}, // dark brown outline
	'H': {0xF2, 0xD8, 0x9F, 0xFF}, // blonde hair base
	'h': {0xFF, 0xF1, 0xCA, 0xFF}, // blonde hair highlight
	's': {0xC7, 0x99, 0x64, 0xFF}, // inner hair shadow / tips
	'K': {0x2E, 0x22, 0x1E, 0xFF}, // iconic twin dark hairpins
	'F': {0xFD, 0xE2, 0xCB, 0xFF}, // skin
	'b': {0xF6, 0xA5, 0xA0, 0xFF}, // soft cheek blush
	'E': {0xE0, 0x8E, 0x24, 0xFF}, // amber iris
	'e': {0x66, 0x38, 0x14, 0xFF}, // deep amber pupil
	'W': {0xFF, 0xFF, 0xFF, 0xFF}, // eye catchlight
	'C': {0xF4, 0xF5, 0xF8, 0xFF}, // white hoodie
	'c': {0xD8, 0xDE, 0xE8, 0xFF}, // hoodie shadow
	'R': {0xEB, 0x6A, 0x34, 0xFF}, // orange hoodie ribbon
	'm': {0xD4, 0x7A, 0x72, 0xFF}, // tiny mouth accent
	'z': {0x8C, 0xC8, 0xFF, 0xFF}, // sparkle / zzz accent
}

// 1. Default: Shinosawa Hiro (sparkling amber eyes)
var sprite_hiro = []string{
	"....OOOOOOOO....",
	"..OOHHhhhhHHOO..",
	".OHHhHHHHKHKHHO.",
	".OHHHHHHHKHKHHO.",
	"OHHhHFFFFFFHhHHO",
	"OHHFWEFFFFEWFHHO",
	"OHHFeEFFFFEeFHHO",
	"OHHFbFFFFFFbFHHO",
	"OHsHFFFFFFFFHsHO",
	"OOsHHFFFFFFHHsOO",
	"OOssOCCCCCCOssOO",
	".OO.OCCRRCCO.OO.",
	"....OcCCCCcO....",
	".....OOOOOO.....",
}

// 2. Blink: calm closed eyes
var sprite_hiro_blink = []string{
	"....OOOOOOOO....",
	"..OOHHhhhhHHOO..",
	".OHHhHHHHKHKHHO.",
	".OHHHHHHHKHKHHO.",
	"OHHhHFFFFFFHhHHO",
	"OHHFFFFFFFFFFHHO",
	"OHHFeeFFFFeeFHHO",
	"OHHFbFFFFFFbFHHO",
	"OHsHFFFFFFFFHsHO",
	"OOsHHFFFFFFHHsOO",
	"OOssOCCCCCCOssOO",
	".OO.OCCRRCCO.OO.",
	"....OcCCCCcO....",
	".....OOOOOO.....",
}

// 3. Walk: looking right, energetic stride
var sprite_hiro_walk = []string{
	".....OOOOOOOO...",
	"...OOHHhhhhHHOO.",
	"..OHHhHHHHKHKHHO",
	"..OHHHHHHHKHKHHO",
	".OHHhHFFFFFFHhHO",
	".OHHFFEWFFFEWFHO",
	".OHHFFEeFFFEeFHO",
	".OHHFFbFFFFFbFHO",
	"OOsHFFFFFFFFHsHO",
	"OOsHHFFFFFFHHsOO",
	".OOssOCCCCCOssO.",
	"..OO.OCRRCCO.OO.",
	".....OcCCCcO....",
	"......OOOOO.....",
}

// 4. Run: leaning forward with wind-swept hair
var sprite_hiro_run = []string{
	".....OOOOOOOO...",
	"...OOHHhhhhHHOO.",
	"..OHHhHHHHKHKHHO",
	".OHHHHHHHHKHKHHO",
	"OHHhHHFFFFFFHhHO",
	"OHHHFFEWFFFEWFHO",
	"OHHHFFEeFFFEeFHO",
	"OOsHFFbFFmFFbFHO",
	"OOssHFFFFFFFHsO.",
	".OOssOCCCCCOsOO.",
	"..OO.OCCRRCO.O..",
	"....OcCCCCcO....",
	"....OCCCCCCcO...",
	".....OOOOOOO....",
}

// 5. Wave: friendly wink + raised white sleeve
var sprite_hiro_wave = []string{
	"....OOOOOOOO....",
	"..OOHHhhhhHHOO..",
	".OHHhHHHHKHKHHO.",
	".OHHHHHHHKHKHHO.",
	"OHHhHFFFFFFHhHHO",
	"OHHFWEFFFFeeFHHO",
	"OHHFeEFFFFFFFHHO",
	"OHHFbFFmmFFbFHHO",
	"OHsHFFFFFFFFHsOO",
	"OOsHHFFFFFFHHOFO",
	"OOssOCCCCCCOOCcO",
	".OO.OCCRRCCOOCC.",
	"....OcCCCCcO.OO.",
	".....OOOOOO.....",
}

// 6. Cheer: happy sparkling eyes + both sleeves up
var sprite_hiro_cheer = []string{
	"....OOOOOOOO....",
	"..OOHHhhhhHHOO..",
	".OHHhHHHHKHKHHO.",
	".OHHHHHHHKHKHHO.",
	"OHHhHFFFFFFHhHHO",
	"OHHFeEFFFFEeFHHO",
	"OHHFbFFFFFFbFHHO",
	"OOsHFFFmmFFFHsOO",
	"OFOHHFFFFFFHHOFO",
	"OcCOOOOOOOOOOCcO",
	".CCOCCCCCCCCOCC.",
	".OO.OCCRRCCO.OO.",
	"....OcCCCCcO....",
	".....OOOOOO.....",
}

// 7. Faceplant / Tired: slumped head-down pose
var sprite_hiro_tired = []string{
	"................",
	"................",
	"....OOOOOOOO....",
	"..OOHHhhhhHHOO..",
	".OHHhHHHHKHKHHO.",
	".OHHHHHHHKHKHHO.",
	"OHHhHHHHHHHHHhHO",
	"OHHHHHHHHHHHHHHO",
	"OHsHHHHHHHHHHzsO",
	"OOsHHsHHHHsHHsOO",
	"OOssOCCCCCCOssOO",
	".OO.OCCCCCCc.OO.",
	"...OCCCCCCCCO...",
	"....OOOOOOOO....",
}

// 8. Sleepy: half-lidded drowsy amber eyes
var sprite_hiro_sleepy = []string{
	"....OOOOOOOO....",
	"..OOHHhhhhHHOO..",
	".OHHhHHHHKHKHHO.",
	".OHHHHHHHKHKHHO.",
	"OHHhHFFFFFFHhHHO",
	"OHHFeeFFFFeeFHHO",
	"OHHFEWFFFFWEFHHO",
	"OHHFbFFFFFFbFHHO",
	"OHsHFFFFFFFFHsHO",
	"OOsHHFFFFFFHHsOO",
	"OOssOCCCCCCOssOO",
	".OO.OCCRRCCO.OO.",
	"....OcCCCCcO....",
	".....OOOOOO.....",
}

// 9. Greet: wide starry eyes + warm smile
var sprite_hiro_greet = []string{
	"....OOOOOOOO....",
	"..OOHHhhhhHHOO..",
	".OHHhHHHHKHKHHO.",
	".OHHHHHHHKHKHHO.",
	"OHHhHFFFFFFHhHHO",
	"OHHFWzFFFFzWFHHO",
	"OHHFeEFFFFEeFHHO",
	"OHHFbFFmmFFbFHHO",
	"OHsHFFFFFFFFHsHO",
	"OOsHHFFFFFFHHsOO",
	"OOssOCCCCCCOssOO",
	".OO.OCCRRCCO.OO.",
	"....OcCCCCcO....",
	".....OOOOOO.....",
}

var (
	palette_hiro        = hiroSharedPalette
	palette_hiro_blink  = hiroSharedPalette
	palette_hiro_walk   = hiroSharedPalette
	palette_hiro_run    = hiroSharedPalette
	palette_hiro_wave   = hiroSharedPalette
	palette_hiro_cheer  = hiroSharedPalette
	palette_hiro_tired  = hiroSharedPalette
	palette_hiro_sleepy = hiroSharedPalette
	palette_hiro_greet  = hiroSharedPalette
)
