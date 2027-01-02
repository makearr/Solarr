package music

import (
	"context"
	"errors"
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
	signals := spokenword.Signals{SecondaryTypes: group.SecondaryTypes, Genres: genreNames(group.Genres, group.Tags), Title: group.Title}
	for _, credit := range group.ArtistCredit {
		if credit.MBID == "" {
			continue
		}
		artist, err := m.Provider.Artist(ctx, musicbrainz.PriorityBackfill, credit.MBID)
		if err != nil {
			continue // the album's own signals stand when an artist cannot be read
		}
		signals.ArtistGenres = append(signals.ArtistGenres, genreNames(artist.Genres, nil)...)
		if !spokenword.Classify(signals).Spoken {
			signals.SiblingTitles = append(signals.SiblingTitles, m.siblingTitles(ctx, credit.MBID)...)
		}
	}
	return signals, nil
}

// ArtistSignals implements SpokenSource.
func (m BrainzSpoken) ArtistSignals(ctx context.Context, mbid string) (spokenword.Signals, error) {
	artist, err := m.Provider.Artist(ctx, musicbrainz.PriorityBackfill, mbid)
	if err != nil {
		return spokenword.Signals{}, err
	}
	signals := spokenword.Signals{ArtistGenres: genreNames(artist.Genres, nil)}
	if !spokenword.Classify(signals).Spoken {
		signals.SiblingTitles = m.siblingTitles(ctx, mbid)
	}
	return signals, nil
}

// siblingTitles are the titles of an artist's release groups; an artist whose albums cannot be listed has none.
func (m BrainzSpoken) siblingTitles(ctx context.Context, artistMBID string) []string {
	groups, err := m.Provider.ArtistReleaseGroups(ctx, musicbrainz.PriorityBackfill, artistMBID)
	if err != nil {
		return nil
	}
	titles := make([]string, len(groups))
	for i, group := range groups {
		titles[i] = group.Title
	}
	return titles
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

// RowOptions implements media.RowOptioning through the sources it filters.
func (w WithoutSpokenWord) RowOptions(ctx context.Context, categoryID int64, field media.RowField, query, region string) ([]media.RowOption, error) {
	return media.RowOptionsOf(ctx, w.Inner, categoryID, field, query, region)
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
	verdict, _ := spokenVerdictOf(ctx, w.Source, w.Logger, item)
	return verdict.Spoken
}

// spokenVerdictOf classifies one music recommendation; known is false for an item that is no album or artist or whose signals cannot be read.
func spokenVerdictOf(ctx context.Context, source SpokenSource, logger *slog.Logger, item media.Recommendation) (verdict spokenword.Verdict, known bool) {
	var signals spokenword.Signals
	var err error
	switch item.Provider {
	case ProviderReleaseGroup:
		signals, err = source.ReleaseGroupSignals(ctx, item.ExternalID)
		if signals.Title == "" {
			signals.Title = item.Title
		}
	case ProviderArtist:
		signals, err = source.ArtistSignals(ctx, item.ExternalID)
	default:
		return spokenword.Verdict{}, false
	}
	if err != nil {
		if logger != nil && !errors.Is(err, context.Canceled) {
			logger.Debug("spoken-word check skipped", slog.String("id", item.ExternalID), slog.Any("error", err))
		}
		return spokenword.Verdict{}, false
	}
	return spokenword.Classify(signals), true
}

// SpokenFeeds offers an audiobook library the spoken-word albums the music feeds name, which music libraries drop: the
// same lists, kept to what the one classifier calls spoken, added as audiobooks by their release group.
type SpokenFeeds struct {
	// Inner is the music feeds before the spoken-word filter.
	Inner  media.Recommending
	Source SpokenSource
	// MusicCategory is the music library whose feeds are read, 0 when there is none.
	MusicCategory func() int64
	// Offered says the audiobook library takes them: the Audio drama and Children's ones, else the first.
	Offered func(categoryID int64) bool
	// AddKind is the audiobook type's add kind, and Provider the name it keeps a release group under, so held albums are told.
	AddKind, Provider string
	Logger            *slog.Logger
}

var _ media.Recommending = SpokenFeeds{}

// RecommendationFeeds implements media.Recommending: the music feeds of albums, relabelled as audiobooks.
func (f SpokenFeeds) RecommendationFeeds(ctx context.Context, categoryID int64) ([]media.RecommendationFeed, map[media.RecommendationFeed]string) {
	music := f.MusicCategory()
	if music == 0 || !f.Offered(categoryID) {
		return nil, nil
	}
	usable, unavailable := f.Inner.RecommendationFeeds(ctx, music)
	var feeds []media.RecommendationFeed
	for _, feed := range usable {
		if feed.Kind == AddKindAlbum {
			feed.Kind = f.AddKind
			feeds = append(feeds, feed)
		}
	}
	notes := map[media.RecommendationFeed]string{}
	for feed, reason := range unavailable {
		if feed.Kind == AddKindAlbum {
			feed.Kind = f.AddKind
			notes[feed] = reason
		}
	}
	return feeds, notes
}

// Recommend implements media.Recommending.
func (f SpokenFeeds) Recommend(ctx context.Context, query media.RecommendQuery) ([]media.Recommendation, bool, error) {
	music := f.MusicCategory()
	if music == 0 {
		return nil, false, media.ErrNotWired
	}
	query.CategoryID = music
	query.Feed.Kind = AddKindAlbum
	items, more, err := f.Inner.Recommend(ctx, query)
	if err != nil {
		return nil, more, err
	}
	var spoken []media.Recommendation
	for _, item := range items {
		if item.Provider != ProviderReleaseGroup {
			continue
		}
		verdict, _ := spokenVerdictOf(ctx, f.Source, f.Logger, item)
		if !verdict.Spoken {
			continue
		}
		item.Kind, item.Provider = f.AddKind, f.Provider
		item.Traits.Genres = spokenGenreTraits(verdict)
		spoken = append(spoken, item)
	}
	return spoken, more, nil
}

// ErrSpokenWord is the refusal to add a spoken recording to a music library.
var ErrSpokenWord = media.ErrSpokenWord
