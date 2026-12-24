package works

import (
	"context"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
)

type resolvedAs struct {
	UnitPlacer
	workID int64
}

func (r resolvedAs) MatchUnits(_ context.Context, request batch.MatchRequest) []batch.UnitMatch {
	matches := make([]batch.UnitMatch, len(request.Units))
	for i := range matches {
		matches[i] = batch.UnitMatchOf(r.workID, nil)
	}
	return matches
}

func importerOf(work resolvedAs) Importer {
	return NewImporter(ImporterConfig{Units: work, Matcher: work})
}

func unitOf(size int64) inspect.Unit {
	return inspect.Unit{Media: []inspect.File{{SizeBytes: size / 2}, {SizeBytes: size}}}
}

// A film download with an extras folder that sorts first must still place the film.
func TestVisitOrder_ASeededDownloadTriesItsLargestUnitFirst(t *testing.T) {
	units := []inspect.Unit{unitOf(25), unitOf(900), unitOf(25)}

	if got, want := visitOrder(units, true), []int{1, 0, 2}; !slices.Equal(got, want) {
		t.Errorf("seeded order = %v, want %v", got, want)
	}
	if got, want := visitOrder(units, false), []int{0, 1, 2}; !slices.Equal(got, want) {
		t.Errorf("unseeded order = %v, want request order %v", got, want)
	}
}

// A preview holds a unit that resolved to a work for a person, and says it resolved: confidence 1, the work named.
func TestImportBatch_APreviewHoldsAResolvedUnitAtFullConfidence(t *testing.T) {
	importer := importerOf(resolvedAs{workID: 41})
	result, err := importer.ImportBatch(t.Context(), batch.Request{Units: []inspect.Unit{unitOf(10)}, UnitIDs: []int64{1}, Preview: true})
	if err != nil {
		t.Fatal(err)
	}
	workID := int64(41)
	want := library.UnitDecision{UnitID: 1, Decision: library.UnitQueue, Reason: batch.ReasonPreview, Confidence: 1, WorkID: &workID}
	if got := result.Decisions[0]; got.UnitID != want.UnitID || got.Decision != want.Decision || got.Reason != want.Reason ||
		got.Confidence != want.Confidence || got.WorkID == nil || *got.WorkID != workID {
		t.Errorf("decision = %+v, want %+v", got, want)
	}
}

// A unit whose files resolve to another work than its names did is held for a person, not placed.
func TestImportBatch_AUnitWhoseNamesAndFilesDisagreeWaitsForAPerson(t *testing.T) {
	importer := importerOf(resolvedAs{workID: 41})
	request := batch.Request{
		Units: []inspect.Unit{unitOf(10)}, UnitIDs: []int64{1},
		Names: []batch.UnitMatch{{WorkID: 7, Confidence: 1}},
	}
	result, err := importer.ImportBatch(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if got := result.Decisions[0]; got.Decision != library.UnitQueue || got.Reason != batch.ReasonNameDisagrees || result.Placements[0] != nil {
		t.Errorf("decision = %+v placement = %v, want queued as %q", got, result.Placements[0], batch.ReasonNameDisagrees)
	}
}

// The name stage shows a resolved work at full confidence and nothing for a unit its names cannot place.
func TestMatchUnits_NamesOnlyShowTheWorkTheNamesResolveTo(t *testing.T) {
	matches := importerOf(resolvedAs{workID: 41}).MatchUnits(t.Context(), batch.MatchRequest{Units: []inspect.Unit{unitOf(10)}, NamesOnly: true})
	if len(matches) != 1 || matches[0].WorkID != 41 || !matches[0].Matched() {
		t.Errorf("matches = %+v, want work 41 matched", matches)
	}
	none := importerOf(resolvedAs{}).MatchUnits(t.Context(), batch.MatchRequest{Units: []inspect.Unit{unitOf(10)}, NamesOnly: true})
	if none[0].Matched() {
		t.Errorf("a unit the names cannot place matched: %+v", none[0])
	}
}

// named resolves the unit whose first file has the name, and no other.
type named struct {
	UnitPlacer
	file string
}

func (n named) MatchUnits(_ context.Context, request batch.MatchRequest) []batch.UnitMatch {
	matches := make([]batch.UnitMatch, len(request.Units))
	for i, unit := range request.Units {
		if unit.Media[0].RelPath == n.file {
			matches[i] = batch.UnitMatchOf(41, nil)
		}
	}
	return matches
}

func TestImportBatch_ASmallClipBesideTheFilmIsLeftOut(t *testing.T) {
	video := func(relPath string, small bool) inspect.Unit {
		return inspect.Unit{Media: []inspect.File{{RelPath: relPath, SizeBytes: 10, Small: small}}}
	}
	importer := NewImporter(ImporterConfig{Noun: "film", Matcher: named{file: "Film/film.mkv"}})
	units := []inspect.Unit{video("Film/film.mkv", false), video("Film/clip.mkv", true), video("Film/other.mkv", false), video("Else/clip.mkv", true)}
	result, err := importer.ImportBatch(t.Context(), batch.Request{Units: units, UnitIDs: []int64{1, 2, 3, 4}, Preview: true})
	if err != nil {
		t.Fatal(err)
	}
	const none = "no film of the library was found in it"
	want := [][2]string{{library.UnitQueue, batch.ReasonPreview}, {library.UnitSkip, batch.ReasonClip}, {library.UnitQueue, none}, {library.UnitQueue, none}}
	for index, decision := range result.Decisions {
		if got := [2]string{decision.Decision, decision.Reason}; got != want[index] {
			t.Errorf("%s = %v, want %v", units[index].Media[0].RelPath, got, want[index])
		}
	}
}
