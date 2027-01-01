package importjob_test

import (
	"context"
	"log/slog"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/importjob"
	"github.com/makearr/Solarr/internal/importing/inspect"
)

// leadingImporter holds its candidates unless one is clearly ahead of the rivals it is asked with, as a real matcher does.
type leadingImporter struct {
	fitting    fittingImporter
	candidates []model.Identification
	off        bool
}

func (l *leadingImporter) HoldsVideo(int64) bool { return true }

func (l *leadingImporter) Fit(unit inspect.Unit) float64 { return l.fitting.Fit(unit) }

func (l *leadingImporter) MediaSizeFloorBytes() int64 { return l.fitting.floor }

func (l *leadingImporter) MatchUnits(_ context.Context, request batch.MatchRequest) []batch.UnitMatch {
	rule := model.LeadRule{On: !l.off && !request.DeferLead, Rivals: request.Rivals}
	return []batch.UnitMatch{batch.UnitMatch{Candidates: l.candidates}.Lead(rule)}
}

func (l *leadingImporter) ImportBatch(ctx context.Context, request batch.Request) (batch.Result, error) {
	match := l.MatchUnits(ctx, batch.MatchRequestOf(request, false))[0]
	decision := library.UnitDecision{UnitID: request.UnitIDs[0], Decision: library.UnitQueue, Reason: "held", Confidence: 0.6, CandidatesJSON: library.CandidatesJSON(match.Candidates)}
	result := batch.Result{Decisions: []library.UnitDecision{decision}, Placements: make([]*library.Placement, 1)}
	if match.ClearLead {
		result.Decisions[0].Decision, result.Decisions[0].WorkID = library.UnitCommit, &l.fitting.workID
		result.Placements[0] = &library.Placement{WorkID: l.fitting.workID}
	}
	return result, nil
}

func candidate(id string, fit float64, contradiction string) model.Identification {
	return model.Identification{
		Strategy: "parse", ExternalID: &model.ExternalID{Provider: "tmdb", ExternalID: id}, Precedence: model.PrecedenceSearched, Confidence: 0.6,
		Fit: &model.Fit{Score: fit, Contradiction: contradiction, Title: "Invented " + id},
	}
}

