package score

import (
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/identify/model"
)

func TestBlockedReleasesAreRefusedUnlessTheProfileTakesThem(t *testing.T) {
	cam := model.Block{Match: "source", Value: "cam", Category: "source", List: "Solarr"}
	group := model.Block{Match: "group", Value: "BadLot", Category: "group", List: "Solarr"}
	upscaled := model.Block{Match: "pattern", Value: "upscaled?", Text: "Upscale", Name: "upscaled", Category: "version", List: "mine"}
	offered := func(block model.Block) Facts {
		return Facts{Release: ReleaseFacts{Protocol: "usenet", ReleaseGroup: "BadLot", Blocked: []model.Block{block}}}
	}
	scores := func(score float64, negate bool) Profile {
		return Profile{Scoring: []ScoringRule{{Name: "g", Score: score, Specs: []Spec{{Field: "release_group", In: &InClause{Values: []string{"BadLot"}}, Negate: negate}}}}}
	}
	for name, run := range map[string]struct {
		profile Profile
		block   model.Block
		want    model.Outcome
	}{
		"refused by default":    {Profile{}, cam, model.OutcomeReject},
		"accepted by value":     {Profile{Require: Requirements{Accept: []string{"CAM"}}}, cam, model.OutcomeAccept},
		"accepted by category":  {Profile{Require: Requirements{Accept: []string{"source"}}}, cam, model.OutcomeAccept},
		"accepted by name":      {Profile{Require: Requirements{Accept: []string{"upscaled"}}}, upscaled, model.OutcomeAccept},
		"another one accepted":  {Profile{Require: Requirements{Accept: []string{"telesync"}}}, cam, model.OutcomeReject},
		"ranked source":         {Profile{Tiers: map[string][][]string{"source": {{"webdl"}, {"cam"}}}}, cam, model.OutcomeAccept},
		"group scored up":       {scores(5, false), group, model.OutcomeAccept},
		"group scored down":     {scores(-5, false), group, model.OutcomeReject},
		"group scored as other": {scores(5, true), group, model.OutcomeReject},
		// A score for every group but another names none, so it takes none.
		"all but another scored": {Profile{Scoring: []ScoringRule{{Name: "g", Score: 5, Specs: []Spec{{Field: "release_group", In: &InClause{Values: []string{"Else"}}, Negate: true}}}}}, group, model.OutcomeReject},
	} {
		if got := Evaluate(run.profile, offered(run.block), nil).Outcome; got != run.want {
			t.Errorf("%s: %v, want %v", name, got, run.want)
		}
	}
	got := Evaluate(Profile{}, offered(upscaled), nil).Rejections
	if want := []model.Rejection{{Rule: "blocked", Field: "version", Wanted: "mine", Got: "upscaled"}}; !slices.EqualFunc(got, want, func(a, b model.Rejection) bool {
		return a.Rule == b.Rule && a.Field == b.Field && a.Wanted == b.Wanted && a.Got == b.Got
	}) {
		t.Errorf("rejections %+v, want %+v", got, want)
	}
}
