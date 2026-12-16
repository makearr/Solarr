package adapters

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media"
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
		CategoryIDs: found.CategoryIDs, LeadPersonID: found.LeadPersonID, SourceURL: found.SourceURL,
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
	return apiserver.PersonArtworkRow{CacheKey: found.CacheKey, Found: found.Found, SourceURL: found.SourceURL}, nil
}

// PersonPictures is a media type's choice of pictures for a person, as the person page offers them.
type PersonPictures interface {
	PersonOptions(ctx context.Context, personID int64) ([]media.ImageOption, error)
	PickPerson(ctx context.Context, personID int64, imageURL string) error
	StorePersonPicture(ctx context.Context, personID int64, imageURL string) error
}

// ArtworkChoices satisfies apiserver.ArtworkChoices: a work's pictures through its media type's Picturing, a person's
// through the choice of the type that has them, the one type with pictures of people to choose from.
type ArtworkChoices struct {
	Artworks  library.Artworks
	Works     library.Works
	Picturing func(mediaType string) (media.Picturing, bool)
	People    PersonPictures
	// Organisations keeps the logos providers named; Fallback lists and keeps the pictures providers stored for a work of a type with no picture choice of its own.
	Organisations library.Organisations
	Fallback      media.Picturing
}

func (a ArtworkChoices) picturing(ctx context.Context, workID int64) (media.Picturing, error) {
	mediaType, err := a.Works.MediaTypeOf(ctx, workID)
	if err != nil {
		return nil, err
	}
	picturing, ok := a.Picturing(mediaType)
	if !ok && a.Fallback != nil {
		return a.Fallback, nil
	}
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
	if errors.Is(err, media.ErrNotWired) && a.Fallback != nil {
		options, err = a.Fallback.WorkPictures(ctx, workID)
	}
	return imageOptionRows(options), notOffered(err)
}

// OrganisationOptions lists the logos providers named for the organisation, the one in use first.
func (a ArtworkChoices) OrganisationOptions(ctx context.Context, organisationID int64) ([]apiserver.ImageOptionRow, string, error) {
	current, all, err := a.Organisations.Logos(ctx, organisationID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", authz.ErrNotVisible
	}
	rows := make([]apiserver.ImageOptionRow, len(all))
	for index, address := range all {
		rows[index] = apiserver.ImageOptionRow{URL: address, ThumbURL: address, Source: "Providers", Label: "Logo"}
	}
	return rows, current, err
}

// PickOrganisation makes one of the named logos the organisation's own.
func (a ArtworkChoices) PickOrganisation(ctx context.Context, organisationID int64, imageURL string) error {
	err := a.Organisations.ChooseLogo(ctx, organisationID, imageURL)
	switch {
	case errors.Is(err, library.ErrLogoNotNamed):
		return apiserver.ErrImageNotOffered
	case errors.Is(err, sql.ErrNoRows):
		return authz.ErrNotVisible
	}
	return err
}

// PersonOptions is the type's own source (a music artist's images) and every picture the person's providers listed, any of which can be chosen.
func (a ArtworkChoices) PersonOptions(ctx context.Context, personID int64) ([]apiserver.ImageOptionRow, error) {
	rows, err := a.People.PersonOptions(ctx, personID)
	options := imageOptionRows(rows)
	stored, storedErr := a.Artworks.PersonImages(ctx, personID)
	if storedErr != nil {
		return options, errors.Join(err, storedErr)
	}
	for _, address := range stored {
		if !slices.ContainsFunc(options, func(option apiserver.ImageOptionRow) bool { return option.URL == address }) {
			options = append(options, apiserver.ImageOptionRow{URL: address, ThumbURL: address, Source: "Providers", Label: "Portrait"})
		}
	}
	if len(options) > 0 {
		err = nil
	}
	return options, err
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
	err = picturing.PickWorkPicture(ctx, workID, imageURL)
	if errors.Is(err, media.ErrNotWired) && a.Fallback != nil {
		err = a.Fallback.PickWorkPicture(ctx, workID, imageURL)
	}
	return notOffered(err)
}

func (a ArtworkChoices) PickPerson(ctx context.Context, personID int64, imageURL string) error {
	stored, err := a.Artworks.PersonImages(ctx, personID)
	if err == nil && slices.Contains(stored, imageURL) {
		return a.People.StorePersonPicture(ctx, personID, imageURL)
	}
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
