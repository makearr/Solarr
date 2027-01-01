package comic

import (
	"context"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/metadata/gcd"
	"github.com/makearr/Solarr/internal/metadata/metron"
)

type literalGCD struct {
	fakeGCD
	language string
}

func (l literalGCD) SearchSeries(_ context.Context, name string, _ int) ([]gcd.Series, bool, error) {
	if name != "Kaiju no Uta" {
		return nil, false, nil
	}
	return []gcd.Series{{ID: 9, Name: "Kaiju no Uta", Language: l.language, YearBegan: 2015}}, false, nil
}

type literalMetron struct{ MetronSource }

func (literalMetron) Configured() bool { return true }

func (literalMetron) SearchSeries(_ context.Context, query string, _ int) ([]metron.Series, error) {
	if query != "Kaiju no Uta" {
		return nil, nil
	}
	return []metron.Series{{ID: 9, Name: "Kaiju no Uta", YearBegan: 2015}}, nil
}

func TestAListedSeriesBeatsALiteralOneOnlyInAStatedUnwantedLanguage(t *testing.T) {
	both := []string{ProviderComicVine + ":7", ProviderGCD + ":9"}
	for _, tc := range []struct {
		name      string
		literal   Sources
		languages []string
		ids       []string
		listed    bool
	}{
		{name: "unwanted", literal: Sources{GCD: literalGCD{language: "de"}}, languages: []string{"en"}, ids: []string{ProviderComicVine + ":7"}, listed: true},
		{name: "wanted", literal: Sources{GCD: literalGCD{language: "de"}}, languages: []string{"en", "de"}, ids: both},
		{name: "no language stated", literal: Sources{GCD: literalGCD{}}, languages: []string{"en"}, ids: both},
		{name: "no language preferred", literal: Sources{GCD: literalGCD{language: "de"}}, ids: both},
		{name: "a source's default", literal: Sources{Metron: literalMetron{}}, languages: []string{"de"}, ids: []string{ProviderComicVine + ":7", ProviderMetron + ":9"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sources := tc.literal
			sources.ComicVine = onlyUnderItsEnglishName{}
			service := comicService(t, sources)
			service.ProvidersOf = func(int64) []string {
				return []string{settings.ComicSourceComicVine, settings.ComicSourceMetron, settings.ComicSourceGCD}
			}
			resolver := Resolver{Service: service, Lists: listedSeries{}, Languages: func(int64) []string { return tc.languages }}
			found, err := resolver.search(t.Context(), 1, "Kaiju no Uta")
			if err != nil {
				t.Fatal(err)
			}
			var ids []string
			listed := false
			for _, candidate := range resolver.listed(t.Context(), 1, Evidence{Series: "Kaiju no Uta"}, found) {
				ids = append(ids, candidate.Provider+":"+candidate.ID)
				listed = listed || candidate.ID == "7" && slices.Equal(candidate.Known, []string{"Kaiju no Uta"})
			}
			slices.Sort(ids)
			if !slices.Equal(ids, tc.ids) || listed != tc.listed {
				t.Fatalf("ids = %v, listed = %v; want %v, %v", ids, listed, tc.ids, tc.listed)
			}
		})
	}
}
