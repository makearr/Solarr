package adapters

import (
	"context"
	"errors"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/music"
)

// Artwork satisfies apiserver.ArtworkReader over library.Artworks, with the provider poster of a work without a cover.
type Artwork struct {
	Artworks library.Artworks
	Works    library.Works
}

func (a Artwork) GetWorkArtwork(ctx context.Context, workID int64) (apiserver.WorkArtworkRow, error) {
	found, err := a.Artworks.GetForWork(ctx, workID)
	if err != nil {
		return apiserver.WorkArtworkRow{}, err
	}
	row := apiserver.WorkArtworkRow{
		CacheKey: found.CacheKey, Found: found.Found, RootFolderIDs: found.RootFolderIDs,
		CategoryIDs: found.CategoryIDs, LeadPersonID: found.LeadPersonID,
	}
	if !found.Found {
		pictures, err := a.Works.Pictures(ctx, workID)
		if err != nil {
			return apiserver.WorkArtworkRow{}, err
		}
		row.PosterURL = pictures["poster"]
	}
	return row, nil
}

func (a Artwork) GetPersonArtwork(ctx context.Context, personID int64) (apiserver.PersonArtworkRow, error) {
	found, err := a.Artworks.GetForPerson(ctx, personID)
	if err != nil {
		return apiserver.PersonArtworkRow{}, err
	}
	return apiserver.PersonArtworkRow{CacheKey: found.CacheKey, Found: found.Found}, nil
}

// ArtworkChoices satisfies apiserver.ArtworkChoices: a work's pictures through its media type's Picturing, a person's
// through music's choice, the one type with pictures of people to choose from.
type ArtworkChoices struct {
	Artworks  library.Artworks
	Works     library.Works
	Picturing func(mediaType string) (media.Picturing, bool)
	People    *music.ArtworkChoice
}

func (a ArtworkChoices) picturing(ctx context.Context, workID int64) (media.Picturing, error) {
	mediaType, err := a.Works.MediaTypeOf(ctx, workID)
	if err != nil {
		return nil, err
	}
	picturing, ok := a.Picturing(mediaType)
	if !ok {
		return nil, apiserver.ErrNotBuiltForMediaType
	}
	return picturing, nil
}

func (a ArtworkChoices) WorkOptions(ctx context.Context, workID int64) ([]apiserver.ImageOptionRow, error) {
	picturing, err := a.picturing(ctx, workID)
	if err != nil {
		return nil, err
	}
	options, err := picturing.WorkPictures(ctx, workID)
	return imageOptionRows(options), notOffered(err)
}

func (a ArtworkChoices) PersonOptions(ctx context.Context, personID int64) ([]apiserver.ImageOptionRow, error) {
	options, err := a.People.PersonOptions(ctx, personID)
	return imageOptionRows(options), err
}

// CurrentWork is the address the work's recorded picture was downloaded from.
func (a ArtworkChoices) CurrentWork(ctx context.Context, workID int64) string {
	source, _ := a.Artworks.CurrentSource(ctx, "work", workID)
	return source
}

// CurrentPerson is the address the person's recorded picture was downloaded from.
func (a ArtworkChoices) CurrentPerson(ctx context.Context, personID int64) string {
	source, _ := a.Artworks.CurrentSource(ctx, "person", personID)
	return source
}

func (a ArtworkChoices) PickWork(ctx context.Context, workID int64, imageURL string) error {
	picturing, err := a.picturing(ctx, workID)
	if err != nil {
		return err
	}
	return notOffered(picturing.PickWorkPicture(ctx, workID, imageURL))
}

func (a ArtworkChoices) PickPerson(ctx context.Context, personID int64, imageURL string) error {
	return notOffered(a.People.PickPerson(ctx, personID, imageURL))
}

// notOffered names the two refusals the server answers itself; anything else is the providers failing.
func notOffered(err error) error {
	switch {
	case errors.Is(err, media.ErrImageNotOffered):
		return apiserver.ErrImageNotOffered
	case errors.Is(err, media.ErrNotWired):
		return apiserver.ErrNotBuiltForMediaType
	}
	return err
}

func imageOptionRows(options []media.ImageOption) []apiserver.ImageOptionRow {
	rows := make([]apiserver.ImageOptionRow, len(options))
	for index, option := range options {
		rows[index] = apiserver.ImageOptionRow{URL: option.URL, ThumbURL: option.ThumbURL, Source: option.Source, Label: option.Label}
	}
	return rows
}
