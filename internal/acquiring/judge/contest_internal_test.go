package judge

import (
	"testing"

	"github.com/makearr/Solarr/internal/identify/score"
)

func titledFile(title string, revised, known bool) score.Facts {
	return score.Facts{Release: score.ReleaseFacts{Title: title}, File: score.FileFacts{ProperRepack: revised, ReleaseKnown: known}}
}

// An import and the cutoff check rank as the search did, so what it grabbed for being a repack or for its score is not
// refused once it is here.
func TestContest_RanksAsTheSearchDid(t *testing.T) {
	rules := []RankedProfile{{
		Name:    "scored",
		Rules:   score.Profile{Scoring: []score.ScoringRule{{Name: "good", Score: 20, Specs: []score.Spec{{Field: "title", Matches: "GOOD"}}}}},
		Upgrade: score.UpgradePolicy{MinDelta: 15},
	}}
	for name, test := range map[string]struct {
		arrived, incumbent score.Facts
		preferPropers      bool
		want               bool
	}{
		"a repack of the recorded original": {titledFile("plain", true, false), titledFile("plain", false, true), true, true},
		"the original of a recorded repack": {titledFile("GOOD", false, false), titledFile("plain", true, true), true, false},
		"a repack the library ranks alike":  {titledFile("plain", true, false), titledFile("plain", false, true), false, false},
		"a repack of an unknown file":       {titledFile("plain", true, false), titledFile("plain", false, false), true, false},
		"a better score":                    {titledFile("GOOD", false, false), titledFile("plain", false, true), true, true},
		"a better score than an unknown":    {titledFile("GOOD", false, false), titledFile("plain", false, false), true, false},
		"the same again":                    {titledFile("GOOD", false, false), titledFile("GOOD", false, true), true, false},
	} {
		contest := Contest{rules: rules, preferPropers: test.preferPropers}
		if got := contest.Beats(test.arrived, test.incumbent); got != test.want {
			t.Errorf("%s: beats = %v, want %v", name, got, test.want)
		}
		challenger := NewChallenger(rules, nil, test.preferPropers, test.arrived, test.arrived.File.RevisionNumber())
		if got := challenger.Beats(EvaluateInOrder(rules, test.incumbent, nil), test.incumbent.File); got != test.want {
			t.Errorf("%s: the search says %v, want %v", name, got, test.want)
		}
	}
}
