package wikidata_test

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/metadata/wikidata"
)

func TestArtistPeopleKeepsTheLowestItemOfAnArtist(t *testing.T) {
	transport := &fixedTransport{body: `{"results":{"bindings":[
	  {"id":{"value":"` + albumOne + `"},"a":{"value":"http://www.wikidata.org/entity/Q71"},"tmdb":{"value":"12"}},
	  {"id":{"value":"` + albumOne + `"},"a":{"value":"http://www.wikidata.org/entity/Q70"},"tmdb":{"value":"11"}},
	  {"id":{"value":"` + albumTwo + `"},"a":{"value":"not-an-item"},"tmdb":{"value":"13"}}]}}`}
	found, err := fixedFetcher(t, transport).ArtistPeople(t.Context(), []string{albumOne, albumTwo, `x" } DROP`})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]wikidata.ArtistItem{albumOne: {QID: "Q70", TMDBPerson: "11"}}; !reflect.DeepEqual(found, want) {
		t.Errorf("found = %v, want %v", found, want)
	}
}
