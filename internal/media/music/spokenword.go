package music

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/makearr/Solarr/internal/identify/spokenword"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
)

// SpokenSource answers what MusicBrainz says of an album or an artist, for the one spoken-word classifier.
type SpokenSource interface {
	// ReleaseGroupSignals reads the release group's secondary types and genres and its credited artists' genres.
	ReleaseGroupSignals(ctx context.Context, mbid string) (spokenword.Signals, error)
	// ArtistSignals reads the artist's genres.
	ArtistSignals(ctx context.Context, mbid string) (spokenword.Signals, error)
}

// BrainzSpoken is SpokenSource over the cached MusicBrainz provider.
type BrainzSpoken struct {
	Provider musicbrainz.Provider
}

func genreNames(genres []musicbrainz.Genre, tags []musicbrainz.Genre) []string {
	names := make([]string, 0, len(genres)+len(tags))
	for _, genre := range append(append([]musicbrainz.Genre(nil), genres...), tags...) {
		names = append(names, genre.Name)
	}
	return names
}

// ReleaseGroupSignals implements SpokenSource.
func (m BrainzSpoken) ReleaseGroupSignals(ctx context.Context, mbid string) (spokenword.Signals, error) {
	group, _, err := m.Provider.Album(ctx, musicbrainz.PriorityBackfill, mbid, "")
	if err != nil {
		return spokenword.Signals{}, err
	}
	signals := spokenword.Signals{SecondaryTypes: group.SecondaryTypes, Genres: genreNames(group.Genres, group.Tags)}
	for _, credit := range group.ArtistCredit {
		if credit.MBID == "" {
			continue
		}
		artist, err := m.Provider.Artist(ctx, musicbrainz.PriorityBackfill, credit.MBID)
		if err != nil {
			continue // the album's own signals stand when an artist cannot be read
		}
		signals.ArtistGenres = append(signals.ArtistGenres, genreNames(artist.Genres, nil)...)
	}
	return signals, nil
}

// ArtistSignals implements SpokenSource.
func (m BrainzSpoken) ArtistSignals(ctx context.Context, mbid string) (spokenword.Signals, error) {
	artist, err := m.Provider.Artist(ctx, musicbrainz.PriorityBackfill, mbid)
	if err != nil {
		return spokenword.Signals{}, err
	}
	return spokenword.Signals{ArtistGenres: genreNames(artist.Genres, nil)}, nil
}

// WithoutSpokenWord drops audio dramas and audiobooks from every music feed: they are not music, and an audiobook
// library is where they belong. An item whose signals cannot be read stays.
type WithoutSpokenWord struct {
	Inner  media.Recommending
	Source SpokenSource
	Logger *slog.Logger
}

var _ media.Recommending = WithoutSpokenWord{}

// RecommendationFeeds implements media.Recommending.
func (w WithoutSpokenWord) RecommendationFeeds(ctx context.Context, categoryID int64) ([]media.RecommendationFeed, map[media.RecommendationFeed]string) {
	return w.Inner.RecommendationFeeds(ctx, categoryID)
}

// Recommend implements media.Recommending.
func (w WithoutSpokenWord) Recommend(ctx context.Context, query media.RecommendQuery) ([]media.Recommendation, bool, error) {
	items, more, err := w.Inner.Recommend(ctx, query)
	if err != nil {
		return nil, more, err
	}
	kept := items[:0:0]
	for _, item := range items {
		if w.isSpoken(ctx, item) {
			continue
		}
		kept = append(kept, item)
	}
	return kept, more, nil
}

func (w WithoutSpokenWord) isSpoken(ctx context.Context, item media.Recommendation) bool {
	var signals spokenword.Signals
	var err error
	switch item.Provider {
	case ProviderReleaseGroup:
		signals, err = w.Source.ReleaseGroupSignals(ctx, item.ExternalID)
	case ProviderArtist:
		signals, err = w.Source.ArtistSignals(ctx, item.ExternalID)
	default:
		return false
	}
	if err != nil {
		if w.Logger != nil && !errors.Is(err, context.Canceled) {
			w.Logger.Debug("spoken-word check skipped", slog.String("id", item.ExternalID), slog.Any("error", err))
		}
		return false
	}
	return spokenword.Classify(signals).Spoken
}

// ErrSpokenWord is the refusal to add a spoken recording to a music library.
var ErrSpokenWord = fmt.Errorf("%w: it is spoken word (an audio drama or audiobook), not music; add it to an audiobook library", media.ErrInvalidAdd)
