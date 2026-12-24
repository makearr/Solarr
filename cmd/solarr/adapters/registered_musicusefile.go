package adapters

import (
	"errors"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/importing/importjob"
	"github.com/makearr/Solarr/internal/media/music"
)

// MusicTracks is music's reading of a part a file may be used for.
type MusicTracks struct{}

// MediaType implements review.TrackNaming.
func (MusicTracks) MediaType() string { return string(music.MediaType) }

// Place implements review.TrackNaming: MusicBrainz's release before another catalogue's.
func (MusicTracks) Place(detail library.WorkDetail, part library.PartDetail) (importjob.UseFile, error) {
	disc, track, err := music.ParsePartRef(part.Part.MediaRef)
	if err != nil {
		return importjob.UseFile{}, err
	}
	for _, source := range []struct{ album, release string }{
		{music.ProviderReleaseGroup, music.ProviderRelease}, {music.ProviderCatalogueAlbum, music.ProviderCatalogueRelease},
	} {
		for _, external := range detail.ExternalIDs {
			if external.Provider == source.album {
				return importjob.UseFile{
					Provider: source.album, ExternalID: external.ExternalID, ReleaseID: chosenRelease(detail.Editions, source.release), Disc: disc, Track: track,
				}, nil
			}
		}
	}
	return importjob.UseFile{}, errors.New("this album is not matched to a release, so its tracks are not known")
}

// chosenRelease is the release the album's tracks were read from, "" when no edition names one.
func chosenRelease(editions []library.EditionDetail, provider string) string {
	release := ""
	for _, edition := range editions {
		for _, external := range edition.ExternalIDs {
			if external.Provider == provider && (release == "" || edition.Edition.IsDefault == 1) {
				release = external.ExternalID
			}
		}
	}
	return release
}
