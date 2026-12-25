package piglogin

import (
	"embed"
	"encoding/base64"
	"sync"

	"github.com/Pi-in-Go/PiG/tui"
)

//go:embed sprites/*.png
var embeddedSpritesFS embed.FS

const (
	spritePNGWidth  = 192
	spritePNGHeight = 208
)

var (
	spriteB64Mu    sync.RWMutex
	spriteB64Cache = map[string]string{}
)

// SpriteImagePNG reads the original image shared by the terminal and browser.
func SpriteImagePNG(id string) ([]byte, error) {
	return embeddedSpritesFS.ReadFile("sprites/" + id + ".png")
}

// SpriteImageBase64 returns the base64-encoded lossless 192x208 PNG for variant,
// if a high-resolution embedded sprite exists for its ID.
func SpriteImageBase64(variant Variant) (string, tui.ImageDimensions, bool) {
	id := variant.ID
	if id == "" {
		id = DefaultID
	}
	spriteB64Mu.RLock()
	cached, ok := spriteB64Cache[id]
	spriteB64Mu.RUnlock()
	if ok {
		return cached, tui.ImageDimensions{WidthPx: spritePNGWidth, HeightPx: spritePNGHeight}, true
	}

	raw, err := SpriteImagePNG(id)
	if err != nil {
		return "", tui.ImageDimensions{}, false
	}
	encoded := base64.StdEncoding.EncodeToString(raw)

	spriteB64Mu.Lock()
	spriteB64Cache[id] = encoded
	spriteB64Mu.Unlock()

	return encoded, tui.ImageDimensions{WidthPx: spritePNGWidth, HeightPx: spritePNGHeight}, true
}

// SpriteImageComponent returns a terminal inline-image component for variant
// when the active terminal supports an image protocol (Kitty / iTerm2 / Orca).
// Returns nil when the terminal has no image protocol so callers fall back to HeadLines.
func SpriteImageComponent(variant Variant, maxWidthCells, maxHeightCells int) *tui.Image {
	if tui.GetCapabilities().Images == "" {
		return nil
	}
	b64, dims, ok := SpriteImageBase64(variant)
	if !ok {
		return nil
	}
	return tui.NewImage(
		b64,
		"image/png",
		tui.DefaultImageTheme(),
		tui.ImageOptions{
			MaxWidthCells:  maxWidthCells,
			MaxHeightCells: maxHeightCells,
			Filename:       variant.ID + ".png",
		},
		&dims,
	)
}
