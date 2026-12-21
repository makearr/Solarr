package tv

import (
	"testing"

	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/platform/clock"
)

func TestPickTakesTheOneSeriesThatDiffersOnlyInSayingItsForm(t *testing.T) {
	hits := []Candidate{{TVDBID: 1, Title: "Quarry Lane: The Animated Series", Year: 1992}, {TVDBID: 2, Title: "Quarry Lane Returns", Year: 2001}}
	for name, test := range map[string]struct {
		year       int
		confidence float64
		picked     bool
	}{
		"the year":     {1992, model.FolderSettledMatch, true},
		"no year":      {0, model.FolderLooseMatch, true},
		"a year off":   {1993, model.FolderLooseMatch, true},
		"another year": {1998, 0, false},
	} {
		pick, confidence, ok := Resolver{Clock: clock.NewFakeAtEpoch()}.pick(t.Context(), hits, FolderGuess{Title: "Quarry Lane", Year: test.year}, nil)
		if ok != test.picked || ok && (pick.TVDBID != 1 || confidence != test.confidence) {
			t.Errorf("%s: pick = %+v at %v (%t), want picked %t at %v", name, pick, confidence, ok, test.picked, test.confidence)
		}
	}
}
