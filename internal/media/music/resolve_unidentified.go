package music

import (
	"context"
	"fmt"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// ErrUnsupportedProvider is only ProviderReleaseGroup is wired, the only provider chain candidates carry into the queue.
var ErrUnsupportedProvider = media.ErrUnsupportedProvider

// ResolveUnidentified is section 21.3's manual resolve: fetch the picked candidate's title, resolve or create the work, link the root and clear the queue entry, at confidence 1.0 (a human chose); like SearchIdentifier it attempts no edition or tracklist alignment.
func ResolveUnidentified(
	ctx context.Context, cl clock.Clock, provider musicbrainz.Provider,
	identity library.Identity, unidentified library.Unidentified,
	mediaObjectID int64, extProvider, externalID string,
) (workID int64, err error) {
	if extProvider != ProviderReleaseGroup {
		return 0, fmt.Errorf("%w: %q", ErrUnsupportedProvider, extProvider)
	}

	entry, err := unidentified.Get(ctx, mediaObjectID)
	if err != nil {
		return 0, fmt.Errorf("music: resolve unidentified: %w", err)
	}

	releaseGroup, _, err := provider.Album(ctx, musicbrainz.PriorityInteractive, externalID, "")
	if err != nil {
		return 0, fmt.Errorf("music: resolve unidentified: musicbrainz: %w", err)
	}

	// MusicBrainz answers a merged id with the album it became, which the library may hold already.
	if releaseGroup.MBID != "" {
		externalID = releaseGroup.MBID
	}
	workIDs, err := identity.ResolveWorks(ctx, cl.Now(), []library.WorkLink{{
		Provider: extProvider, ExternalID: externalID, Confidence: 1.0,
		Work: library.WorkIdentity{
			MediaType: "music", CanonicalTitle: releaseGroup.Title, SortTitle: library.SortTitle(releaseGroup.Title),
			Subtype: releaseGroup.PrimaryType,
		},
		RootFolderID: entry.RootFolderID, MediaObjectID: mediaObjectID,
	}})
	if err != nil {
		return 0, fmt.Errorf("music: resolve unidentified: %w", err)
	}
	workID = workIDs[0]
	if _, err := identity.LeaveUnverified(ctx, []int64{mediaObjectID}); err != nil {
		return 0, fmt.Errorf("music: resolve unidentified: %w", err)
	}
	if err := unidentified.RecordManual(ctx, mediaObjectID, workID, cl.Now().Unix()); err != nil {
		return 0, fmt.Errorf("music: resolve unidentified: %w", err)
	}

	if err := unidentified.Clear(ctx, []int64{mediaObjectID}); err != nil {
		return 0, fmt.Errorf("music: resolve unidentified: clear queue entry: %w", err)
	}
	return workID, nil
}

// ErrNotThisAlbum is a rematch of a work that holds no files.
var ErrNotThisAlbum = media.Refusal("music: that album holds no files")

// AlbumReader reads one album from the metadata source.
type AlbumReader interface {
	Album(ctx context.Context, priority musicbrainz.Priority, releaseGroupMBID, releaseMBID string) (musicbrainz.ReleaseGroup, musicbrainz.Release, error)
}

// Rematch is "Fix a wrong match": the files of one work become the album a person names. The album is read first, so an
// unknown id or a source that is down changes nothing.
func Rematch(
	ctx context.Context, cl clock.Clock, provider AlbumReader, identity library.Identity,
	workID int64, extProvider, externalID string,
) (int64, error) {
	// A catalogue release goes by its own provider, so an id is never read as the other source's.
	if extProvider != albumExternalID(externalID, 1).Provider {
		return 0, fmt.Errorf("%w: %q", ErrUnsupportedProvider, extProvider)
	}
	releaseGroup, _, err := provider.Album(ctx, musicbrainz.PriorityInteractive, externalID, "")
	if err != nil {
		return 0, fmt.Errorf("music: rematch: musicbrainz: %w", err)
	}
	// MusicBrainz answers a merged id with the album it became, which the library may hold already.
	if releaseGroup.MBID != "" {
		externalID = releaseGroup.MBID
	}
	files, err := identity.WorkFileRoots(ctx, workID)
	if err != nil {
		return 0, fmt.Errorf("music: rematch: %w", err)
	}
	if len(files) == 0 {
		return 0, ErrNotThisAlbum
	}
	links := make([]library.WorkLink, len(files))
	for index, file := range files {
		links[index] = library.WorkLink{
			Provider: extProvider, ExternalID: externalID, Confidence: 1.0,
			Work: library.WorkIdentity{
				MediaType: "music", CanonicalTitle: releaseGroup.Title, SortTitle: library.SortTitle(releaseGroup.Title),
				Subtype: releaseGroup.PrimaryType,
			},
			RootFolderID: file.RootFolderID, MediaObjectID: file.MediaObjectID,
		}
	}
	target, err := identity.RepointFiles(ctx, cl.Now(), workID, links)
	if err != nil {
		return 0, fmt.Errorf("music: rematch: %w", err)
	}
	return target, nil
}
