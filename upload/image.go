package upload

import (
	"errors"
	"fmt"
	"image"
	"io"
	"mime/multipart"

	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
)

// ErrNotImage is returned when the input is not a decodable image (or the
// decoder for its format is not registered). Only JPEG, PNG, and GIF are
// supported by the stdlib; modern formats (WebP, AVIF) need a different
// backend.
var ErrNotImage = errors.New("upload: not a decodable image")

// ImageDimensions reads only the header of r and returns the image's width,
// height, and format (e.g. "jpeg", "png", "gif"). It does not decode pixel
// data, so it is cheap and safe to call on untrusted input for header
// inspection.
//
// The reported dimensions come from the file's own header and can be lied
// about (a decompression-bomb header). Callers must validate them against a
// sane maximum (e.g. 8192x8192) before any full decode. See
// docs/idioms.md "Images".
func ImageDimensions(r io.Reader) (width, height int, format string, err error) {
	if r == nil {
		return 0, 0, "", ErrNotImage
	}
	cfg, format, err := image.DecodeConfig(r)
	if err != nil {
		return 0, 0, "", fmt.Errorf("%w: %v", ErrNotImage, err)
	}
	return cfg.Width, cfg.Height, format, nil
}

// ImageDimensionsFile is a convenience over ImageDimensions for a multipart
// upload's *multipart.FileHeader.
func ImageDimensionsFile(fh *multipart.FileHeader) (width, height int, format string, err error) {
	if fh == nil {
		return 0, 0, "", ErrMissingFile
	}
	f, err := fh.Open()
	if err != nil {
		return 0, 0, "", fmt.Errorf("upload: open file: %w", err)
	}
	defer f.Close()
	return ImageDimensions(f)
}
