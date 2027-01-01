package comic

import (
	"context"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/metadata/comicvine"
)

type listedSeries struct{}

func (listedSeries) StandingFor(_ context.Context, _ string, _ int64, _, name string) []library.Standing {
	if library.AliasKey(name) != library.AliasKey("Kaiju no Uta") {
		return nil
	}
	return []library.Standing{{Name: "Song of the Beast", Provider: ProviderComicVine, ExternalID: "7"}}
}

type onlyUnderItsEnglishName struct{ fakeComicVine }

func (onlyUnderItsEnglishName) SearchSeries(_ context.Context, query string, _ int) ([]comicvine.Series, error) {
	if query == "Song of the Beast" {
		return []comicvine.Series{{ID: 7, Name: "Song of the Beast", StartYear: 2012, IssueCount: 30}}, nil
	}
	return nil, nil
}

func TestASeriesTheLibraryLacksIsFoundByAListedName(t *testing.T) {
	service := comicService(t, Sources{ComicVine: onlyUnderItsEnglishName{}})
	service.ProvidersOf = func(int64) []string { return []string{settings.ComicSourceComicVine} }
	resolver := Resolver{Service: service, Lists: listedSeries{}}
	_, external, _, _ := resolver.Resolve(t.Context(), 1, Evidence{Series: "Kaiju no Uta"})
	if external == nil || external.ExternalID != "7" {
		t.Fatalf("external = %+v, want the series the list says the name stands for", external)
	}
}
