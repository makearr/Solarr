package music

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/metadata/acoustid"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

type heardOn struct {
	releases []string
	asked    int
	err      error
}

func (h *heardOn) Enabled() bool { return true }

func (h *heardOn) Lookup(context.Context, string, time.Duration) ([]acoustid.Match, error) {
	return nil, nil
}

func (h *heardOn) LookupMany(_ context.Context, queries []acoustid.Query, _ bool) []acoustid.Answer {
	h.asked++
	answers := make([]acoustid.Answer, len(queries))
	for index := range answers {
		answers[index].Err = h.err
		if h.err == nil {
			answers[index].Matches = []acoustid.Match{{Recordings: []acoustid.Recording{{MBID: "rec", ReleaseMBIDs: h.releases}}}}
		}
	}
	return answers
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

func TestPreferHeardEdition_TheAlbumStaysAsSureAsItWas(t *testing.T) {
	files := []namedPrint{{print: mediatool.Fingerprint{Chromaprint: "one"}, recording: "rec"}}
	first, second := scoreOf("group", "first", 0.10), scoreOf("group", "second", 0.13)
	first.GateDistance, second.GateDistance = 0.10, 0.13
	decision := AlbumDecision{Outcome: AlbumIdentified, Scores: []ReleaseScore{first, second}}
	decision.Best = &decision.Scores[0]
	threshold := albumConfidence(first)
	got := preferHeardEdition(t.Context(), &heardOn{releases: []string{"second"}}, decision, files).Within(threshold)
	if got.Outcome != AlbumIdentified || got.Best.Candidate.Release.MBID != "second" || albumConfidence(*got.Best) != threshold {
		t.Errorf("outcome %s, best %s at %.3f, want identified, second at %.3f",
			got.Outcome, got.Best.Candidate.Release.MBID, albumConfidence(*got.Best), threshold)
	}
}

func TestPreferHeardEdition_StopsAtTheFirstFailedLookup(t *testing.T) {
	files := []namedPrint{
		{print: mediatool.Fingerprint{Chromaprint: "one"}, recording: "rec"},
		{print: mediatool.Fingerprint{Chromaprint: "two"}, recording: "rec"},
	}
	lookup := &heardOn{releases: []string{"second"}, err: errors.New("refused")}
	decision := AlbumDecision{Outcome: AlbumIdentified, Scores: []ReleaseScore{scoreOf("group", "first", 0), scoreOf("group", "second", 0.01)}}
	decision.Best = &decision.Scores[0]
	got := preferHeardEdition(t.Context(), lookup, decision, files)
	if got.Best.Candidate.Release.MBID != "first" || lookup.asked != 1 {
		t.Errorf("best %s after %d lookups, want first after 1", got.Best.Candidate.Release.MBID, lookup.asked)
	}
}
