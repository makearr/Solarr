package music

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// pseudoRelease is MusicBrainz's status of a tracklist that only translates or transliterates another.
const pseudoRelease = "pseudo-release"

// NameReader answers the names a style prefers for a work.
type NameReader interface {
	Of(ctx context.Context, workID int64, style string) (library.PreferredNames, error)
}

// preferredNames is nothing for the original style, without a reader or for an album not known yet.
func preferredNames(ctx context.Context, reader NameReader, workID int64, style string) (library.PreferredNames, error) {
	if reader == nil || workID == 0 || !otherNames(style) {
		return library.PreferredNames{}, nil
	}
	return reader.Of(ctx, workID, style)
}

func otherNames(style string) bool {
	return style == settings.NamesEnglish || style == settings.NamesRomanised
}

// translates says a pseudo release's tracklist is of the style: English in any script, or another language in Latin.
func translates(release musicbrainz.Release, style string) bool {
	if release.Status != pseudoRelease {
		return false
	}
	if style == settings.NamesEnglish {
		return release.Language == "eng"
	}
	return release.Script == "Latn" && release.Language != "eng"
}

// titlesOf reads the album and track titles of the pseudo release naming most recordings, ties to the lowest id.
func titlesOf(releases []musicbrainz.Release, style string) (string, map[string]string) {
	var album, chosen string
	var tracks map[string]string
	for _, release := range releases {
		if !translates(release, style) {
			continue
		}
		titles := map[string]string{}
		for _, medium := range release.Media {
			for _, track := range medium.Tracks {
				if track.RecordingMBID != "" && track.Title != "" {
					titles[track.RecordingMBID] = track.Title
				}
			}
		}
		if chosen == "" || len(titles) > len(tracks) || (len(titles) == len(tracks) && release.MBID < chosen) {
			album, chosen, tracks = release.Title, release.MBID, titles
		}
	}
	return album, tracks
}

// aliasOf is the artist's alias of the style, a primary one first; empty where MusicBrainz marks none.
func aliasOf(aliases []musicbrainz.LocalisedName, style string) string {
	matching := slices.DeleteFunc(slices.Clone(aliases), func(alias musicbrainz.LocalisedName) bool {
		if style == settings.NamesEnglish {
			return alias.Locale != "en" && !strings.HasPrefix(alias.Locale, "en_")
		}
		return !strings.HasSuffix(alias.Locale, "_Latn")
	})
	slices.SortStableFunc(matching, func(a, b musicbrainz.LocalisedName) int {
		rank := func(alias musicbrainz.LocalisedName) int {
			if alias.Primary {
				return 0
			}
			return 1
		}
		return cmp.Compare(rank(a), rank(b))
	})
	if len(matching) == 0 {
		return ""
	}
	return matching[0].Name
}

// NameSource answers an album's releases and an artist's aliases.
type NameSource interface {
	Releases(ctx context.Context, priority musicbrainz.Priority, releaseGroupMBID string) ([]musicbrainz.Release, error)
	Artist(ctx context.Context, priority musicbrainz.Priority, mbid string) (musicbrainz.Artist, error)
}

// NameFetch asks, once per album and style, for the names of the libraries that want other than the original ones.
type NameFetch struct {
	Store  library.NamesStore
	Source NameSource
	Clock  clock.Clock
	Logger *slog.Logger
}

// run takes up where the last one stopped: at most recordingCreditsPerRun albums.
func (f NameFetch) run(ctx context.Context, roots []TagRoot) error {
	byStyle := map[string][]int64{}
	for _, root := range roots {
		if otherNames(root.Options.Names) {
			byStyle[root.Options.Names] = append(byStyle[root.Options.Names], root.ID)
		}
	}
	asked, failures := 0, 0
	for _, style := range []string{settings.NamesEnglish, settings.NamesRomanised} {
		if len(byStyle[style]) == 0 {
			continue
		}
		for after := int64(0); asked < recordingCreditsPerRun; {
			works, err := f.Store.ToAsk(ctx, library.NamesAskedOf{GroupProvider: ProviderReleaseGroup, ArtistProvider: ProviderArtist, ArtistRole: CreditRoleArtist},
				style, byStyle[style], after, recordingCreditsPage)
			if err != nil {
				return err
			}
			if len(works) == 0 {
				break
			}
			for _, work := range works {
				after = work.WorkID
				if asked >= recordingCreditsPerRun {
					break
				}
				names, err := f.ask(ctx, work, style)
				if err != nil {
					if failures++; ctx.Err() != nil || failures >= recordingCreditsFailures {
						return fmt.Errorf("music: preferred names: %w", err)
					}
					f.Logger.WarnContext(ctx, "names not read", slog.String("release_group", work.ReleaseGroup), slog.Any("error", err))
					continue
				}
				failures = 0
				if err := f.Store.Answer(ctx, work.WorkID, style, names, f.Clock.Now().Unix()); err != nil {
					return err
				}
				asked++
			}
		}
	}
	return nil
}

// ask reads one album's names; one equal to the album's own is not another name.
func (f NameFetch) ask(ctx context.Context, work library.NamesToAsk, style string) (library.PreferredNames, error) {
	releases, err := f.Source.Releases(ctx, musicbrainz.PriorityBackfill, work.ReleaseGroup)
	if err != nil && !errors.Is(err, musicbrainz.ErrNotFound) {
		return library.PreferredNames{}, err
	}
	var names library.PreferredNames
	names.Album, names.Tracks = titlesOf(releases, style)
	if names.Album == work.Title {
		names.Album = ""
	}
	if work.ArtistID == "" {
		return names, nil
	}
	artist, err := f.Source.Artist(ctx, musicbrainz.PriorityBackfill, work.ArtistID)
	if err != nil && !errors.Is(err, musicbrainz.ErrNotFound) {
		return library.PreferredNames{}, err
	}
	if alias := aliasOf(artist.Localised, style); alias != artist.Name {
		names.Artist = alias
	}
	return names, nil
}

// preferDetail is the work as the names have it, for naming: the stored work is not touched.
func preferDetail(detail library.WorkDetail, names library.PreferredNames) library.WorkDetail {
	if names.Album != "" {
		detail.Work.CanonicalTitle, detail.Work.SortTitle = names.Album, library.SortTitle(names.Album)
	}
	if names.Artist != "" {
		detail.Credits = slices.Clone(detail.Credits)
		for i, credit := range detail.Credits {
			if credit.Role == CreditRoleArtist {
				detail.Credits[i].PersonName = names.Artist
				break
			}
		}
	}
	if len(names.Tracks) > 0 {
		detail.Parts = slices.Clone(detail.Parts)
		for i, part := range detail.Parts {
			if name := names.Tracks[RecordingOf(part)]; name != "" {
				detail.Parts[i].Part.Title.String, detail.Parts[i].Part.Title.Valid = name, true
			}
		}
	}
	return detail
}

// RecordingOf is a part's MusicBrainz recording id, empty without one.
func RecordingOf(part library.PartDetail) string {
	for _, id := range part.ExternalIDs {
		if id.Provider == ProviderRecording {
			return id.ExternalID
		}
	}
	return ""
}
