package adapters

import (
	"context"
	"errors"
	"log/slog"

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
	// Albums also reads the releases MusicBrainz lacks, which a rematch may name.
	Albums music.AlbumReader
	Clock  clock.Clock
	// Align puts re-pointed files on the album's own tracks.
	Align func(ctx context.Context, workID int64) error
	// Enrich fetches what a newly named album has: its tracklist, artist and cover.
	Enrich func(ctx context.Context)
	Logger *slog.Logger
}

// Rematch implements media.Rematching.
func (a MusicFiles) Rematch(ctx context.Context, categoryID, workID int64, placement media.Placement) (int64, error) {
	ctx = musicbrainz.ForLibrary(ctx, categoryID)
	target, err := music.Rematch(ctx, a.Clock, a.Albums, a.Identity, workID, placement.Provider, placement.ExternalID)
	if err != nil {
		return 0, translateResolveError(err)
	}
	// The files are on the album by now; a tracklist not read yet aligns them later.
	if err := a.Align(ctx, target); err != nil {
		a.Logger.Warn("rematched files not aligned on tracks", slog.Int64("work_id", target), slog.Any("error", err))
	}
	a.Enrich(ctx)
	return target, nil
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
	a.Enrich(ctx)
	return workID, resolved, nil
}

func translateResolveError(err error) error {
	if errors.Is(err, media.ErrUnsupportedProvider) {
		return apiserver.ErrUnsupportedProvider
	}
	return err
}
