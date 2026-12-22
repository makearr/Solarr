package batch_test

import (
	"context"
	"reflect"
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

// A type answering per file keeps every placement, and lists the readings beside the files it holds.
func TestWeighOtherTypes_PerFile(t *testing.T) {
	own := model.Identification{ExternalID: &model.ExternalID{Provider: "p", ExternalID: "album"}, Confidence: 0.6}
	waiting := batch.FileMatch{Unplaced: true, Candidates: []model.Identification{own}}
	unverified := batch.FileMatch{Unplaced: true, Work: &batch.FileWork{External: model.ExternalID{Provider: model.LocalProviderPrefix + "music", ExternalID: "x"}}}
	found := batch.FileMatch{Work: &batch.FileWork{External: model.ExternalID{Provider: "p", ExternalID: "album"}}}
	for name, tc := range map[string]struct {
		files map[string]batch.FileMatch
		asked int
		want  map[string][]string
	}{
		"held files": {
			files: map[string]batch.FileMatch{"a": waiting, "b": unverified, "s": {Ignored: true}}, asked: 1,
			want: map[string][]string{"a": {"", "tv"}, "b": {"tv"}, "s": nil},
		},
		"a resolved file beside a held one": {
			files: map[string]batch.FileMatch{"a": waiting, "c": found},
			want:  map[string][]string{"a": {""}, "c": nil},
		},
		"a file placed on a work held": {
			files: map[string]batch.FileMatch{"a": waiting, "c": {}},
			want:  map[string][]string{"a": {""}, "c": nil},
		},
		"nothing waits": {files: map[string]batch.FileMatch{"s": {Ignored: true}}, want: map[string][]string{"s": nil}},
	} {
		asked := 0
		readings := func(context.Context, int64, string, inspect.Unit) []model.Identification {
			asked++
			return []model.Identification{rival(0.99)}
		}
		match := batch.UnitMatch{Files: tc.files}
		got := batch.WeighOtherTypes(t.Context(), readings, true, batch.MatchRequest{Units: []inspect.Unit{{}}}, []batch.UnitMatch{match})[0]
		types := map[string][]string{}
		for path, file := range got.Files {
			var listed []string
			for _, candidate := range file.Candidates {
				listed = append(listed, candidate.OtherType())
			}
			types[path] = listed
		}
		if got.WorkID != 0 || got.External != nil || asked != tc.asked || !reflect.DeepEqual(types, tc.want) {
			t.Errorf("%s: work %d, external %v, asked %d, files %v; want asked %d, %v", name, got.WorkID, got.External, asked, types, tc.asked, tc.want)
		}
		if len(got.Rivals) != asked {
			t.Errorf("%s: rivals %d after %d asks", name, len(got.Rivals), asked)
		}
	}
}

// Candidates on the shared fit scale are ranked with the readings.
func TestWeighOtherTypes_PerFileRanksComparableCandidates(t *testing.T) {
	files := map[string]batch.FileMatch{"a": {Unplaced: true, Candidates: []model.Identification{scored("1", 0.5)}}}
	readings := func(context.Context, int64, string, inspect.Unit) []model.Identification {
		return []model.Identification{rival(0.99)}
	}
	got := batch.WeighOtherTypes(t.Context(), readings, true, batch.MatchRequest{Units: []inspect.Unit{{}}}, []batch.UnitMatch{{Files: files}})[0]
	if first := got.Files["a"].Candidates[0].OtherType(); first != "tv" {
		t.Errorf("first = %q, want the better reading", first)
	}
}
