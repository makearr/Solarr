package adapters

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
)

func TestIDLinksListsEveryIDWithAPublicPageInProviderOrder(t *testing.T) {
	got := idLinks(map[string]string{
		"wikidata": "Q1", "openlibrary:author": "OL1A", "tmdb": "9", "internal:thing": "x", "imdb": "",
	})
	want := []gen.PersonWebLink{
		{Label: "Open Library", Url: "https://openlibrary.org/authors/OL1A"},
		{Label: "TMDB", Url: "https://www.themoviedb.org/person/9"},
		{Label: "Wikidata", Url: "https://www.wikidata.org/wiki/Q1"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("idLinks = %+v, want %+v", got, want)
	}
}
