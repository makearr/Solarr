package importjob_test

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"math"
	"path"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/importjob"
	"github.com/makearr/Solarr/internal/importing/inspect"
)

// fittingImporter fits a unit by its files' extensions, and holds what it is handed as resolved but waiting to place.
type fittingImporter struct {
	fits   map[string]float64
	floor  int64
	workID int64
	handed []handedUnit
	held   []batch.HeldRequest
}

type handedUnit struct {
	directory  string
	categoryID int64
	files      int
}

// HoldsVideo makes the fakes video types, as the ones they stand for are.
func (f *fittingImporter) HoldsVideo(int64) bool { return true }

func (f *fittingImporter) Fit(unit inspect.Unit) float64 {
	var fit float64
	for _, file := range unit.Media {
		fit = f.fits[path.Ext(file.RelPath)]
		if fit == 0 {
			return 0
		}
	}
	return fit
}

func (f *fittingImporter) MediaSizeFloorBytes() int64 { return f.floor }

func (f *fittingImporter) ImportBatch(_ context.Context, request batch.Request) (batch.Result, error) {
	result := batch.Result{Placements: make([]*library.Placement, len(request.Units))}
	for index, unit := range request.Units {
		f.handed = append(f.handed, handedUnit{directory: unit.Directory, categoryID: request.CategoryID, files: len(unit.Media)})
		result.Decisions = append(result.Decisions,
			batch.WaitToPlace(library.UnitDecision{UnitID: request.UnitIDs[index]}, f.workID, errors.New("no root yet")))
	}
	return result, nil
}

func (f *fittingImporter) CommitHeld(_ context.Context, request batch.HeldRequest) (library.Placement, error) {
	f.held = append(f.held, request)
	return library.Placement{WorkID: f.workID}, nil
}

// routedUnit is what a session recorded of one unit, for comparing whole.
type routedUnit struct {
	categoryID      int64
	files           int64
	decision, cause string
}

func routedUnits(t *testing.T, fx *fixture, sessionID int64) map[string]routedUnit {
	t.Helper()
	units, err := fx.sessions().ListUnits(t.Context(), sessionID)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]routedUnit{}
	for _, unit := range units {
		row := routedUnit{files: unit.FileCount, decision: unit.Decision, cause: unit.Reason}
		if unit.CategoryID != nil {
			row.categoryID = *unit.CategoryID
		}
		got[unit.RelPath] = row
	}
	return got
}

// bestMatchFixture is an album, an episode beside a sample too small for TV, such a sample alone, a video no type takes and a file two types
// fit equally, imported with Best match into a music library and three TV libraries.
func bestMatchFixture(t *testing.T) (*fixture, *fittingImporter, *fittingImporter, int64) {
	t.Helper()
	fx := newFixture(t, "Album/01.flac", "Album/02.flac", "Clip/clip.avi", "Show/sample.mkv", "Teaser/teaser.mkv")
	writeFile(t, fx.fsys, filepath.Join(root, "Show/Show.S01E01.mkv"), 400*1024)
	writeFile(t, fx.fsys, filepath.Join(root, "Odd/a.ogg"), 400*1024)
	workID := seedWork(t, fx)
	music := &fittingImporter{fits: map[string]float64{".flac": 0.6, ".ogg": 0.6}, workID: workID}
	tv := &fittingImporter{fits: map[string]float64{".mkv": 0.9, ".ogg": 0.6}, floor: 300 * 1024, workID: workID}
	job := importjob.NewJob(importjob.Config{
		FS: fx.fsys, Sessions: fx.sessions(), Policy: fixedPolicy(0.9), Packs: library.NewPacks(fx.store),
		Importers: map[string]batch.Importer{"music": music, "tv": tv}, Unassigned: "music",
		Libraries: func() []importjob.Library {
			return []importjob.Library{
				{CategoryID: 1, MediaType: "music", General: true, Rank: 5},
				{CategoryID: 2, MediaType: "tv", General: true, Rank: 5},
				{CategoryID: 3, MediaType: "tv", Rank: 0},
				{CategoryID: 4, MediaType: "tv", General: true, Rank: 1},
			}
		},
		Clock: fx.clock, Logger: slog.New(slog.DiscardHandler),
	})
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual, BestMatch: true}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	done, err := fx.sessions().List(t.Context(), library.ImportDone, false)
	if err != nil || len(done) != 1 {
		t.Fatalf("sessions = %+v, %v", done, err)
	}
	return fx, music, tv, done[0].ID
}