// The readings of every type are pooled: the unit goes to the type clearly ahead, else it waits with both.
func TestJob_BestMatchPoolsTheReadingsOfOtherTypes(t *testing.T) {
	type outcome struct {
		category  int64
		placed    bool
		readAsTV  bool
		firstRead string
	}
	for name, tc := range map[string]struct {
		film, show       float64
		showType         string
		filmContra       string
		filmOff, showOff bool
		filmNext         float64
		chosen           bool
		noOwn            bool
		certain          bool // the files have the first type's own shape and the other claims nothing in them
		want             outcome
	}{
		"film clearly ahead of the series":   {film: 0.95, show: 0.5, want: outcome{category: 1, placed: true}},
		"series clearly ahead of the film":   {film: 0.5, show: 0.95, want: outcome{category: 2, placed: true}},
		"adult film ahead of the film":       {film: 0.6, show: 0.99, showType: "adult", want: outcome{category: 2, placed: true}},
		"both close":                         {film: 0.88, show: 0.8, want: outcome{category: 1, readAsTV: true}},
		"both close, the other type on top":  {film: 0.8, show: 0.88, want: outcome{category: 1, readAsTV: true, firstRead: "tv"}},
		"the rule switched off":              {film: 0.95, show: 0.5, filmOff: true, want: outcome{category: 1, readAsTV: true}},
		"the rule switched off in the other": {film: 0.5, show: 0.95, showOff: true, want: outcome{category: 1, readAsTV: true, firstRead: "tv"}},
		// The own type's lead (0.80 against 0.50) is final only after the other type, at 0.95, was asked.
		"own lead, the other type ahead":  {film: 0.80, filmNext: 0.50, show: 0.95, want: outcome{category: 2, placed: true}},
		"own lead, the other type close":  {film: 0.80, filmNext: 0.50, show: 0.90, want: outcome{category: 1, readAsTV: true, firstRead: "tv"}},
		"own lead, nothing else reads it": {film: 0.80, filmNext: 0.50, want: outcome{category: 1, placed: true}},
		"own lead, the other type far":    {film: 0.80, filmNext: 0.50, show: 0.40, want: outcome{category: 1, placed: true}},
		"chosen library, the other ahead": {film: 0.80, filmNext: 0.50, show: 0.95, chosen: true, want: outcome{category: 1, readAsTV: true, firstRead: "tv"}},
		"chosen library, own lead stands": {film: 0.80, filmNext: 0.50, show: 0.40, chosen: true, want: outcome{category: 1, placed: true}},
		// A held series imported into the film library: nothing of the library's own, never placed, shown with the reading.
		"chosen library, nothing of its own":            {noOwn: true, show: 0.95, chosen: true, want: outcome{category: 1, readAsTV: true, firstRead: "tv"}},
		"a namesake of a type the shape speaks against": {film: 0.80, filmNext: 0.60, show: 1, showType: "adult", certain: true, want: outcome{category: 1, placed: true}},
		"a namesake where the own type is unsure":       {film: 0.70, show: 1, showType: "adult", certain: true, want: outcome{category: 1, readAsTV: true}},
		"a namesake, chosen library":                    {film: 0.80, show: 1, showType: "adult", certain: true, chosen: true, want: outcome{category: 1, placed: true}},
		"a hard fact against the best":                  {film: 0.95, show: 0.5, filmContra: "year", want: outcome{category: 1, readAsTV: true}},
	} {
		showType := "tv"
		if tc.showType != "" {
			showType = tc.showType
		}
		fx := newFixture(t, "Film.2001.mkv")
		writeFile(t, fx.fsys, filepath.Join(root, "Film.2001.mkv"), 400*1024)
		workID := seedWork(t, fx)
		fits := func(fit float64) fittingImporter {
			return fittingImporter{fits: map[string]float64{".mkv": fit}, floor: 300 * 1024, workID: workID}
		}
		ownFit, otherFit := 0.6, 0.3
		if tc.certain {
			ownFit, otherFit = batch.FitCertain, 0
		}
		films := &leadingImporter{fitting: fits(ownFit), candidates: []model.Identification{candidate("1", tc.film, tc.filmContra)}, off: tc.filmOff}
		if tc.noOwn {
			films.candidates = nil
		}
		if tc.filmNext > 0 {
			films.candidates = append(films.candidates, candidate("3", tc.filmNext, ""))
		}
		shows := &leadingImporter{fitting: fits(otherFit), candidates: []model.Identification{candidate("2", tc.show, "")}, off: tc.showOff}
		if tc.show == 0 {
			shows.candidates = nil
		}
		job := importjob.NewJob(importjob.Config{
			FS: fx.fsys, Sessions: fx.sessions(), Policy: fixedPolicy(0.9), Packs: library.NewPacks(fx.store),
			Importers: map[string]batch.Importer{"movie": films, showType: shows}, Unassigned: "movie",
			Libraries: func() []importjob.Library {
				return []importjob.Library{{CategoryID: 1, MediaType: "movie", General: true}, {CategoryID: 2, MediaType: showType, General: true}}
			},
			Clock: fx.clock, Logger: slog.New(slog.DiscardHandler),
		})
		payload := importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual, BestMatch: !tc.chosen}
		if tc.chosen {
			category := int64(1)
			payload.CategoryID = &category
		}
		if err := fx.run(t, job, payload); err != nil {
			t.Fatalf("%s: Run: %v", name, err)
		}
		done, err := fx.sessions().List(t.Context(), library.ImportDone, false)
		if err != nil || len(done) != 1 {
			t.Fatalf("%s: sessions = %+v, %v", name, done, err)
		}
		units, err := fx.sessions().ListUnits(t.Context(), done[0].ID)
		if err != nil || len(units) != 1 {
			t.Fatalf("%s: units = %+v, %v", name, units, err)
		}
		candidates, err := library.UnitCandidates(units[0].CandidatesJSON)
		if err != nil {
			t.Fatalf("%s: candidates: %v", name, err)
		}
		got := outcome{category: 1, placed: units[0].Decision == library.UnitCommit}
		if units[0].CategoryID != nil {
			got.category = *units[0].CategoryID
		}
		for i, one := range candidates {
			if one.OtherType() == "" || got.placed {
				continue
			}
			got.readAsTV = true
			if i == 0 {
				got.firstRead = one.OtherType()
			}
			if one.ExternalID != nil {
				t.Errorf("%s: a reading of another type keeps an id: %+v", name, one.ExternalID)
			}
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: outcome = %+v, want %+v", name, got, tc.want)
		}
	}
}

