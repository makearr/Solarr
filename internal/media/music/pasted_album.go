package music

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
)

// pastedAlbumPattern is a pasted MusicBrainz address or bare id: the whole query, so a title is never read as one.
var pastedAlbumPattern = regexp.MustCompile(`^(?:(?:https?://)?(?:beta\.)?musicbrainz\.org/(release-group|release)/)?` +
	`([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})/?(?:[?#].*)?$`)

// pastedCataloguePattern is a pasted Deezer album address, again the whole query.
var pastedCataloguePattern = regexp.MustCompile(`^(?:https?://)?(?:www\.)?deezer\.com/(?:[a-z]{2}(?:-[a-z]{2})?/)?album/([0-9]+)/?(?:[?#].*)?$`)

// linkedCatalogueAlbum is the release a Deezer address names, none when that catalogue knows no such one or is off.
func (a Adder) linkedCatalogueAlbum(ctx context.Context, number string) ([]media.AddCandidate, error) {
	id := deezerPrefix + number
	group, _, err := a.Catalogue.Album(ctx, id)
	if errors.Is(err, musicbrainz.ErrNotFound) {
		return []media.AddCandidate{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("deezer: %w", err)
	}
	held, err := a.Identity.WorksByExternalIDs(ctx, ProviderCatalogueAlbum, []string{id})
	if err != nil {
		return nil, err
	}
	return []media.AddCandidate{{
		Kind: AddKindAlbum, Provider: ProviderCatalogueAlbum, ExternalID: id, Title: group.Title,
		Subtitle: creditNames(group.ArtistCredit), Year: partialDateYear(group.FirstReleaseDate), LibraryID: held[id],
	}}, nil
}

// pastedAlbum reads a query that names one album: kind is "release-group", "release", or "" for a bare id.
func pastedAlbum(query string) (kind, id string, found bool) {
	parts := pastedAlbumPattern.FindStringSubmatch(strings.ToLower(strings.TrimSpace(query)))
	if parts == nil {
		return "", "", false
	}
	return parts[1], parts[2], true
}

// linkedAlbum is the one album a pasted address or id names, none when MusicBrainz knows no such one.
func (a Adder) linkedAlbum(ctx context.Context, kind, id string) ([]media.AddCandidate, error) {
	var group musicbrainz.ReleaseGroup
	groupID, err := id, musicbrainz.ErrNotFound
	if kind != "release" {
		group, _, err = a.Provider.Album(ctx, musicbrainz.PriorityInteractive, groupID, "")
	}
	// A bare id may be a release's.
	if kind != "release-group" && errors.Is(err, musicbrainz.ErrNotFound) {
		if groupID, err = a.Provider.ReleaseGroupOf(ctx, musicbrainz.PriorityInteractive, id); err == nil {
			group, _, err = a.Provider.Album(ctx, musicbrainz.PriorityInteractive, groupID, "")
		}
	}
	if errors.Is(err, musicbrainz.ErrNotFound) {
		return []media.AddCandidate{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("musicbrainz: %w", err)
	}
	held, err := a.Identity.WorksByExternalIDs(ctx, ProviderReleaseGroup, []string{group.MBID})
	if err != nil {
		return nil, err
	}
	return []media.AddCandidate{{
		Kind: AddKindAlbum, Provider: ProviderReleaseGroup, ExternalID: group.MBID, Title: group.Title,
		Subtitle: creditNames(group.ArtistCredit), Year: partialDateYear(group.FirstReleaseDate), LibraryID: held[group.MBID],
	}}, nil
}
