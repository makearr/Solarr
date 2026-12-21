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

func (l *leadingImporter) Fit(unit inspect.Unit) float64 { return l.fitting.Fit(unit) }

func (l *leadingImporter) MediaSizeFloorBytes() int64 { return l.fitting.floor }

func (l *leadingImporter) MatchUnits(_ context.Context, request batch.MatchRequest) []batch.UnitMatch {
	rule := model.LeadRule{On: !l.off && len(request.Rivals) > 0, Rivals: request.Rivals}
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
		want             outcome
	}{
		"film clearly ahead of the series":   {film: 0.95, show: 0.5, want: outcome{category: 1, placed: true}},
		"series clearly ahead of the film":   {film: 0.5, show: 0.95, want: outcome{category: 2, placed: true}},
		"adult film ahead of the film":       {film: 0.6, show: 0.99, showType: "adult", want: outcome{category: 2, placed: true}},
		"both close":                         {film: 0.88, show: 0.8, want: outcome{category: 1, readAsTV: true}},
		"both close, the other type on top":  {film: 0.8, show: 0.88, want: outcome{category: 1, readAsTV: true, firstRead: "tv"}},
		"the rule switched off":              {film: 0.95, show: 0.5, filmOff: true, want: outcome{category: 1, readAsTV: true}},
		"the rule switched off in the other": {film: 0.5, show: 0.95, showOff: true, want: outcome{category: 1, readAsTV: true, firstRead: "tv"}},
		"a hard fact against the best":       {film: 0.95, show: 0.5, filmContra: "year", want: outcome{category: 1, readAsTV: true}},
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
		films := &leadingImporter{fitting: fits(0.6), candidates: []model.Identification{candidate("1", tc.film, tc.filmContra)}, off: tc.filmOff}
		shows := &leadingImporter{fitting: fits(0.3), candidates: []model.Identification{candidate("2", tc.show, "")}, off: tc.showOff}
		job := importjob.NewJob(importjob.Config{
			FS: fx.fsys, Sessions: fx.sessions(), Policy: fixedPolicy(0.9), Packs: library.NewPacks(fx.store),
			Importers: map[string]batch.Importer{"movie": films, showType: shows}, Unassigned: "movie",
			Libraries: func() []importjob.Library {
				return []importjob.Library{{CategoryID: 1, MediaType: "movie", General: true}, {CategoryID: 2, MediaType: showType, General: true}}
			},
			Clock: fx.clock, Logger: slog.New(slog.DiscardHandler),
		})
		if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual, BestMatch: true}); err != nil {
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

func (r *judgingReader) MatchUnits(_ context.Context, request batch.MatchRequest) []batch.UnitMatch {
	r.categoryID, r.threshold = request.CategoryID, request.Threshold
	return []batch.UnitMatch{r.match}
}

func (r *judgingReader) ImportBatch(context.Context, batch.Request) (batch.Result, error) {
	return batch.Result{}, nil
}
