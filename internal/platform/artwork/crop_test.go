package artwork_test

import (
	"errors"
	"image"
	"image/color"
	"testing"

	"github.com/makearr/Solarr/internal/platform/artwork"
)

// A 200x100 picture: red left half, blue right half, so any wrong cut shows in a pixel.
func halves() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 200, 100))
	for y := range 100 {
		for x := range 200 {
			if x < 100 {
				img.Set(x, y, color.RGBA{255, 0, 0, 255})
			} else {
				img.Set(x, y, color.RGBA{0, 0, 255, 255})
			}
		}
	}
	data, err := artwork.EncodeJPEG(img)
	if err != nil {
		panic(err)
	}
	return data
}

func TestProcessCropped_KeepsOnlyTheNamedPartAtEverySize(t *testing.T) {
	sizes, err := artwork.ProcessCropped(t.Context(), halves(), &artwork.Crop{X: 0.5, Y: 0, Width: 0.5, Height: 1})
	if err != nil {
		t.Fatal(err)
	}
	full, err := artwork.Decode(sizes[artwork.Full].Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if bounds := full.Bounds(); bounds.Dx() != 100 || bounds.Dy() != 100 {
		t.Errorf("the right half of 200x100 is %v, want 100x100", bounds)
	}
	r, g, b, _ := full.At(50, 50).RGBA()
	if r>>8 > 40 || g>>8 > 40 || b>>8 < 200 {
		t.Errorf("the middle pixel is %d,%d,%d, want blue: the left half was kept", r>>8, g>>8, b>>8)
	}
	whole, err := artwork.ProcessCropped(t.Context(), halves(), nil)
	if err != nil || whole[artwork.Full].Width != 200 {
		t.Errorf("no crop keeps the whole picture: %+v, %v", whole[artwork.Full], err)
	}
}

func TestProcessCropped_RefusesARectangleOutsideThePictureOrTooSmall(t *testing.T) {
	for name, crop := range map[string]artwork.Crop{
		"past the right edge": {X: 0.6, Y: 0, Width: 0.5, Height: 1},
		"negative origin":     {X: -0.1, Y: 0, Width: 0.5, Height: 1},
		"nothing kept":        {X: 0.1, Y: 0.1, Width: 0, Height: 0.5},
		"a sliver":            {X: 0, Y: 0, Width: 0.01, Height: 1},
	} {
		if _, err := artwork.ProcessCropped(t.Context(), halves(), &crop); !errors.Is(err, artwork.ErrBadCrop) {
			t.Errorf("%s: err = %v, want ErrBadCrop", name, err)
		}
	}
}
