package batch_test

import (
	"context"
	"testing"

	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
)

func scored(id string, fit float64) model.Identification {
	return model.Identification{
		Strategy: "parse", ExternalID: &model.ExternalID{Provider: "tmdb", ExternalID: id}, Precedence: model.PrecedenceSearched,
		Confidence: 0.6, Fit: &model.Fit{Score: fit},
	}
}

func rival(fit float64) model.Identification {
	return model.Identification{
		Strategy: model.EvidenceOtherType, Precedence: model.PrecedenceSearched, Confidence: fit, Fit: &model.Fit{Score: fit},
		Evidence: []model.MatchEvidence{{Kind: model.EvidenceOtherType, Detail: "tv"}},
	}
}

// A scan never places a file another type reads about as well or better.
func TestWeighOtherTypes(t *testing.T) {
	lone := []model.Identification{scored("1", 0.95)}
	placed := batch.UnitMatch{External: lone[0].ExternalID, Confidence: 0.95, Candidates: lone, ClearLead: true}
	held := batch.UnitMatch{Candidates: lone}
	for name, tc := range map[string]struct {
		match      batch.UnitMatch
		rivals     []model.Identification
		off        bool
		wantPlaced bool
		wantFirst  string
		wantAsked  int
	}{
		"own lead over its own next, the other type ahead": {
			match:  batch.UnitMatch{External: lone[0].ExternalID, ClearLead: true, Candidates: []model.Identification{scored("1", 0.80), scored("2", 0.50)}},
			rivals: []model.Identification{rival(0.95)}, wantFirst: "tv", wantAsked: 1,
		},
		"nothing found, another type has a reading": {rivals: []model.Identification{rival(0.9)}, wantFirst: "tv", wantAsked: 1},
		"a placement still clearly ahead":           {match: placed, rivals: []model.Identification{rival(0.5)}, wantPlaced: true, wantAsked: 1},
		"a placement another type reads better":     {match: placed, rivals: []model.Identification{rival(0.99)}, wantFirst: "tv", wantAsked: 1},
		"a placement another type reads as well":    {match: placed, rivals: []model.Identification{rival(0.88)}, wantAsked: 1},
		"a held unit ahead of the pool":             {match: held, rivals: []model.Identification{rival(0.5)}, wantPlaced: true, wantAsked: 1},
		"a held unit, the rule off":                 {match: held, rivals: []model.Identification{rival(0.5)}, off: true, wantAsked: 1},
		"nothing else reads it":                     {match: held, wantAsked: 1},
		"a unit its rules settled":                  {match: batch.UnitMatch{WorkID: 4}, rivals: []model.Identification{rival(0.99)}},
		"a unit waiting for its provider":           {match: batch.UnitMatch{Candidates: lone, Files: map[string]batch.FileMatch{"a": {Retry: true}}}, rivals: []model.Identification{rival(0.5)}},
	} {
		asked := 0
		readings := func(context.Context, int64, string, inspect.Unit) []model.Identification {
			asked++
			return tc.rivals
		}
		got := batch.WeighOtherTypes(t.Context(), readings, !tc.off, batch.MatchRequest{Units: []inspect.Unit{{}}}, []batch.UnitMatch{tc.match})[0]
		if placedNow := got.External != nil; placedNow != tc.wantPlaced {
			t.Errorf("%s: placed = %v, want %v", name, placedNow, tc.wantPlaced)
		}
		first := ""
		if len(got.Candidates) > 0 {
			first = got.Candidates[0].OtherType()
		}
		if first != tc.wantFirst || asked != tc.wantAsked {
			t.Errorf("%s: first reading %q after %d asks, want %q after %d", name, first, asked, tc.wantFirst, tc.wantAsked)
		}
		if len(tc.rivals) > 0 && asked > 0 && len(got.Rivals) != 1 {
			t.Errorf("%s: rivals = %+v, want the reading kept", name, got.Rivals)
		}
	}
}
