package tvdb_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/metadata/tvdb"
)

func TestEveryMetadataLanguageHasATVDBCode(t *testing.T) {
	for _, language := range settings.MetadataLanguages {
		if three, ok := tvdb.ThreeLetter(language); !ok || len(three) != 3 {
			t.Errorf("%s: %q, %v", language, three, ok)
		}
	}
}

func TestSameLanguageComparesTwoAndThreeLetterCodes(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{{"de", "deu", true}, {"EN", "eng", true}, {"de", "eng", false}, {"", "en", false}, {"xx", "xx", true}}
	for _, c := range cases {
		if got := tvdb.SameLanguage(c.a, c.b); got != c.want {
			t.Errorf("%q %q = %v", c.a, c.b, got)
		}
	}
}
