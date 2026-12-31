package music

import (
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
)

func TestScorePair_AnISRCOfTheTrackNamesTheRecording(t *testing.T) {
	track := musicbrainz.Track{Position: 1, Title: "Lantern", ISRCs: []string{"xx-a00-00-00001"}}
	for name, want := range map[string]bool{"XXA000000001": true, "XXA000000002": false, "": false} {
		score := scorePair(LocalTrack{ISRC: name}, track, 1, 1, "", "")
		if score.sameRecord != want || score.conflict {
			t.Errorf("ISRC %q: sameRecord %t conflict %t, want %t and no conflict", name, score.sameRecord, score.conflict, want)
		}
	}
	both := musicbrainz.Track{Position: 1, RecordingMBID: "one", ISRCs: []string{"XXA000000001"}}
	if score := scorePair(LocalTrack{ISRC: "XXA000000001", RecordingMBID: "other"}, both, 1, 1, "", ""); score.sameRecord || !score.conflict {
		t.Errorf("a differing recording id: sameRecord %t conflict %t, want the id to decide", score.sameRecord, score.conflict)
	}
}

func TestPartFor_KeepsTheWellFormedISRCs(t *testing.T) {
	part := partFor(musicbrainz.Medium{Position: 1}, musicbrainz.Track{Position: 2, ISRCs: []string{"XXA000000001", "nonsense", "XX-A00-00-00001"}}, "")
	want := []library.PartExternalID{{Provider: ProviderISRC, ExternalID: "XXA000000001", Confidence: 1}}
	if !slices.Equal(part.AlsoKnownAs, want) {
		t.Errorf("AlsoKnownAs = %+v, want %+v", part.AlsoKnownAs, want)
	}
}
