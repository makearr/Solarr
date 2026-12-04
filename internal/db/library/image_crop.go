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
	if row.Width == 0 {
		return ImageCrop{}, false, nil // a crop taken away is kept as a tombstone, so the picture's version still changes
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

// Delete shows the whole picture again; the address keeps a row without a crop, so its version moves on.
func (c ImageCrops) Delete(ctx context.Context, address string, now int64) error {
	return c.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).SetImageCrop(ctx, librarydb.SetImageCropParams{Address: address, UpdatedAt: now})
	})
}

// ImageVersions are the versions pictures are asked for under: by address, and by the work or person whose own copy was made from it.
type ImageVersions struct {
	Addresses map[string]int64
	Works     map[int64]int64
	People    map[int64]int64
}

// Versions answers the version of every picture that has been cropped.
func (c ImageCrops) Versions(ctx context.Context) (ImageVersions, error) {
	rows, err := librarydb.New(c.store.Read()).ListImageCropVersions(ctx)
	if err != nil {
		return ImageVersions{}, fmt.Errorf("library: image versions: %w", err)
	}
	versions := ImageVersions{Addresses: map[string]int64{}, Works: map[int64]int64{}, People: map[int64]int64{}}
	for _, row := range rows {
		versions.Addresses[row.Address] = row.UpdatedAt
		switch row.SubjectType {
		case "work":
			versions.Works[row.SubjectID] = max(versions.Works[row.SubjectID], row.UpdatedAt)
		case "person":
			versions.People[row.SubjectID] = max(versions.People[row.SubjectID], row.UpdatedAt)
		}
	}
	return versions, nil
}
