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
