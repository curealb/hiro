package piglogin

import (
	"bytes"
	"encoding/base64"
	"image/png"
	"testing"

	"github.com/Pi-in-Go/PiG/coding/extension"
)

func TestHiroSpriteDetails(t *testing.T) {
	// Pin a distinguishing feature of each pose, including similar faces.
	for _, tc := range []struct {
		id  string
		y   int
		row string
	}{
		{"hiro", 5, "OHHFWEFFFFEWFHHO"},
		{"hiro-blink", 5, "OHHFFFFFFFFFFHHO"},
		{"hiro-walk", 11, "..OO.OCRRCCO.OO."},
		{"hiro-run", 7, "OOsHFFbFFmFFbFHO"},
		{"hiro-wave", 9, "OOsHHFFFFFFHHOFO"},
		{"hiro-cheer", 8, "OFOHHFFFFFFHHOFO"},
		{"hiro-tired", 8, "OHsHHHHHHHHHHzsO"},
		{"hiro-sleepy", 6, "OHHFEWFFFFWEFHHO"},
		{"hiro-greet", 5, "OHHFWzFFFFzWFHHO"},
	} {
		variant, ok := ByID(tc.id)
		if !ok || len(variant.Sprite) != HeadHeight {
			t.Fatalf("missing sprite %q", tc.id)
		}
		if got := HeadFor(variant)[tc.y]; got != tc.row {
			t.Errorf("%s row %d = %q, want %q", tc.id, tc.y, got, tc.row)
		}
		if _, err := extension.ValidateLoginDefinition(LoginDefinitionFor(variant)); err != nil {
			t.Errorf("%s: %v", tc.id, err)
		}
	}
}

func TestHiroImagesMatchTerminalAndBrowser(t *testing.T) {
	seen := make(map[string]string)
	for _, variant := range Variants {
		raw, err := SpriteImagePNG(variant.ID)
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("%s: %v", variant.ID, err)
		}
		encoded, dims, ok := SpriteImageBase64(variant)
		if !ok || encoded != base64.StdEncoding.EncodeToString(raw) ||
			dims.WidthPx != img.Bounds().Dx() || dims.HeightPx != img.Bounds().Dy() {
			t.Errorf("%s: terminal image differs from its PNG", variant.ID)
		}
		if other, exists := seen[encoded]; exists {
			t.Errorf("%s and %s share an image", variant.ID, other)
		}
		seen[encoded] = variant.ID
	}
}