// Each unit goes to a library of the type its files fit best, with only the files that type takes; the general TV
// library of the highest priority wins over a narrowed one, a tie waits for a library and what no type fits is skipped.
func TestJob_BestMatchRoutesEachUnitToTheLibraryItFits(t *testing.T) {
	fx, music, tv, sessionID := bestMatchFixture(t)

	waiting := "no root yet"
	want := map[string]routedUnit{
		"Album":  {categoryID: 1, files: 2, decision: library.UnitCommit, cause: waiting},
		"Clip":   {files: 1, decision: library.UnitSkip, cause: batch.ReasonNoLibraryFits},
		"Teaser": {files: 1, decision: library.UnitSkip, cause: batch.ReasonTooSmall},
		"Odd":    {files: 1, decision: library.UnitCommit, cause: waiting},
		"Show":   {categoryID: 4, files: 1, decision: library.UnitCommit, cause: waiting},
	}
	if got := routedUnits(t, fx, sessionID); !reflect.DeepEqual(got, want) {
		t.Errorf("units = %+v\nwant    %+v", got, want)
	}
	if want := []handedUnit{{"Album", 1, 2}, {"Odd", 0, 1}}; !reflect.DeepEqual(music.handed, want) {
		t.Errorf("music was handed %+v, want %+v", music.handed, want)
	}
	if want := []handedUnit{{"Show", 4, 1}}; !reflect.DeepEqual(tv.handed, want) {
		t.Errorf("tv was handed %+v, want %+v", tv.handed, want)
	}
}

// What a Best match session could not place yet is retried into each unit's own library, and a unit with none waits.
func TestManualCommitter_PlaceUnplacedPlacesEachRoutedUnitIntoItsOwnLibrary(t *testing.T) {
	fx, music, tv, sessionID := bestMatchFixture(t)
	sessions := fx.sessions()
	retried, err := sessions.SessionsWithUnplacedCommits(t.Context(), 0, 10)
	if err != nil || !reflect.DeepEqual(retried, []int64{sessionID}) {
		t.Fatalf("sessions to retry = %v, %v; want the Best match session although it has no library", retried, err)
	}

	manual := importjob.NewManualCommitter(fx.fsys, sessions, library.NewPacks(fx.store), func(categoryID int64) batch.Importer {
		if categoryID == 1 {
			return music
		}
		return tv
	})
	placed, errs := manual.PlaceUnplaced(t.Context(), sessionID)
	if placed != 2 || len(errs) != 0 {
		t.Fatalf("PlaceUnplaced = %d, %v; want the album and the episode placed", placed, errs)
	}
	got := map[string]int64{}
	for _, request := range append(append([]batch.HeldRequest(nil), music.held...), tv.held...) {
		got[request.Unit.Directory] = request.CategoryID
	}
	if want := map[string]int64{"Album": 1, "Show": 4}; !reflect.DeepEqual(got, want) {
		t.Errorf("placed into %v, want %v", got, want)
	}
}

// unidentifyingImporter fits a unit and holds it with no work, as sure of it as confidence (its best candidate).
type unidentifyingImporter struct {
	fitting    fittingImporter
	candidates string
	confidence float64
}

func (u *unidentifyingImporter) HoldsVideo(int64) bool { return true }

func (u *unidentifyingImporter) Fit(unit inspect.Unit) float64 { return u.fitting.Fit(unit) }

func (u *unidentifyingImporter) MediaSizeFloorBytes() int64 { return u.fitting.floor }

