package works

import (
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/score"
)

// Section 9.2 holds only a release that merely replaces: a new file waits, a full week waits, a proper skips the age
// only, and whatever brings a missing part goes through (B3).
func TestRequireUpgrade_HoldsOnlyWhatMerelyReplaces(t *testing.T) {
	rules := []judge.RankedProfile{{Name: "sources", Rules: score.Profile{
		Compare: []string{"source"}, Tiers: map[string][][]string{"source": {{"bluray"}, {"webdl"}}},
	}}}
	now := time.Unix(10_000_000, 0)
	fresh, old := now.Add(-2*time.Hour).Unix(), now.Add(-100*time.Hour).Unix()
	week := judge.Hysteresis{MinFileAge: 24 * time.Hour, MaxPerWindow: 3, Window: 7 * 24 * time.Hour}
	for name, test := range map[string]struct {
		source  string
		revised bool
		parts   []int
		added   int64
		waiting *judge.Waiting
		held    string
	}{
		"a new file":               {"bluray", false, nil, fresh, &judge.Waiting{Hysteresis: week}, "min_file_age"},
		"an old file":              {"bluray", false, nil, old, &judge.Waiting{Hysteresis: week, Arrived: fresh}, ""},
		"age read from the work":   {"bluray", false, nil, 0, &judge.Waiting{Hysteresis: week, Arrived: fresh}, "min_file_age"},
		"a proper of a new file":   {"webdl", true, nil, fresh, &judge.Waiting{Hysteresis: week}, ""},
		"a better proper":          {"bluray", true, nil, fresh, &judge.Waiting{Hysteresis: week}, "min_file_age"},
		"a proper past the limit":  {"webdl", true, nil, fresh, &judge.Waiting{Hysteresis: week, Imports: 3}, "max_per_window"},
		"the weekly limit":         {"bluray", false, nil, old, &judge.Waiting{Hysteresis: week, Imports: 3}, "max_per_window"},
		"a missing part comes too": {"bluray", false, []int{1, 2}, fresh, &judge.Waiting{Hysteresis: week, Imports: 9}, ""},
		"a person asked":           {"bluray", false, nil, fresh, nil, ""},
	} {
		file := score.FileFacts{ReleaseKnown: true, Source: "webdl", AddedAt: test.added}
		part := 0
		if test.parts != nil {
			part = test.parts[0]
		}
		yard := yardstick[struct{}]{
			rules: rules, preferPropers: true, now: now, waiting: test.waiting,
			incumbents: map[int]model.Decision{part: judge.EvaluateInOrder(rules, score.Facts{File: file}, nil)},
			ownedFiles: map[int]score.FileFacts{part: file},
		}
		facts := score.Facts{File: score.FileFacts{Source: test.source, ProperRepack: test.revised}}
		decision := judge.WithRevision(judge.EvaluateInOrder(rules, facts, nil), revisionOf(test.revised), true)
		yard.requireUpgrade(&decision, Release{Facts: facts, Revision: revisionOf(test.revised), Parts: test.parts})
		got := ""
		for _, rejection := range decision.Rejections {
			got = rejection.Field
		}
		if got != test.held {
			t.Errorf("%s: rejected for %q, want %q (%+v)", name, got, test.held, decision.Rejections)
		}
	}
}

func revisionOf(revised bool) int {
	if revised {
		return 2
	}
	return 1
}
