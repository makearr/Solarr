package music

import "testing"

func TestPastedAlbum_ReadsAnAddressOrABareIDAndNothingElse(t *testing.T) {
	const id = "0a1b2c3d-1111-2222-3333-444455556666"
	for query, want := range map[string]struct {
		kind, id string
		found    bool
	}{
		"https://musicbrainz.org/release-group/" + id:        {"release-group", id, true},
		"musicbrainz.org/release/" + id + "?tport=8000#disc": {"release", id, true},
		" " + id + " ":                            {"", id, true},
		"https://musicbrainz.org/artist/" + id:    {},
		"Tora Vakor " + id:                        {},
		"https://example.org/release-group/" + id: {},
		"Nebo": {},
	} {
		kind, got, found := pastedAlbum(query)
		if kind != want.kind || got != want.id || found != want.found {
			t.Errorf("pastedAlbum(%q) = %q, %q, %v", query, kind, got, found)
		}
	}
}
