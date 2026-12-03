package artwork

import (
	"context"
	"errors"
	"image"
)

// Crop is the part of a picture to keep, as fractions of its width and height from the top left corner.
type Crop struct {
	X, Y, Width, Height float64
}

// ErrBadCrop reports a rectangle that is not inside the picture.
var ErrBadCrop = errors.New("artwork: the crop is not inside the picture")

// minCropShare is the least a crop may keep of each side: a few pixels of a corner is a mistake, not a choice.
const minCropShare = 0.02

// Valid says the rectangle lies inside the picture and keeps a meaningful part of it.
func (c Crop) Valid() bool {
	const slack = 1e-6
	return c.X >= 0 && c.Y >= 0 && c.Width >= minCropShare && c.Height >= minCropShare && c.X+c.Width <= 1+slack && c.Y+c.Height <= 1+slack
}

// Rect is the crop in the pixels of bounds, never empty and never outside it.
func (c Crop) Rect(bounds image.Rectangle) image.Rectangle {
	width, height := float64(bounds.Dx()), float64(bounds.Dy())
	rect := image.Rect(
		bounds.Min.X+int(c.X*width+0.5), bounds.Min.Y+int(c.Y*height+0.5),
		bounds.Min.X+int((c.X+c.Width)*width+0.5), bounds.Min.Y+int((c.Y+c.Height)*height+0.5),
	).Intersect(bounds)
	if rect.Empty() {
		return bounds
	}
	return rect
}

// ProcessCropped is Process of the part of source the crop names; a nil crop keeps the whole picture.
func ProcessCropped(ctx context.Context, source []byte, crop *Crop) (map[Size]Image, error) {
	if crop == nil {
		return Process(ctx, source)
	}
	if !crop.Valid() {
		return nil, ErrBadCrop
	}
	release, err := acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	img, err := Decode(source)
	if err != nil {
		return nil, err
	}
	rect := crop.Rect(img.Bounds())
	// A copy, so the full-size source is not held while the sizes are made.
	kept := image.NewRGBA(image.Rect(0, 0, rect.Dx(), rect.Dy()))
	for y := 0; y < rect.Dy(); y++ {
		for x := 0; x < rect.Dx(); x++ {
			kept.Set(x, y, img.At(rect.Min.X+x, rect.Min.Y+y))
		}
	}
	return processImage(kept)
}
