package judge_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/db/library"
)

func TestResultNote(t *testing.T) {
	decision := func(outcome, rejections string) library.DecisionDetail {
		return library.DecisionDetail{Decision: library.Decision{Outcome: outcome, RejectionsJSON: rejections}}
	}
	size := decision("REJECT", `[{"Rule":"size"},{"Rule":"quality"}]`)
	quality := decision("REJECT", `[{"Rule":"quality"}]`)
	cases := map[string]struct {
		result judge.Result
		want   library.SearchNote
	}{
		"unanswered": {judge.Result{}, library.SearchNote{Result: library.SearchUnanswered}},
		"nothing":    {judge.Result{Answered: 2}, library.SearchNote{Result: library.SearchNothing}},
		"refused": {judge.Result{Answered: 1, Decisions: []library.DecisionDetail{size, quality, quality}},
			library.SearchNote{Result: library.SearchRefused, Refusal: "quality", Releases: 3}},
		"found": {judge.Result{Answered: 1, Decisions: []library.DecisionDetail{size, decision("DEFER", "[]")}},
			library.SearchNote{Result: library.SearchFound, Releases: 2}},
	}
	for name, each := range cases {
		if got := each.result.Note(); got != each.want {
			t.Errorf("%s: %+v, want %+v", name, got, each.want)
		}
	}
}
