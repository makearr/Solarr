package adapters

import (
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

func TestAPersonIsReadAgainWhenAReaderCouldAddAnIDTheyLack(t *testing.T) {
	people := People{Gaps: []library.IdentityGap{{Has: "openlibrary:author", Lacks: "wikidata"}}}
	for _, one := range []struct {
		name string
		ids  map[string]string
		want bool
	}{
		{"has the source id only", map[string]string{"openlibrary:author": "OL1A"}, true},
		{"has both", map[string]string{"openlibrary:author": "OL1A", "wikidata": "Q1"}, false},
		{"has neither", map[string]string{"tmdb": "5"}, false},
		{"has the missing one only", map[string]string{"wikidata": "Q1"}, false},
	} {
		if got := people.lacksReadableID(library.PersonProfile{IDs: one.ids}); got != one.want {
			t.Errorf("%s: due = %v, want %v", one.name, got, one.want)
		}
	}
}
