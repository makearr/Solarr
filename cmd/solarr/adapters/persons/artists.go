package persons

import (
	"cmp"
	"context"
	"fmt"

	"github.com/makearr/Solarr/cmd/solarr/adapters/settingsview"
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
	// RootPaths answers the root folders' paths by id, for a filter on a file's path; nil matches none.
	RootPaths func() map[int64]string
	Now       func() int64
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
			RootPaths: a.rootPaths(),
			Visible:   filter.CategoryIDs, Roles: []string{role}, NameContains: filter.NameContains, Monitored: filter.Monitored, Where: where,
			Desc: filter.Descending, FavoriteUserID: filter.FavoriteUserID, Status: filter.Status, Now: settingsview.Instant(a.Now),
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

func (a Artists) rootPaths() map[int64]string {
	if a.RootPaths == nil {
		return nil
	}
	return a.RootPaths()
}
