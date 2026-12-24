package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// CatalogueWork is a work MusicBrainz was not seen to hold, with what proves a release of it the same.
type CatalogueWork struct {
	WorkID         int64
	Title, Barcode string
	// Type is the release's primary type, "Album", "Single" or "EP".
	Type         string
	Year, Tracks int
}

// CatalogueWorksOfPerson lists a person's releases MusicBrainz lacks.
func (p People) CatalogueWorksOfPerson(ctx context.Context, personID int64) ([]CatalogueWork, error) {
	rows, err := librarydb.New(p.store.Read()).ListCatalogueWorksOfPerson(ctx, personID)
	if err != nil {
		return nil, fmt.Errorf("library: catalogue works of person %d: %w", personID, err)
	}
	works := make([]CatalogueWork, len(rows))
	for i, row := range rows {
		works[i] = CatalogueWork{WorkID: row.WorkID, Title: row.Title, Barcode: row.Barcode, Type: row.PrimaryType, Year: int(row.Year), Tracks: int(row.Tracks)}
	}
	return works, nil
}

// CatalogueAlbumsByArtist are the catalogue ids of the releases held of an artist of that name.
func (p People) CatalogueAlbumsByArtist(ctx context.Context, artist string) ([]string, error) {
	ids, err := librarydb.New(p.store.Read()).ListCatalogueAlbumsByArtist(ctx, artist)
	if err != nil {
		return nil, fmt.Errorf("library: catalogue albums by artist: %w", err)
	}
	return ids, nil
}

// ForgetCatalogueSince lets a follow take releases of the other catalogue from any date.
func (p People) ForgetCatalogueSince(ctx context.Context, subscriptionID int64) error {
	err := p.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).DeleteFollowCatalogueSince(ctx, subscriptionID)
	})
	if err != nil {
		return fmt.Errorf("library: take the older releases of follow %d: %w", subscriptionID, err)
	}
	return nil
}

// CatalogueSince is the time from which a follow takes releases MusicBrainz lacks, zero for every one.
func (p People) CatalogueSince(ctx context.Context, subscriptionID int64) (int64, error) {
	since, err := librarydb.New(p.store.Read()).GetFollowCatalogueSince(ctx, subscriptionID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("library: catalogue start of follow %d: %w", subscriptionID, err)
	}
	return since, nil
}
