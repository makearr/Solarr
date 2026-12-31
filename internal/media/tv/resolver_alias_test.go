package tv_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media/tv"
)

func TestAnAliasPlacesAFolderOnlyWithAnAgreeingYearAndNoSeriesOfThatName(t *testing.T) {
	opened := newLibrary(t)
	series := library.NewSeries(opened)
	add := func(title, ref string, year int64, aliases ...string) int64 {
		result, err := series.Upsert(t.Context(), addNow, library.SeriesWrite{
			Work: library.WorkIdentity{MediaType: tv.MediaType, CanonicalTitle: title, SortTitle: title}, Year: &year,
			IDs: []library.ExternalIDWrite{{Provider: "tvdb", ExternalID: ref}}, Aliases: aliases, AliasSource: "tvmaze",
			Parts: []library.SeriesPartWrite{{MediaRef: "s01:e01", SortKey: "a"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := library.NewDesired(opened).EnsureSeasonItem(t.Context(), library.SeasonRequest{WorkID: result.WorkID, MediaRef: "s01", CategoryID: 1, ProfileID: 1}); err != nil {
			t.Fatal(err)
		}
		return result.WorkID
	}
	harbour := add("Harbour Lights", "1", 2008, "Minato no Akari", "Tide Line")
	tide := add("Tide Line", "2", 2003)
	resolver := tv.Resolver{Reader: library.NewSeriesReader(opened)}
	for label, c := range map[string]struct {
		guess tv.FolderGuess
		want  int64
	}{
		"an alias with its year":             {tv.FolderGuess{Title: "Minato no Akari", Year: 2008}, harbour},
		"an alias of another year":           {tv.FolderGuess{Title: "Minato no Akari", Year: 2001}, 0},
		"an alias without a year":            {tv.FolderGuess{Title: "Minato no Akari"}, 0},
		"a series' own name outranks alias":  {tv.FolderGuess{Title: "Tide Line", Year: 2003}, tide},
		"a named series of another year, no": {tv.FolderGuess{Title: "Tide Line", Year: 2008}, 0},
	} {
		got, ok := resolver.InLibrary(t.Context(), 1, c.guess)
		if got != c.want || ok != (c.want != 0) {
			t.Errorf("%s: got %d %v, want %d", label, got, ok, c.want)
		}
	}
}
