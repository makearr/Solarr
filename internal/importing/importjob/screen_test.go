package importjob_test

import (
	"context"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/importjob"
	"github.com/makearr/Solarr/internal/importing/inspect"
)

// screeningImporter claims every unit whose folder is named "Scene" and fits no unit by itself.
type screeningImporter struct{ fittingImporter }

func (s *screeningImporter) Screen(_ context.Context, _ int64, _ string, unit inspect.Unit) string {
	if strings.HasPrefix(unit.Directory, "Scene") {
		return "its folder says so"
	}
	return ""
}

func screeningJob(t *testing.T, fx *fixture) (*importjob.Job, *fittingImporter, *screeningImporter) {
	t.Helper()
	workID := seedWork(t, fx)
	films := &fittingImporter{fits: map[string]float64{".mkv": 0.9}, workID: workID}
	scenes := &screeningImporter{fittingImporter{fits: map[string]float64{}, workID: workID}}
	job := importjob.NewJob(importjob.Config{
		FS: fx.fsys, Sessions: fx.sessions(), Policy: fixedPolicy(0.9), Packs: library.NewPacks(fx.store),
		Importers: map[string]batch.Importer{"movie": films, "adult": scenes}, Unassigned: "movie",
		MediaTypeOf: func(int64) string { return "movie" },
		Libraries: func() []importjob.Library {
			return []importjob.Library{{CategoryID: 1, MediaType: "movie", General: true}, {CategoryID: 2, MediaType: "adult", General: true}}
		},
		Clock: fx.clock, Logger: slog.New(slog.DiscardHandler),
	})
	return job, films, scenes
}

// A unit another type fits by name still goes to the type that claims it, when the session chose no library.
func TestJob_AScreeningTypeTakesAUnitBeforeAFilmLibraryCommitsIt(t *testing.T) {
	fx := newFixture(t, "Scene/a.mkv", "Film/b.mkv")
	job, films, scenes := screeningJob(t, fx)
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual, BestMatch: true}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if want := []handedUnit{{"Scene", 2, 1}}; !reflect.DeepEqual(scenes.handed, want) {
		t.Errorf("scenes were handed %+v, want %+v", scenes.handed, want)
	}
	if want := []handedUnit{{"Film", 1, 1}}; !reflect.DeepEqual(films.handed, want) {
		t.Errorf("films were handed %+v, want %+v", films.handed, want)
	}
}

// A session that chose a film library is not overridden: the claimed unit waits for a person.
func TestJob_AScreeningTypesUnitInAFilmSessionWaitsForAPerson(t *testing.T) {
	fx := newFixture(t, "Scene/a.mkv", "Film/b.mkv")
	job, films, scenes := screeningJob(t, fx)
	catID := int64(1)
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual, CategoryID: &catID}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(scenes.handed) != 0 || len(films.handed) != 1 || films.handed[0].directory != "Film" {
		t.Errorf("handed scenes %+v, films %+v; want the film only", scenes.handed, films.handed)
	}
	done, _ := fx.sessions().List(t.Context(), library.ImportDone, false)
	got := routedUnits(t, fx, done[0].ID)["Scene"]
	if got.decision != library.UnitQueue || !strings.Contains(got.cause, "looks like an adult release (its folder says so)") {
		t.Errorf("scene unit = %+v, want queued with the screen's reason", got)
	}
}

// An import into a library of series and films gives a season folder to the series type and a lone feature to the film
// type, the session's own type taking what fits neither.
func TestJob_AnImportIntoALibraryOfTwoTypesGivesEachUnitToTheTypeThatFitsIt(t *testing.T) {
	fx := newFixture(t, "Season Folder/a.mkv", "Lone Feature/b.mp4")
	workID := seedWork(t, fx)
	series := &fittingImporter{fits: map[string]float64{".mkv": 0.9, ".mp4": 0.1}, workID: workID}
	films := &fittingImporter{fits: map[string]float64{".mkv": 0.3, ".mp4": 0.6}, workID: workID}
	job := importjob.NewJob(importjob.Config{
		FS: fx.fsys, Sessions: fx.sessions(), Policy: fixedPolicy(0.9), Packs: library.NewPacks(fx.store),
		Importers: map[string]batch.Importer{"tv": series, "movie": films}, Unassigned: "tv",
		MediaTypeOf: func(id int64) string { return map[int64]string{1: "tv", 2: "movie"}[id] },
		Libraries: func() []importjob.Library {
			return []importjob.Library{{CategoryID: 1, LibraryID: 1, MediaType: "tv", General: true}, {CategoryID: 2, LibraryID: 1, MediaType: "movie", General: true}}
		},
		Clock: fx.clock, Logger: slog.New(slog.DiscardHandler),
	})
	catID := int64(1)
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual, CategoryID: &catID}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if want := []handedUnit{{"Season Folder", 1, 1}}; !reflect.DeepEqual(series.handed, want) {
		t.Errorf("series were handed %+v, want %+v", series.handed, want)
	}
	if want := []handedUnit{{"Lone Feature", 2, 1}}; !reflect.DeepEqual(films.handed, want) {
		t.Errorf("films were handed %+v, want %+v", films.handed, want)
	}
}
