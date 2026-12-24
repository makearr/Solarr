package adapters

import (
	"errors"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media/music"
)

// MusicTracks is music's reading of a part a file may be used for.
type MusicTracks struct{}

// MediaType implements review.TrackNaming.
func (MusicTracks) MediaType() string { return string(music.MediaType) }

// Place implements review.TrackNaming: MusicBrainz's release before another catalogue's.
func (MusicTracks) Place(detail library.WorkDetail, part library.PartDetail) (provider, externalID string, disc, track int, err error) {
	disc, track, err = music.ParsePartRef(part.Part.MediaRef)
	if err != nil {
		return "", "", 0, 0, err
	}
	for _, want := range []string{music.ProviderReleaseGroup, music.ProviderCatalogueAlbum} {
		for _, external := range detail.ExternalIDs {
			if external.Provider == want {
				return want, external.ExternalID, disc, track, nil
			}
		}
	}
	return "", "", 0, 0, errors.New("this album is not matched to a release, so its tracks are not known")
}
