package upload

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

func TestImageDimensionsPNG(t *testing.T) {
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 12, 34))
	img.Set(1, 1, color.RGBA{255, 0, 0, 255})
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	w, h, format, err := ImageDimensions(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("ImageDimensions: %v", err)
	}
	if w != 12 || h != 34 {
		t.Fatalf("dims: got %dx%d, want 12x34", w, h)
	}
	if format != "png" {
		t.Fatalf("format: got %q, want png", format)
	}
}

func TestImageDimensionsNotImage(t *testing.T) {
	_, _, _, err := ImageDimensions(strings.NewReader("not an image"))
	if !errors.Is(err, ErrNotImage) {
		t.Fatalf("expected ErrNotImage, got %v", err)
	}
}

func TestImageDimensionsNil(t *testing.T) {
	_, _, _, err := ImageDimensions(nil)
	if err != ErrNotImage {
		t.Fatalf("expected ErrNotImage for nil, got %v", err)
	}
}