func (u *unidentifyingImporter) MatchUnits(ctx context.Context, request batch.MatchRequest) []batch.UnitMatch {
	return u.fitting.MatchUnits(ctx, request)
}

func (u *unidentifyingImporter) ImportBatch(_ context.Context, request batch.Request) (batch.Result, error) {
	result := batch.Result{Placements: make([]*library.Placement, len(request.Units))}
	for index := range request.Units {
		result.Decisions = append(result.Decisions, library.UnitDecision{
			UnitID: request.UnitIDs[index], Decision: library.UnitQueue, Reason: "nothing found", Confidence: u.confidence, CandidatesJSON: u.candidates,
		})
	}
	return result, nil
}

// judgingImporter is a second opinion as sure of a unit as sure: it resolves its work and holds it unplaced, and, as a
// real importer does, resolves nothing below the threshold it is asked at unless ignoresThreshold.
type judgingImporter struct {
	fitting          fittingImporter
	sure             float64
	ignoresThreshold bool
	places           bool
	askedAt          []float64
}

func (u *judgingImporter) HoldsVideo(int64) bool { return true }

func (u *judgingImporter) Fit(unit inspect.Unit) float64 { return u.fitting.Fit(unit) }

func (u *judgingImporter) MediaSizeFloorBytes() int64 { return u.fitting.floor }

func (u *judgingImporter) MatchUnits(ctx context.Context, request batch.MatchRequest) []batch.UnitMatch {
	return u.fitting.MatchUnits(ctx, request)
}

func (u *judgingImporter) ImportBatch(_ context.Context, request batch.Request) (batch.Result, error) {
	result := batch.Result{Placements: make([]*library.Placement, len(request.Units))}
	for index := range request.Units {
		u.askedAt = append(u.askedAt, request.Threshold)
		decision := library.UnitDecision{UnitID: request.UnitIDs[index], Decision: library.UnitQueue, Reason: "held", Confidence: u.sure}
		if u.sure >= request.Threshold || u.ignoresThreshold {
			decision.WorkID = &u.fitting.workID
		}
		if u.places && decision.WorkID != nil {
			decision.Decision = library.UnitCommit
			result.Placements[index] = &library.Placement{WorkID: u.fitting.workID}
		}
		result.Decisions = append(result.Decisions, decision)
	}
	return result, nil
}

// offerOutcome is what a Best match import made of a film unit its own type held: the library its row ended in, whether
// it carries a work, and the thresholds each other type was asked at.
type offerOutcome struct {
	category int64
	hasWork  bool
	tvAsked  []float64
	adult    []float64
}

