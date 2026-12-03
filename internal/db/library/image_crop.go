package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// ImageCrop is the part of a picture to show, as fractions of its width and height from the top left corner.
type ImageCrop struct{ X, Y, Width, Height float64 }

// ImageCrops keeps the part of a picture to show, by the address the picture comes from.
type ImageCrops struct{ store *store.Store }

// NewImageCrops wraps an opened library database.
func NewImageCrops(opened *store.Store) ImageCrops { return ImageCrops{store: opened} }

// Get answers the crop of the address; false when the whole picture is shown.
func (c ImageCrops) Get(ctx context.Context, address string) (ImageCrop, bool, error) {
	row, err := librarydb.New(c.store.Read()).GetImageCrop(ctx, address)
	if errors.Is(err, sql.ErrNoRows) {
		return ImageCrop{}, false, nil
	}
	if err != nil {
		return ImageCrop{}, false, fmt.Errorf("library: image crop: %w", err)
	}
	return ImageCrop{X: row.X, Y: row.Y, Width: row.Width, Height: row.Height}, true, nil
}

// Set stores the crop of the address; the caller has checked it lies inside the picture.
func (c ImageCrops) Set(ctx context.Context, address string, crop ImageCrop, now int64) error {
	return c.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).SetImageCrop(ctx, librarydb.SetImageCropParams{
			Address: address, X: crop.X, Y: crop.Y, Width: crop.Width, Height: crop.Height, UpdatedAt: now,
		})
	})
}

// Delete shows the whole picture again.
func (c ImageCrops) Delete(ctx context.Context, address string) error {
	return c.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).DeleteImageCrop(ctx, address)
	})
}
