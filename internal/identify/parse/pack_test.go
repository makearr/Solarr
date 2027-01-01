package parse_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/identify/parse"
)

func TestParse_PackWordsAreNoPartOfTheAlbum(t *testing.T) {
	for name, want := range map[string]string{
		"Quill Band-Harbour Songs-BOXSET-4CD-FLAC-2009-GRP":                          "Harbour Songs",
		"Quill Band-Live At Home Boxset 14 2001 FLAC":                                "Live At Home",
		"Quill Band - Live At Home (1998) - FLAC &amp; MP3 audiofiles plus the film": "Live At Home",
		"Quill Band - Harbour &amp; Home (1998) FLAC":                                "Harbour & Home",
		"Quill Band - The Box Set (1998) FLAC":                                       "The Box Set",
	} {
		if got := parse.Parse(name).Identity.Album; got != want {
			t.Errorf("Parse(%q) album = %q, want %q", name, got, want)
		}
	}
}
