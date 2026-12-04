package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/artwork"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/remoteimage"
)

// imageCrops satisfies apiserver.ImageCrops over the stored crops, the provider picture cache and music's own covers.
type imageCrops struct {
	Store  library.ImageCrops
	Images *remoteimage.Cache
	// Music makes the covers and artist pictures of music again; optional.
	Music interface {
		Recrop(ctx context.Context, address string) error
		RecropSubject(ctx context.Context, subjectType string, subjectID int64, address string) error
	}
	// Embedded is the media type of a work whose picture is taken from inside its files; optional.
	Embedded func(ctx context.Context, workID int64) (media.EmbeddedPicturing, bool)
	Clock    clock.Clock
}

// embedded answers who remakes a picture taken from inside a work's files: ok false for a provider's address,
// ErrImageNotAllowed for such an address no media type can read.
func (c imageCrops) embedded(ctx context.Context, address string) (media.EmbeddedPicturing, int64, bool, error) {
	workID, ok := media.ParseEmbeddedArtworkAddress(address)
	if !ok {
		return nil, 0, false, nil
	}
	if c.Embedded == nil {
		return nil, 0, true, apiserver.ErrImageNotAllowed
	}
	picturing, found := c.Embedded(ctx, workID)
	if !found {
		return nil, 0, true, apiserver.ErrImageNotAllowed
	}
	return picturing, workID, true, nil
}

// CropOf is remoteimage.Crops and music's: the crop kept for the address, false for the whole picture.
func (c imageCrops) CropOf(ctx context.Context, address string) (artwork.Crop, bool) {
	stored, found, err := c.Store.Get(ctx, address)
	if err != nil || !found {
		return artwork.Crop{}, false
	}
	return artwork.Crop{X: stored.X, Y: stored.Y, Width: stored.Width, Height: stored.Height}, true
}

// Get implements apiserver.ImageCrops.
func (c imageCrops) Get(ctx context.Context, address string) (apiserver.ImageCropView, bool, error) {
	stored, found, err := c.Store.Get(ctx, address)
	return apiserver.ImageCropView{X: stored.X, Y: stored.Y, Width: stored.Width, Height: stored.Height}, found, err
}

// Set implements apiserver.ImageCrops.
func (c imageCrops) Set(ctx context.Context, address string, crop apiserver.ImageCropView, subject apiserver.ImageSubject) error {
	if !(artwork.Crop{X: crop.X, Y: crop.Y, Width: crop.Width, Height: crop.Height}).Valid() {
		return apiserver.ErrBadImageCrop
	}
	if _, _, _, err := c.embedded(ctx, address); err != nil {
		return err
	}
	if err := c.Store.Set(ctx, address, library.ImageCrop{X: crop.X, Y: crop.Y, Width: crop.Width, Height: crop.Height}, c.Clock.Now().UnixMilli()); err != nil {
		return err
	}
	return c.recrop(ctx, address, subject)
}

// Delete implements apiserver.ImageCrops.
func (c imageCrops) Delete(ctx context.Context, address string, subject apiserver.ImageSubject) error {
	if err := c.Store.Delete(ctx, address, c.Clock.Now().UnixMilli()); err != nil {
		return err
	}
	return c.recrop(ctx, address, subject)
}

// recrop makes the picture again wherever it is kept: the provider cache and the covers of music.
func (c imageCrops) recrop(ctx context.Context, address string, subject apiserver.ImageSubject) error {
	picturing, workID, isEmbedded, err := c.embedded(ctx, address)
	if isEmbedded {
		if err != nil {
			return err
		}
		if err := picturing.RemakeEmbeddedPicture(ctx, workID); err != nil {
			return fmt.Errorf("remake the picture from the file: %w", err)
		}
		return nil
	}
	if err := c.Images.Recrop(ctx, address); err != nil {
		return fmt.Errorf("remake the picture: %w", err)
	}
	if c.Music != nil {
		if err := c.Music.Recrop(ctx, address); err != nil {
			return fmt.Errorf("remake the covers: %w", err)
		}
		if subject.Type != "" {
			if err := c.Music.RecropSubject(ctx, subject.Type, subject.ID, address); err != nil {
				return fmt.Errorf("remake the picture in use: %w", err)
			}
		}
	}
	return nil
}

// Original implements apiserver.ImageCrops.
func (c imageCrops) Original(ctx context.Context, address string) ([]byte, string, error) {
	if picturing, workID, isEmbedded, err := c.embedded(ctx, address); isEmbedded {
		if err != nil {
			return nil, "", err
		}
		source, err := picturing.EmbeddedPicture(ctx, workID)
		if err != nil {
			return nil, "", apiserver.ErrImageUnavailable
		}
		return source, http.DetectContentType(source), nil
	}
	source, err := c.Images.Original(ctx, address)
	switch {
	case errors.Is(err, remoteimage.ErrNotAllowed):
		return nil, "", apiserver.ErrImageNotAllowed
	case err != nil:
		return nil, "", apiserver.ErrImageUnavailable
	}
	return source, http.DetectContentType(source), nil
}

// Versions implements apiserver.ImageCrops.
func (c imageCrops) Versions(ctx context.Context) (apiserver.ImageVersionsView, error) {
	versions, err := c.Store.Versions(ctx)
	return apiserver.ImageVersionsView{Addresses: versions.Addresses, Works: versions.Works, People: versions.People}, err
}
