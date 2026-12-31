package music

import (
	"context"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/metadata/acoustid"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

type heardOn struct {
	releases []string
	asked    int
}

func (h *heardOn) Enabled() bool { return true }

func (h *heardOn) Lookup(context.Context, string, time.Duration) ([]acoustid.Match, error) {
	return nil, nil
}

func (h *heardOn) LookupReleases(context.Context, string, time.Duration) ([]acoustid.Match, error) {
	h.asked++
	return []acoustid.Match{{Recordings: []acoustid.Recording{{MBID: "rec", ReleaseMBIDs: h.releases}}}}, nil
}

func scoreOf(group, release string, distance float64) ReleaseScore {
	return ReleaseScore{Accepted: true, Distance: distance, Candidate: AlbumCandidate{
		ReleaseGroup: musicbrainz.ReleaseGroup{MBID: group}, Release: musicbrainz.Release{MBID: release},
	}}
}

func TestPreferHeardEdition_OnlyACloseEditionOfTheSameAlbumCanTakeTheLead(t *testing.T) {
	files := []namedPrint{{print: mediatool.Fingerprint{Chromaprint: "one"}, recording: "rec"}}
	for name, one := range map[string]struct {
		rival ReleaseScore
		want  string
		asked int
	}{
		"a close edition":     {scoreOf("group", "second", 0.01), "second", 1},
		"an edition far off":  {scoreOf("group", "second", 0.2), "first", 0},
		"another album":       {scoreOf("other", "second", 0.01), "first", 0},
		"an edition not held": {scoreOf("group", "third", 0.01), "first", 1},
	} {
		lookup := &heardOn{releases: []string{"second"}}
		decision := AlbumDecision{Outcome: AlbumIdentified, Scores: []ReleaseScore{scoreOf("group", "first", 0), one.rival}}
		decision.Best = &decision.Scores[0]
		got := preferHeardEdition(t.Context(), lookup, decision, files)
		if got.Best.Candidate.Release.MBID != one.want || lookup.asked != one.asked {
			t.Errorf("%s: best %s after %d lookups, want %s after %d", name, got.Best.Candidate.Release.MBID, lookup.asked, one.want, one.asked)
		}
	}
}
