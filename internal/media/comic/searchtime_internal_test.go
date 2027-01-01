package comic

import (
	"context"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/metadata/comicvine"
	"github.com/makearr/Solarr/internal/metadata/gcd"
)

// gcdAskingFirst answers only once ComicVine has been asked too, which sources asked one after the other never do.
type gcdAskingFirst struct {
	pagedGCD
	other chan struct{}
}

func (g gcdAskingFirst) SearchSeries(ctx context.Context, name string, page int) ([]gcd.Series, bool, error) {
	select {
	case <-g.other:
	case <-ctx.Done():
		return nil, false, ctx.Err()
	}
	return g.pagedGCD.SearchSeries(ctx, name, page)
}

type comicVineTelling struct {
	fakeComicVine
	asked chan struct{}
}

func (c comicVineTelling) SearchSeries(context.Context, string, int) ([]comicvine.Series, error) {
	close(c.asked)
	return nil, nil
}

func TestASeriesSearchAsksItsSourcesAtOnceAndStopsPastTheTitle(t *testing.T) {
	var read []int
	asked := make(chan struct{})
	pages := [][]gcd.Series{
		{{ID: 1, Name: "Lantern"}, {ID: 2, Name: "The Lantern"}},
		{{ID: 3, Name: "Lantern"}, {ID: 4, Name: "Lantern Annual"}},
		{{ID: 5, Name: "Lantern Tales"}},
	}
	service := comicService(t, Sources{GCD: gcdAskingFirst{pagedGCD{read: &read, pages: pages}, asked}, ComicVine: comicVineTelling{asked: asked}})
	service.ProvidersOf = func(int64) []string { return []string{settings.ComicSourceGCD, settings.ComicSourceComicVine} }
	found, err := service.Search(t.Context(), 1, "Lantern", 0)
	if err != nil || len(found) != 4 || !slices.Equal(read, []int{1, 2}) {
		t.Errorf("found %d series after pages %v, error %v; want the four of pages 1 and 2", len(found), read, err)
	}
}

func TestMoreReadsTheLaterPagesOfLongerNames(t *testing.T) {
	pages := [][]gcd.Series{{{ID: 1, Name: "Wanted Tales"}, {ID: 2, Name: "Wanted Tales Annual"}}, {{ID: 3, Name: "More Wanted Tales"}}}
	for limit, want := range map[int][]string{firstLook: {"Wanted Tales", "Wanted Tales Annual"}, 2 * firstLook: {"Wanted Tales", "Wanted Tales Annual", "More Wanted Tales"}} {
		var read []int
		service := Service{Sources: Sources{GCD: pagedGCD{read: &read, pages: pages}}, ProvidersOf: func(int64) []string { return []string{settings.ComicSourceGCD} }}
		found, err := service.Search(t.Context(), 1, "Wanted Tales", limit)
		var titles []string
		for _, one := range found {
			titles = append(titles, one.Title)
		}
		if err != nil || !slices.Equal(titles, want) {
			t.Errorf("limit %d: %q, %v; want %q", limit, titles, err, want)
		}
	}
}
