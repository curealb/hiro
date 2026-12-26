package inspect

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"

	"golang.org/x/image/draw"
)

// Decode a bounded snapshot once. Re-encode pixels only, dropping source
// metadata, appended data and any other contents of the original container.
func preview(ctx context.Context, src *io.SectionReader, limits Limits) (Result, error) {
	if src.Size() > 8<<20 {
		return Result{}, errors.New("image exceeds the 8 MiB input limit")
	}
	data, err := io.ReadAll(src)
	if err != nil {
		return Result{}, err
	}
	decodeConfig, decode := png.DecodeConfig, png.Decode
	if bytes.HasPrefix(data, []byte{0xff, 0xd8}) {
		decodeConfig, decode = jpeg.DecodeConfig, jpeg.Decode
	}
	cfg, err := decodeConfig(bytes.NewReader(data))
	if err != nil {
		return Result{}, errors.New("expected a PNG or JPEG image")
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 8192 || cfg.Height > 8192 || cfg.Width*cfg.Height > 8<<20 {
		return Result{}, errors.New("image exceeds the 8192 px side or 8 megapixel limit")
	}
	img, err := decode(bytes.NewReader(data))
	if err != nil {
		return Result{}, err
	}
	longest := max(cfg.Width, cfg.Height)
	for edge := min(longest, 768); edge > 0; edge /= 2 {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		w, h := max(1, cfg.Width*edge/longest), max(1, cfg.Height*edge/longest)
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
		draw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, img.Bounds(), draw.Over, nil)
		var output bytes.Buffer
		if err := jpeg.Encode(&output, dst, &jpeg.Options{Quality: 85}); err != nil {
			return Result{}, err
		}
		if output.Len() <= limits.MaxBytes {
			return Result{
				Text: fmt.Sprintf("Image %dx%d, JPEG preview %dx%d", cfg.Width, cfg.Height, w, h),
				MIME: "image/jpeg", Image: output.Bytes(),
			}, nil
		}
	}
	return Result{}, errors.New("image preview exceeds the byte limit")
}
