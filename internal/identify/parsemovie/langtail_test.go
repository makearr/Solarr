package parsemovie

import (
	"reflect"
	"testing"
)

// A language and its dub tag before the year are no title words, but a title may end in one: both readings are kept.
func TestALanguageTailBeforeTheYearIsAlsoReadWithoutIt(t *testing.T) {
	cases := map[string][]string{
		"Lantern.German.DL.1927.720p.BluRay-GRP.mkv":  {"Lantern German DL", "Lantern"},
		"Lantern.FRENCH.EXTENDED.2011.1080p-GRP.mkv":  {"Lantern FRENCH EXTENDED", "Lantern"},
		"Lantern.EXTENDED.German.2011.1080p-GRP.mkv":  {"Lantern EXTENDED German", "Lantern"},
		"The.Italian.1915.1080p.BluRay-GRP.mkv":       nil,
		"Harbour.Lights.DL.2011.1080p.BluRay-GRP.mkv": nil,
	}
	for name, want := range cases {
		info, ok := Parse(name)
		if !ok || !reflect.DeepEqual(info.AllTitles, want) {
			t.Errorf("%s: title %q, all %q, want %q", name, info.Title, info.AllTitles, want)
		}
	}
}