// A library scan weighs a unit against what the other types are sure of or find.
func TestReadings_NamesWhatOtherTypesReadWithoutTheirIDs(t *testing.T) {
	shows := &judgingReader{match: batch.UnitMatch{Confidence: 0.97, Title: "Invented Show", External: &model.ExternalID{Provider: "tvdb", ExternalID: "7", Date: "2001"}}}
	got := importjob.Readings(t.Context(), map[string]batch.Importer{"movie": &leadingImporter{}, "tv": shows},
		[]importjob.Library{{CategoryID: 1, MediaType: "movie"}, {CategoryID: 2, MediaType: "tv"}}, "movie", "/library",
		inspect.Unit{Media: []inspect.File{{RelPath: "Film.2001.mkv", SizeBytes: 1 << 30, Class: inspect.ClassMedia}}})
	want := []model.Identification{{
		Strategy: model.EvidenceOtherType, Precedence: model.PrecedenceSearched, Confidence: 0.97, Fit: &model.Fit{Score: 0.97},
		Evidence: []model.MatchEvidence{{Kind: "parse", Detail: "Invented Show"}, {Kind: model.EvidenceOtherType, Detail: "tv"}, {Kind: "date", Detail: "2001"}},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Readings = %+v, want %+v", got, want)
	}
	if shows.categoryID != 2 || shows.threshold <= model.FolderLooseMatch {
		t.Errorf("asked library %d at %v, want the series library above a loose match", shows.categoryID, shows.threshold)
	}
}

type judgingReader struct {
	match      batch.UnitMatch
	categoryID int64
	threshold  float64
}

func (r *judgingReader) HoldsVideo(int64) bool { return true }

func (r *judgingReader) MatchUnits(_ context.Context, request batch.MatchRequest) []batch.UnitMatch {
	r.categoryID, r.threshold = request.CategoryID, request.Threshold
	return []batch.UnitMatch{r.match}
}

func (r *judgingReader) ImportBatch(context.Context, batch.Request) (batch.Result, error) {
	return batch.Result{}, nil
}

// A scan asks every type that could read the unit, not only the best fitting one.
// A season's files read as another type's namesake are weighed at half in a library scan too.
func TestReadings_HalvesANamesakeTheShapeSpeaksAgainst(t *testing.T) {
	unit := inspect.Unit{Media: []inspect.File{{RelPath: "Invented.S01E01.mkv", SizeBytes: 1 << 30, Class: inspect.ClassMedia}}}
	for name, tc := range map[string]struct {
		ownFit, otherFit, want float64
		contradiction          string
	}{
		"own shape, nothing claimed":  {batch.FitCertain, 0, 0.5, "shape"},
		"own shape, the other claims": {batch.FitCertain, batch.FitPossible, 1, ""},
		"no shape of its own":         {batch.FitLikely, 0, 1, ""},
	} {
		own := &leadingImporter{fitting: fittingImporter{fits: map[string]float64{".mkv": tc.ownFit}}}
		other := &leadingImporter{fitting: fittingImporter{fits: map[string]float64{".mkv": tc.otherFit}}, candidates: []model.Identification{candidate("2", 1, "")}, off: true}
		got := importjob.Readings(t.Context(), map[string]batch.Importer{"tv": own, "adult": other},
			[]importjob.Library{{CategoryID: 1, MediaType: "tv"}, {CategoryID: 2, MediaType: "adult"}}, "tv", "/library", unit)
		if len(got) != 1 || got[0].Fit.Score != tc.want || got[0].Confidence != tc.want || got[0].Fit.Contradiction != tc.contradiction {
			t.Errorf("%s: Readings = %+v, want fit %v against %q", name, got, tc.want, tc.contradiction)
		}
	}
}

func TestReadings_AsksEveryType(t *testing.T) {
	sure := func(title string) *judgingReader {
		return &judgingReader{match: batch.UnitMatch{Confidence: 0.97, Title: title, WorkID: 3}}
	}
	got := importjob.Readings(t.Context(), map[string]batch.Importer{
		"movie": &leadingImporter{}, "tv": sure("a"), "adult": sure("b"), "book": sure("c"), "comic": sure("d"),
	}, []importjob.Library{
		{CategoryID: 1, MediaType: "movie"}, {CategoryID: 2, MediaType: "tv"}, {CategoryID: 3, MediaType: "adult"},
		{CategoryID: 4, MediaType: "book"}, {CategoryID: 5, MediaType: "comic"},
	}, "movie", "/library", inspect.Unit{Media: []inspect.File{{RelPath: "Film.2001.mkv", SizeBytes: 1 << 30, Class: inspect.ClassMedia}}})
	if len(got) != 4 {
		t.Errorf("readings = %+v, want one of every other type", got)
	}
}

// A reading that is a work already held is named by that work's title.
func TestJob_AChosenLibraryIsToldTheHeldSeriesByName(t *testing.T) {
	fx := newFixture(t, "Film.2001.mkv")
	writeFile(t, fx.fsys, filepath.Join(root, "Film.2001.mkv"), 400*1024)
	fits := fittingImporter{fits: map[string]float64{".mkv": 0.6}, floor: 300 * 1024}
	films := &leadingImporter{fitting: fits}
	shows := &judgingReader{match: batch.UnitMatch{Confidence: 0.97, WorkID: 7}}
	job := importjob.NewJob(importjob.Config{
		FS: fx.fsys, Sessions: fx.sessions(), Policy: fixedPolicy(0.9), Packs: library.NewPacks(fx.store),
		Importers: map[string]batch.Importer{"movie": films, "tv": shows}, Unassigned: "movie",
		Libraries: func() []importjob.Library {
			return []importjob.Library{{CategoryID: 1, MediaType: "movie", General: true}, {CategoryID: 2, MediaType: "tv", General: true}}
		},
		WorkTitle: func(context.Context, int64) (string, error) { return "Invented Show", nil },
		Clock:     fx.clock, Logger: slog.New(slog.DiscardHandler),
	})
	category := int64(1)
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual, CategoryID: &category}); err != nil {
		t.Fatal(err)
	}
	done, err := fx.sessions().List(t.Context(), library.ImportDone, false)
	if err != nil || len(done) != 1 {
		t.Fatalf("sessions = %+v, %v", done, err)
	}
	units, err := fx.sessions().ListUnits(t.Context(), done[0].ID)
	if err != nil || len(units) != 1 {
		t.Fatalf("units = %+v, %v", units, err)
	}
	candidates, err := library.UnitCandidates(units[0].CandidatesJSON)
	if err != nil || len(candidates) != 1 || candidates[0].OtherType() != "tv" || candidates[0].Parsed() != "Invented Show" || units[0].Decision != library.UnitQueue {
		t.Errorf("unit = %+v, candidates %+v (%v); want it held, read as the series by name", units[0], candidates, err)
	}
}
