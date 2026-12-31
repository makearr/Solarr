package batch

import (
	"context"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/identify/learned"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/platform/clock"
)

type taught struct {
	rules []learned.Rule
	used  []int64
}

func (t *taught) Lookup(context.Context, int64, []string) ([]learned.Rule, error) {
	return append([]learned.Rule(nil), t.rules...), nil
}

func (t *taught) Applied(_ context.Context, _ time.Time, ids []int64) error {
	t.used = append(t.used, ids...)
	return nil
}

func TestRecallApply(t *testing.T) {
	one := int64(1)
	unit := inspect.Unit{Media: []inspect.File{{RelPath: "Harbour Lights 2001 1080p.mkv"}}}
	rule := learned.Rule{ID: 3, CategoryID: &one, Kind: learned.KindPattern, Key: "harbour lights 2001", Provider: "p", ExternalID: "7"}
	other := model.Identification{ExternalID: &model.ExternalID{Provider: "p", ExternalID: "9"}, Confidence: 0.92, Precedence: model.PrecedenceSearched}
	apply := func(found UnitMatch, rules ...learned.Rule) UnitMatch {
		return Recall{Rules: &taught{rules: rules}, Clock: clock.NewFake(time.Unix(0, 0))}.Apply(context.Background(), MatchRequest{CategoryID: 1}, unit, found)
	}

	got := apply(UnitMatch{Candidates: []model.Identification{other}, Confidence: 0.92}, rule)
	if got.External == nil || got.External.ExternalID != "7" || got.Confidence != learnedPattern || len(got.Candidates) != 2 {
		t.Errorf("a learned pattern = %+v", got)
	}

	// A key the unit's names do not have is another name's rule.
	elsewhere := rule
	elsewhere.Key = "another film 2001"
	if got := apply(UnitMatch{}, elsewhere); got.External != nil {
		t.Errorf("another name's rule applied: %+v", got)
	}

	// An id the file states outranks a shared name.
	stated := other
	stated.Precedence = model.PrecedenceAsserted
	if got := apply(UnitMatch{WorkID: 5, Candidates: []model.Identification{stated}}, rule); got.WorkID != 5 {
		t.Errorf("a pattern overrode a stated id: %+v", got)
	}
	// ... but not what a person said of this very name.
	named := rule
	named.Kind, named.Key = learned.KindName, "harbour lights 2001 1080p"
	if got := apply(UnitMatch{WorkID: 5, Candidates: []model.Identification{stated}}, named); got.WorkID != 0 || got.External == nil || got.Confidence != learnedName {
		t.Errorf("a learned name = %+v", got)
	}

	refusal := named
	refusal.Refuses, refusal.ExternalID = true, "9"
	got = apply(UnitMatch{External: other.ExternalID, Candidates: []model.Identification{other}, Confidence: 0.92}, refusal)
	if got.External != nil || got.Confidence > 0.3 {
		t.Errorf("a refused work = %+v", got)
	}
}
