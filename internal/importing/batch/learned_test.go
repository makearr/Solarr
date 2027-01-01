package batch

import (
	"context"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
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

	titled := rule
	titled.Title = "Harbour Lights"
	if got := apply(UnitMatch{}, titled); got.Candidates[0].Parsed() != "Harbour Lights" {
		t.Errorf("a correction does not say the title it places as: %+v", got.Candidates[0].Evidence)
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

type kin map[string]learned.Tie

func (k kin) Kin(_ context.Context, candidates []model.Identification, _ []int64) ([]learned.Tie, error) {
	ties := make([]learned.Tie, len(candidates))
	for index, candidate := range candidates {
		ties[index] = k[candidate.ExternalID.ExternalID]
	}
	return ties, nil
}

func TestRecallSettle(t *testing.T) {
	request := MatchRequest{Units: []inspect.Unit{
		{Media: []inspect.File{{RelPath: "Saga/one.mkv"}}}, {Media: []inspect.File{{RelPath: "Saga/two.mkv"}}},
	}}
	candidate := func(id string, confidence float64) model.Identification {
		return model.Identification{ExternalID: &model.ExternalID{Provider: "p", ExternalID: id}, Confidence: confidence}
	}
	settle := func(ties kin, first UnitMatch, candidates ...model.Identification) UnitMatch {
		found := []UnitMatch{first, {Candidates: candidates, Confidence: BestConfidence(candidates)}}
		return Recall{Relatives: ties}.Settle(context.Background(), request, found, 0.9)[1]
	}
	placed := UnitMatch{WorkID: 1, Confidence: 1}
	got := settle(kin{"b": {Related: true}}, placed, candidate("a", 0.8), candidate("b", 0.8))
	if got.External == nil || got.External.ExternalID != "b" {
		t.Errorf("a related candidate of a tie = %+v", got)
	}
	// Far below the threshold, kinship alone places nothing.
	if got := settle(kin{"b": {Related: true}}, placed, candidate("b", 0.5)); got.External != nil {
		t.Errorf("a weak candidate was placed: %+v", got)
	}
	// Two candidates with the same support stay a tie.
	if got := settle(kin{"a": {Related: true}, "b": {Related: true}}, placed, candidate("a", 0.8), candidate("b", 0.8)); got.External != nil {
		t.Errorf("an equal pair was settled: %+v", got)
	}
	// A neighbour that was itself held supports nothing.
	if got := settle(kin{"b": {Related: true}}, UnitMatch{WorkID: 1, Confidence: 0.5}, candidate("b", 0.85)); got.External != nil {
		t.Errorf("an unrecognised neighbour supported: %+v", got)
	}
}

func TestRecallSettle_TheSameWorkBesideIt(t *testing.T) {
	book := func(second string) MatchRequest {
		return MatchRequest{Units: []inspect.Unit{
			{Media: []inspect.File{{RelPath: "Writer/Tale/tale.epub"}}}, {Media: []inspect.File{{RelPath: "Writer/Tale/" + second}}},
		}}
	}
	found := func() []UnitMatch {
		candidate := model.Identification{ExternalID: &model.ExternalID{Provider: "p", ExternalID: "a"}, Confidence: 0.8}
		return []UnitMatch{{WorkID: 1, Confidence: 1}, {Candidates: []model.Identification{candidate}, Confidence: 0.8}}
	}
	for name, test := range map[string]struct {
		tie    learned.Tie
		second string
		placed bool
	}{
		"another format of it":   {learned.Tie{Work: 1}, "tale.m4b", true},
		"another part of it":     {learned.Tie{Work: 1, Parted: true}, "tale 2.epub", true},
		"a second copy of it":    {learned.Tie{Work: 1}, "tale (2).epub", false},
		"another work, unstated": {learned.Tie{Work: 7, Parted: true}, "other.m4b", false},
	} {
		got := Recall{Relatives: kin{"a": test.tie}}.Settle(context.Background(), book(test.second), found(), 0.9)[1]
		if (got.External != nil) != test.placed {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestRecallSettle_FilesAnsweredOneByOne(t *testing.T) {
	request := MatchRequest{CategoryID: 1, Units: []inspect.Unit{
		{Media: []inspect.File{{RelPath: "Saga/one/a.mkv"}}}, {Media: []inspect.File{{RelPath: "Saga/two/b.mkv"}, {RelPath: "Saga/two/c.mkv"}, {RelPath: "Saga/two/d.mkv"}}},
	}}
	held := UnitMatch{
		Candidates: []model.Identification{{ExternalID: &model.ExternalID{Provider: "p", ExternalID: "a"}, Confidence: 0.8}}, Confidence: 0.8,
		Files: map[string]FileMatch{
			"Saga/two/b.mkv": {Unplaced: true, Parts: []library.PartKey{{MediaRef: "issue:1"}}},
			"Saga/two/c.mkv": {Unplaced: true},
			"Saga/two/d.mkv": {Unplaced: true, Parts: []library.PartKey{{MediaRef: "issue:2"}}},
		},
	}
	work := int64(9)
	held.Candidates[0].WorkID = &work
	rules := &taught{rules: []learned.Rule{{ID: 4, Kind: learned.KindName, Key: "d", WorkID: work, Refuses: true}}}
	recall := Recall{Relatives: kin{"a": {Related: true}}, Rules: rules, Clock: clock.NewFake(time.Unix(0, 0))}
	got := recall.Settle(context.Background(), request, []UnitMatch{{WorkID: 1, Confidence: 1}, held}, 0.9)[1]
	if got.WorkID != work || got.Files["Saga/two/b.mkv"].Unplaced || !got.Files["Saga/two/c.mkv"].Unplaced || !got.Files["Saga/two/d.mkv"].Unplaced {
		t.Errorf("placed = %+v", got)
	}
	// A file already on a work keeps its unit out of it.
	held.Files = map[string]FileMatch{"Saga/two/b.mkv": {Parts: []library.PartKey{{MediaRef: "issue:1"}}}}
	if got := recall.Settle(context.Background(), request, []UnitMatch{{WorkID: 1, Confidence: 1}, held}, 0.9)[1]; got.WorkID != 0 {
		t.Errorf("a unit with a placed file was moved: %+v", got)
	}
}

func TestRecallMatching_ANameWithItsYearSpeaksForOtherReleases(t *testing.T) {
	matched := func(key, relPath string, refuses bool) []learned.Rule {
		rules := &taught{rules: []learned.Rule{{ID: 4, Kind: learned.KindName, Key: key, WorkID: 9, Refuses: refuses}}}
		unit := inspect.Unit{Media: []inspect.File{{RelPath: relPath}}}
		return Recall{Rules: rules, Clock: clock.NewFake(time.Unix(0, 0))}.Matching(context.Background(), MatchRequest{InPlace: true}, unit)
	}
	if got := matched("invented tale 2001", "Invented.Tale.2001.1080p.BluRay.x264-GRP.mkv", false); len(got) != 1 || got[0].Kind != learned.KindPattern {
		t.Errorf("another release of a corrected name = %+v", got)
	}
	// Without a year the stem may be a namesake's, and a refusal holds for its own name only.
	for name, got := range map[string][]learned.Rule{
		"no year":   matched("invented tale", "Invented.Tale.1080p.BluRay.x264-GRP.mkv", false),
		"a refusal": matched("invented tale 2001", "Invented.Tale.2001.1080p.BluRay.x264-GRP.mkv", true),
	} {
		if len(got) != 0 {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestRecallRefusesFile(t *testing.T) {
	rules := &taught{rules: []learned.Rule{{ID: 4, Kind: learned.KindName, Key: "show s01e01", WorkID: 9, Refuses: true}}}
	recall := Recall{Rules: rules, Clock: clock.NewFake(time.Unix(0, 0))}
	refused := func(relPath string, workID int64) bool {
		return recall.RefusesFile(context.Background(), MatchRequest{CategoryID: 1}, relPath, workID)
	}
	if !refused("Show/Show.S01E01.mkv", 9) || refused("Show/Show.S01E02.mkv", 9) || refused("Show/Show.S01E01.mkv", 8) {
		t.Error("a refusal holds for exactly its file name and work")
	}
}

func TestRecallUnrefused(t *testing.T) {
	recall := Recall{Rules: &taught{rules: []learned.Rule{{ID: 4, Kind: learned.KindName, Key: "show s01e01", WorkID: 9, Refuses: true}}}, Clock: clock.NewFake(time.Unix(0, 0))}
	unit := inspect.Unit{Media: []inspect.File{{RelPath: "a/Show.S01E01.mkv"}, {RelPath: "a/Show.S01E02.mkv"}}}
	kept, refused := recall.Unrefused(context.Background(), 1, unit, 9)
	if len(kept.Media) != 1 || kept.Media[0].RelPath != "a/Show.S01E02.mkv" || len(refused) != 1 || refused[0].Got != "Show.S01E01.mkv" {
		t.Errorf("kept %+v, refused %+v", kept.Media, refused)
	}
}
