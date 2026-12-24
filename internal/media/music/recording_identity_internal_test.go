package music

import (
	"testing"

	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
)

func TestOnAlbum(t *testing.T) {
	for _, test := range []struct {
		title, track string
		want         bool
	}{
		{"Invented Song", "Invented Song", true},
		{"Invented Song - 2011 Remaster", "Invented Song", true},
		{"Invented Song (Live at Nebo)", "Invented Song", true},
		{"Invented Song (Club Mix)", "Invented Song", false},
		{"Invented Song (Instrumental)", "Invented Song", false},
		{"Invented Song (Radio Edit)", "Invented Song", false},
		{"Invented Song", "Invented Song (Karaoke)", false},
		{"Invented Very Long Song Title Vol. 2", "Invented Very Long Song Title Vol. 3", false},
		{"Ålbüm Ñame", "Album Name", true},
	} {
		if got := onAlbum(Claim{Value: test.title, Provenance: ProvenanceTag}, []string{test.track}); got != test.want {
			t.Errorf("onAlbum(%q, %q) = %t, want %t", test.title, test.track, got, test.want)
		}
	}
}

// An artist whose name holds a comma still fits its own credit, and an act playing its songs never does.
func TestArtistPenalty_CommasAndTributes(t *testing.T) {
	if got := artistPenalty("Vakor, the Nebo", "Vakor, the Nebo"); got != 0 {
		t.Errorf("the artist's own credit: %v, want 0", got)
	}
	if got := artistPenalty("Vakor, the Nebo", "Vakor, the Nebo Karaoke"); got != 1 {
		t.Errorf("a karaoke act: %v, want 1", got)
	}
}

// A search has titles and a length only, so a version the file names must be named by the recording too.
func TestHomeGroup_PrefersARecordingOfTheFilesLengthAndVersion(t *testing.T) {
	recording := func(id, title string, ms int64) musicbrainz.RecordingMatch {
		return musicbrainz.RecordingMatch{RecordingMBID: id, Title: title, DurationMs: ms,
			ReleaseGroups: []musicbrainz.ReleaseGroup{{MBID: "rg-" + id, PrimaryType: "Album", FirstReleaseDate: "2001"}}}
	}
	local := LocalTrack{Title: Claim{Value: "Invented Song", Provenance: ProvenanceTag}, Duration: 200e9}
	_, chosen, found := homeGroup([]musicbrainz.RecordingMatch{
		recording("a", "Invented Song (Extended)", 320000),
		recording("b", "Invented Song (Instrumental)", 200000),
		recording("c", "Invented Song", 201000),
	}, local, nil)
	if !found || chosen.RecordingMBID != "c" {
		t.Errorf("chosen = %q, want c", chosen.RecordingMBID)
	}
}
