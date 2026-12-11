package adapters

import (
	"cmp"
	"context"
	"fmt"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/platform/listfilter"
)

// artistCreditRole mirrors music.CreditRoleArtist because internal/db/library cannot import internal/media/music.
const artistCreditRole = "artist"

// Artists satisfies apiserver.LibraryArtistsReader over library.People.
type Artists struct {
	People library.People
	// Now is the clock the "not yet released" status is read at.
	Now func() int64
}

func (a Artists) ListLibraryArtists(
	ctx context.Context, filter apiserver.ArtistsFilter, cursor apiserver.ArtistsCursor, pageSize int,
) ([]apiserver.ArtistRow, error) {
	role := cmp.Or(filter.Role, artistCreditRole)
	where, err := listfilter.Parse(filter.Where, library.PersonFields([]string{role}))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", apiserver.ErrInvalidChoice, err)
	}
	rows, err := a.People.List(ctx,
		library.PeopleFilter{
			Visible: filter.CategoryIDs, Roles: []string{role}, NameContains: filter.NameContains, Monitored: filter.Monitored, Where: where,
			Desc: filter.Descending, FavoriteUserID: filter.FavoriteUserID, Status: filter.Status, Now: instant(a.Now),
		},
		library.PeopleCursor{Name: cursor.SortName, ID: cursor.ID, Set: cursor.SortName != "" || cursor.ID != 0}, pageSize)
	if err != nil {
		return nil, err
	}

	views := make([]apiserver.ArtistRow, len(rows))
	for index, row := range rows {
		views[index] = apiserver.ArtistRow{
			ID: row.ID, Name: row.Name, SortName: row.SortName,
			AlbumsWanted: row.Wanted, AlbumsComplete: row.Complete,
			Downloading: row.Downloading,
		}
	}
	return views, nil
}

// instant reads a unix-seconds clock; a reader built without one asks for nothing time-dependent.
func instant(now func() int64) int64 {
	if now == nil {
		return 0
	}
	return now()
}
