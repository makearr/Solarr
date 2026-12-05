package music_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/identify/spokenword"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/music"
)

type fakeRecommending struct{ items []media.Recommendation }

func (fakeRecommending) RecommendationFeeds(context.Context, int64) ([]media.RecommendationFeed, map[media.RecommendationFeed]string) {
	return nil, nil
}

func (f fakeRecommending) Recommend(context.Context, media.RecommendQuery) ([]media.Recommendation, bool, error) {
	return f.items, true, nil
}

type fakeSpoken struct {
	albums  map[string]spokenword.Signals
	artists map[string]spokenword.Signals
}

func (f fakeSpoken) ReleaseGroupSignals(_ context.Context, mbid string) (spokenword.Signals, error) {
	signals, found := f.albums[mbid]
	if !found {
		return spokenword.Signals{}, errors.New("unreachable")
	}
	return signals, nil
}

func (f fakeSpoken) ArtistSignals(_ context.Context, mbid string) (spokenword.Signals, error) {
	return f.artists[mbid], nil
}

func TestWithoutSpokenWord_DropsAudioDramasAndTheirArtistsFromAnyFeedAndKeepsWhatItCannotRead(t *testing.T) {
	item := func(provider, id string) media.Recommendation {
		return media.Recommendation{Provider: provider, ExternalID: id, Title: id}
	}
	inner := fakeRecommending{items: []media.Recommendation{
		item(music.ProviderReleaseGroup, "songs"), item(music.ProviderReleaseGroup, "drama"), item(music.ProviderReleaseGroup, "unknown"),
		{Provider: music.ProviderReleaseGroup, ExternalID: "numbered", Title: "Folge 7: Der Schatz"},
		item(music.ProviderArtist, "singer"), item(music.ProviderArtist, "narrator"), item("tmdb", "elsewhere"),
	}}
	filter := music.WithoutSpokenWord{Inner: inner, Source: fakeSpoken{
		albums: map[string]spokenword.Signals{
			"songs":    {Genres: []string{"rock"}},
			"drama":    {SecondaryTypes: []string{"Audio drama"}},
			"numbered": {Genres: []string{"pop"}},
		},
		artists: map[string]spokenword.Signals{"singer": {ArtistGenres: []string{"pop"}}, "narrator": {ArtistGenres: []string{"audio play"}}},
	}}
	got, more, err := filter.Recommend(t.Context(), media.RecommendQuery{})
	if err != nil || !more {
		t.Fatalf("Recommend = %v, %v", more, err)
	}
	var ids []string
	for _, one := range got {
		ids = append(ids, one.ExternalID)
	}
	if want := []string{"songs", "unknown", "singer", "elsewhere"}; !reflect.DeepEqual(ids, want) {
		t.Errorf("kept %v, want %v", ids, want)
	}
}

type chartFeeds struct{ items []media.Recommendation }

var chartFeed = media.RecommendationFeed{Type: media.RecommendTrending, Kind: music.AddKindAlbum, Source: "Charts", SourceKey: "charts"}

func (chartFeeds) RecommendationFeeds(context.Context, int64) ([]media.RecommendationFeed, map[media.RecommendationFeed]string) {
	artists := media.RecommendationFeed{Type: media.RecommendTrending, Kind: music.AddKindArtist, Source: "Charts", SourceKey: "charts"}
	return []media.RecommendationFeed{chartFeed, artists}, nil
}

func (f chartFeeds) Recommend(_ context.Context, query media.RecommendQuery) ([]media.Recommendation, bool, error) {
	if query.CategoryID != 5 || query.Feed != chartFeed {
		return nil, false, errors.New("asked the wrong library or feed")
	}
	return f.items, false, nil
}

func TestSpokenFeeds_OffersTheSpokenAlbumsOfTheMusicChartsAsAudiobooks(t *testing.T) {
	feeds := music.SpokenFeeds{
		Inner: chartFeeds{items: []media.Recommendation{
			{Provider: music.ProviderReleaseGroup, ExternalID: "songs", Title: "Songs"},
			{Provider: music.ProviderReleaseGroup, ExternalID: "kids", Title: "Folge 3: Der Wald", Kind: music.AddKindAlbum},
			{Provider: music.ProviderArtist, ExternalID: "narrator", Title: "Narrator"},
		}},
		Source:        fakeSpoken{albums: map[string]spokenword.Signals{"songs": {Genres: []string{"rock"}}, "kids": {Genres: []string{"Kinder"}, Title: "Folge 3: Der Wald"}}},
		MusicCategory: func() int64 { return 5 }, Offered: func(id int64) bool { return id == 9 }, AddKind: "audiobook", Provider: "musicbrainz:release-group:audiobook",
	}
	usable, _ := feeds.RecommendationFeeds(t.Context(), 9)
	want := media.RecommendationFeed{Type: media.RecommendTrending, Kind: "audiobook", Source: "Charts", SourceKey: "charts"}
	if !reflect.DeepEqual(usable, []media.RecommendationFeed{want}) {
		t.Fatalf("feeds = %+v, want only the album list as an audiobook one", usable)
	}
	if other, _ := feeds.RecommendationFeeds(t.Context(), 10); len(other) != 0 {
		t.Errorf("a library that is not offered them got %+v", other)
	}
	got, _, err := feeds.Recommend(t.Context(), media.RecommendQuery{CategoryID: 9, Feed: want})
	if err != nil {
		t.Fatal(err)
	}
	wantItems := []media.Recommendation{{Provider: "musicbrainz:release-group:audiobook", ExternalID: "kids", Title: "Folge 3: Der Wald", Kind: "audiobook", Traits: media.Traits{Genres: []string{"Drama", "Radio Play", "Children's"}}}}
	if !reflect.DeepEqual(got, wantItems) {
		t.Errorf("items = %+v, want %+v", got, wantItems)
	}
}
