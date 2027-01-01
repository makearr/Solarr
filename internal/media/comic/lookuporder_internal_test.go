package comic

import (
	"context"
	"slices"
	"strconv"
	"testing"

	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/comicvine"
)

// alphabetical lists its hits by their names, the series asked for behind the others.
type alphabetical struct{ fakeComicVine }

func (alphabetical) SearchSeries(context.Context, string, int) ([]comicvine.Series, error) {
	var out []comicvine.Series
	for i, name := range []string{"100% Harbour : Night-Owl", "Amazing Night-Owl", "Night-Owl", "Night-Owl 2099"} {
		out = append(out, comicvine.Series{ID: i + 1, Name: name})
	}
	return out, nil
}

// The series of the very name comes first and is not lost behind the limit; every hit stays in an unlimited answer.
func TestLookup_PutsTheSeriesOfTheNameBeforeTheSourcesOwnOrder(t *testing.T) {
	source := catalogSource{service: comicService(t, Sources{ComicVine: alphabetical{}})}
	for limit, want := range map[int][]string{
		0: {"Night-Owl", "Night-Owl 2099", "100% Harbour : Night-Owl", "Amazing Night-Owl"},
		2: {"Night-Owl", "Night-Owl 2099"},
	} {
		found, err := source.Lookup(t.Context(), media.AddLookup{CategoryID: 1, Query: "Night Owl", Limit: limit})
		if err != nil {
			t.Fatal(err)
		}
		var titles []string
		for _, candidate := range found {
			titles = append(titles, candidate.Title)
		}
		if !slices.Equal(titles, want) {
			t.Errorf("limit %s: titles = %q, want %q", strconv.Itoa(limit), titles, want)
		}
	}
}
