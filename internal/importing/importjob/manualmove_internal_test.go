package importjob

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/identify/model"
	importbatch "github.com/makearr/Solarr/internal/importing/batch"
)

// The type's own answer leads the list, whichever form it came in.
func TestMovedCandidatesPutTheAnswerFirst(t *testing.T) {
	listed := func(id string) model.Identification {
		return model.Identification{Strategy: "search", ExternalID: &model.ExternalID{Provider: "p", ExternalID: id}}
	}
	ids := func(match importbatch.UnitMatch) []string {
		var out []string
		for _, c := range movedCandidates(match) {
			switch {
			case c.WorkID != nil:
				out = append(out, "work")
			default:
				out = append(out, c.ExternalID.ExternalID)
			}
		}
		return out
	}
	both := []model.Identification{listed("a"), listed("b")}
	for name, tc := range map[string]struct {
		match importbatch.UnitMatch
		want  []string
	}{
		"held":            {importbatch.UnitMatch{Candidates: both}, []string{"a", "b"}},
		"a listed answer": {importbatch.UnitMatch{Candidates: both, External: &model.ExternalID{Provider: "p", ExternalID: "b"}}, []string{"b", "a"}},
		"an answer by id": {importbatch.UnitMatch{Candidates: both, External: &model.ExternalID{Provider: "p", ExternalID: "c"}}, []string{"c", "a", "b"}},
		"a work held":     {importbatch.UnitMatch{Candidates: both, WorkID: 3}, []string{"work", "a", "b"}},
		"nothing":         {importbatch.UnitMatch{}, nil},
	} {
		if got := ids(tc.match); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
		if tc.match.Candidates != nil && !reflect.DeepEqual(tc.match.Candidates, both) {
			t.Errorf("%s: the match's own list changed", name)
		}
	}
}
