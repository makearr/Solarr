package judge_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/score"
)

// Work marked to fill gaps turns an arrival away before any profile is read.
func TestRefuseWorseKeepsOwned(t *testing.T) {
	rejection, err := judge.RefuseWorse(model.KeepOwned(t.Context()), library.Desired{}, nil, 1, 1, 1, score.Facts{}, score.Facts{})
	if err != nil || rejection == nil || rejection.Rule != judge.RuleNotAnUpgrade {
		t.Fatalf("rejection = %+v %v", rejection, err)
	}
}
