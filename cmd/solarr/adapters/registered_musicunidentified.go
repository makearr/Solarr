package adapters

import (
	"context"
	"errors"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// MusicFiles is music's media.PlacingFiles over music.ResolveUnidentified: a file becomes part of the album named.
type MusicFiles struct {
	Unidentified library.Unidentified
	Identity     library.Identity
	Provider     musicbrainz.Provider
	Clock        clock.Clock
}

// PlaceFile implements media.PlacingFiles for music; an album has no groups, so the placement's are not read.
func (a MusicFiles) PlaceFile(
	ctx context.Context, categoryID, mediaObjectID int64, placement media.Placement, wholeFolder bool,
) (workID, resolved int64, err error) {
	ctx = musicbrainz.ForLibrary(ctx, categoryID)
	provider, externalID := placement.Provider, placement.ExternalID
	ids := []int64{mediaObjectID}
	if wholeFolder {
		entry, err := a.Unidentified.Get(ctx, mediaObjectID)
		if err != nil {
			return 0, 0, err
		}
		if ids, err = a.Unidentified.InFolder(ctx, entry.RootFolderID, entry.RelPath); err != nil {
			return 0, 0, err
		}
	}
	for _, id := range ids {
		resolvedWorkID, err := music.ResolveUnidentified(ctx, a.Clock, a.Provider, a.Identity, a.Unidentified,
			id, provider, externalID)
		if err != nil {
			return workID, resolved, translateResolveError(err)
		}
		workID = resolvedWorkID
		resolved++
	}
	return workID, resolved, nil
}

func translateResolveError(err error) error {
	if errors.Is(err, media.ErrUnsupportedProvider) {
		return apiserver.ErrUnsupportedProvider
	}
	return err
}