// A unit its own type held weakly goes to another type only when that one is strictly surer and clears the threshold,
// never on a loose match; a unit nothing was found for may ask several types, a weak match only the best fitting one.
func TestJob_BestMatchOffersAWeakUnitToASurerType(t *testing.T) {
	above := func(x float64) float64 { return math.Nextafter(x, 2) }
	for name, tc := range map[string]struct {
		threshold        float64
		incumbent        float64
		candidates       string
		ownFit           float64
		tvFit, tvSure    float64
		ignoresThreshold bool
		places           bool
		adultSure        float64
		want             offerOutcome
	}{
		"nothing found, another type sure": {
			threshold: 0.9, tvFit: 0.3, tvSure: 1,
			want: offerOutcome{category: 2, hasWork: true, tvAsked: []float64{above(0.9)}},
		},
		"nothing found, a type claiming any video and sure": {
			threshold: 0.9, tvFit: 0.1, tvSure: 1,
			want: offerOutcome{category: 2, hasWork: true, tvAsked: []float64{above(0.9)}},
		},
		"nothing found, another type only loosely sure, then the next": {
			threshold: 0.9, tvFit: 0.3, tvSure: 0.9, adultSure: 0.95,
			want: offerOutcome{category: 3, hasWork: true, tvAsked: []float64{above(0.9)}, adult: []float64{above(0.9)}},
		},
		"a loose answer from a type that ignores the threshold": {
			threshold: 0.9, tvFit: 0.3, tvSure: 0.9, ignoresThreshold: true,
			want: offerOutcome{category: 1, tvAsked: []float64{above(0.9)}, adult: []float64{above(0.9)}},
		},
		"what another type placed is recorded however sure it says it is": {
			threshold: 0.9, tvFit: 0.3, tvSure: 0.9, ignoresThreshold: true, places: true,
			want: offerOutcome{category: 2, hasWork: true, tvAsked: []float64{above(0.9)}},
		},
		"weak candidates, another type surer": {
			threshold: 0.9, incumbent: 0.6, candidates: `[{"strategy":"parse","confidence":0.6}]`, tvFit: 0.3, tvSure: 0.95,
			want: offerOutcome{category: 2, hasWork: true, tvAsked: []float64{above(0.9)}},
		},
		"weak candidates ask the best fitting type only": {
			threshold: 0.9, incumbent: 0.6, candidates: `[{"strategy":"parse","confidence":0.6}]`, tvFit: 0.3, tvSure: 0.5, adultSure: 1,
			want: offerOutcome{category: 1, tvAsked: []float64{above(0.9)}},
		},
		"a match sure past the threshold is not offered": {
			threshold: 0.9, incumbent: 0.95, candidates: `[{"strategy":"parse","confidence":0.95}]`, tvFit: 0.3, tvSure: 1,
			want: offerOutcome{category: 1},
		},
		"an answer no surer than the weak incumbent": {
			threshold: 1, incumbent: 0.95, candidates: `[{"strategy":"parse","confidence":0.95}]`, tvFit: 0.3, tvSure: 0.95, ignoresThreshold: true,
			want: offerOutcome{category: 1, tvAsked: []float64{1}},
		},
		"a unit naming its own type outright is not offered": {
			threshold: 0.9, incumbent: 0.6, candidates: `[{"strategy":"parse","confidence":0.6}]`, ownFit: batch.FitDecisive, tvFit: 0.3, tvSure: 1,
			want: offerOutcome{category: 1},
		},
		"an answer clearing a strict threshold": {
			threshold: 1, incumbent: 0.95, candidates: `[{"strategy":"parse","confidence":0.95}]`, tvFit: 0.3, tvSure: 1,
			want: offerOutcome{category: 2, hasWork: true, tvAsked: []float64{1}},
		},
	} {
		fx := newFixture(t, "Film.2001.mkv")
		writeFile(t, fx.fsys, filepath.Join(root, "Film.2001.mkv"), 400*1024)
		workID := seedWork(t, fx)
		ownFit := cmp.Or(tc.ownFit, 0.6)
		films := &unidentifyingImporter{
			fitting: fittingImporter{fits: map[string]float64{".mkv": ownFit}, floor: 300 * 1024}, candidates: tc.candidates, confidence: tc.incumbent,
		}
		shows := &judgingImporter{
			fitting: fittingImporter{fits: map[string]float64{".mkv": tc.tvFit}, floor: 300 * 1024, workID: workID}, sure: tc.tvSure, ignoresThreshold: tc.ignoresThreshold, places: tc.places,
		}
		scenes := &judgingImporter{fitting: fittingImporter{fits: map[string]float64{".mkv": 0.05}, floor: 300 * 1024, workID: workID}, sure: tc.adultSure}
		job := importjob.NewJob(importjob.Config{
			FS: fx.fsys, Sessions: fx.sessions(), Policy: fixedPolicy(tc.threshold), Packs: library.NewPacks(fx.store),
			Importers: map[string]batch.Importer{"movie": films, "tv": shows, "adult": scenes}, Unassigned: "movie",
			Libraries: func() []importjob.Library {
				return []importjob.Library{
					{CategoryID: 1, MediaType: "movie", General: true}, {CategoryID: 2, MediaType: "tv", General: true}, {CategoryID: 3, MediaType: "adult", General: true},
				}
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
		got := offerOutcome{category: 1, hasWork: units[0].WorkID != nil, tvAsked: shows.askedAt, adult: scenes.askedAt}
		if units[0].CategoryID != nil {
			got.category = *units[0].CategoryID
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %+v, want %+v", name, got, tc.want)
		}
	}
}

// routingImporter asks the request's rules about each unit, as the import pipeline does, before the base importer takes it.
type routingImporter struct{ *fittingImporter }

func (r routingImporter) ImportBatch(ctx context.Context, request batch.Request) (batch.Result, error) {
	if request.Route != nil {
		for _, unitID := range request.UnitIDs {
			request.Route(ctx, unitID, batch.Facts{Title: "Invented Carols"})
		}
	}
	return r.fittingImporter.ImportBatch(ctx, request)
}

// A Best match unit is recorded in the library the rules name, where a retry then places it.
func TestJob_BestMatchRecordsAUnitInTheLibraryItsRulesName(t *testing.T) {
	fx := newFixture(t, "Album/01.flac")
	music := &fittingImporter{fits: map[string]float64{".flac": 0.6}, workID: seedWork(t, fx)}
	var asked []string
	job := importjob.NewJob(importjob.Config{
		FS: fx.fsys, Sessions: fx.sessions(), Policy: fixedPolicy(0.9), Packs: library.NewPacks(fx.store),
		Importers: map[string]batch.Importer{"music": routingImporter{music}}, Unassigned: "music",
		Libraries: func() []importjob.Library {
			return []importjob.Library{{CategoryID: 1, MediaType: "music", General: true}}
		},
		Rules: func(_ context.Context, mediaType string, facts batch.Facts) (int64, error) {
			asked = append(asked, mediaType+": "+facts.Title)
			return 6, nil
		},
		Clock: fx.clock, Logger: slog.New(slog.DiscardHandler),
	})
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual, BestMatch: true}); err != nil {
		t.Fatal(err)
	}
	done, err := fx.sessions().List(t.Context(), library.ImportDone, false)
	if err != nil || len(done) != 1 {
		t.Fatalf("sessions = %+v, %v", done, err)
	}
	want := map[string]routedUnit{"Album": {categoryID: 6, files: 1, decision: library.UnitCommit, cause: "no root yet"}}
	if got := routedUnits(t, fx, done[0].ID); !reflect.DeepEqual(got, want) || !reflect.DeepEqual(asked, []string{"music: Invented Carols"}) {
		t.Errorf("units = %+v, asked %v", got, asked)
	}
}

// twoWorksImporter reads every file's name as a work of its own.
type twoWorksImporter struct{ *fittingImporter }

func (twoWorksImporter) InspectNames(string) inspect.TagGrouper {
	return func(relPaths []string) (inspect.TagGroups, bool) {
		var grouped inspect.TagGroups
		for i := range relPaths {
			grouped.Groups = append(grouped.Groups, []int{i})
			grouped.Signals = append(grouped.Signals, inspect.Signal{Kind: inspect.SignalNameReading})
		}
		return grouped, true
	}
}

// A Best match import splits a folder of two works once it knows which type takes it.
func TestJob_BestMatchSplitsTwoWorksAsTheTypeThatTakesThemWould(t *testing.T) {
	fx := newFixture(t, "Both/Harbour.mkv", "Both/Lantern.mkv")
	films := &fittingImporter{fits: map[string]float64{".mkv": 0.9}, workID: seedWork(t, fx)}
	job := importjob.NewJob(importjob.Config{
		FS: fx.fsys, Sessions: fx.sessions(), Policy: fixedPolicy(0.9), Packs: library.NewPacks(fx.store),
		Importers: map[string]batch.Importer{"movie": twoWorksImporter{films}}, Unassigned: "movie",
		Libraries: func() []importjob.Library {
			return []importjob.Library{{CategoryID: 2, MediaType: "movie", General: true}}
		},
		Clock: fx.clock, Logger: slog.New(slog.DiscardHandler),
	})
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual, BestMatch: true}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if want := []handedUnit{{"Both", 2, 1}, {"Both", 2, 1}}; !reflect.DeepEqual(films.handed, want) {
		t.Errorf("handed %+v, want each work as a unit of its own, %+v", films.handed, want)
	}
}
