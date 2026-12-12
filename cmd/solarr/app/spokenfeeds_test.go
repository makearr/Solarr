package app

import (
	"context"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/media"
)

func TestSpokenWordLibrary_TheKindsMadeForItTakeItElseTheFirstLibrary(t *testing.T) {
	general := settings.Category{ID: 1, MediaType: "audiobook"}
	drama := settings.Category{ID: 2, MediaType: "audiobook", Kind: "audio_drama"}
	kids := settings.Category{ID: 3, MediaType: "audiobook", Kind: "kids"}
	second := settings.Category{ID: 4, MediaType: "audiobook"}
	podcasts := settings.Category{ID: 5, MediaType: "audiobook", Kind: "podcasts"}
	unsearched := func(category settings.Category) bool { return category.Kind == "podcasts" }
	cases := []struct {
		name       string
		categories []settings.Category
		id         int64
		want       bool
	}{
		{"the audio drama library", []settings.Category{general, drama, kids}, 2, true},
		{"the children's library", []settings.Category{general, drama, kids}, 3, true},
		{"the general one when others exist", []settings.Category{general, drama}, 1, false},
		{"the first one when none is made for it", []settings.Category{general, second}, 1, true},
		{"a podcast library is never the first one", []settings.Category{podcasts, general}, 5, false},
		{"the library after a podcast library is the first one", []settings.Category{podcasts, general}, 1, true},
		{"not the second one", []settings.Category{general, second}, 4, false},
	}
	for _, c := range cases {
		if got := spokenWordLibrary(c.categories, "audiobook", c.id, unsearched); got != c.want {
			t.Errorf("%s: = %v, want %v", c.name, got, c.want)
		}
	}
}

type fixedFeeds struct{}

func (fixedFeeds) RecommendationFeeds(context.Context, int64) ([]media.RecommendationFeed, map[media.RecommendationFeed]string) {
	return []media.RecommendationFeed{{Type: media.RecommendTrending, Kind: "audiobook"}}, nil
}

func (fixedFeeds) Recommend(context.Context, media.RecommendQuery) ([]media.Recommendation, bool, error) {
	return nil, false, nil
}

func TestSearchedLibrariesOnly_ALibraryThatOnlyReadsDiskIsOfferedNoFeed(t *testing.T) {
	categories := map[int64]settings.Category{
		1: {ID: 1, MediaType: "audiobook"},
		2: {ID: 2, MediaType: "audiobook", Kind: "podcasts"},
	}
	gate := searchedLibrariesOnly{
		inner:      fixedFeeds{},
		category:   func(id int64) (settings.Category, bool) { category, found := categories[id]; return category, found },
		unsearched: func(category settings.Category) bool { return category.Kind == "podcasts" },
	}
	for id, want := range map[int64]int{1: 1, 2: 0} {
		if feeds, _ := gate.RecommendationFeeds(t.Context(), id); len(feeds) != want {
			t.Errorf("library %d is offered %d feeds, want %d", id, len(feeds), want)
		}
	}
}
