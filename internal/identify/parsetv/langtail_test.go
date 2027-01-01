package parsetv

import (
	"reflect"
	"testing"
	"time"
)

func TestALanguageTailIsAlsoReadWithoutIt(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	cases := map[string][]string{
		"Harbour.Lights.German.DL.S01E02.720p.WEB-GRP": {"Harbour Lights German DL", "Harbour Lights"},
		"Harbour.Lights.FRENCH.S02.1080p-GRP":          {"Harbour Lights FRENCH", "Harbour Lights"},
		"Harbour.Lights.S01E02.720p.WEB-GRP":           nil,
		"The.Italian.S01E02.720p.WEB-GRP":              nil,
	}
	for name, want := range cases {
		info, ok := Parse(name, now)
		if !ok || !reflect.DeepEqual(info.AllTitles, want) {
			t.Errorf("%s: all %q, want %q", name, info.AllTitles, want)
		}
	}
}
