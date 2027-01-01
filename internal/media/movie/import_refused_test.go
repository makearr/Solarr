package movie_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media/movie"
	"github.com/makearr/Solarr/internal/metadata/tmdb"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// A file far shorter than the film it names is refused after the film was added for it: the film goes again, and the
// session's unit, written under real foreign keys, names nothing that is gone.
func TestImportOfATooShortFileHoldsTheUnitAndNamesNoRemovedFilm(t *testing.T) {
	short := simpleMovie(603, "The Example Film", "1999-03-30")
	short.Runtime = 100
	importer, _, write, _, opened := newImporterTuned(t, byTitle{movies: []tmdb.Movie{short}}, 1<<40, noAcquisition{}, categories{},
		func(config *movie.ImporterConfig) {
			config.Probe = func(context.Context, string) (mediatool.Measured, bool) {
				return mediatool.Measured{Duration: 110 * time.Second, VideoCodec: "h264", AudioCodec: "aac"}, true
			}
		})
	sessions := library.NewImportSessions(opened)
	sessionID, err := sessions.Create(t.Context(), library.NewSession{SourcePath: "/downloads", Origin: library.ImportOriginManual, Threshold: 0.9, StartedAt: 1})
	if err != nil {
		t.Fatal(err)
	}
	ids, err := sessions.AddUnits(t.Context(), sessionID, []library.NewUnit{{RelPath: "The.Example.Film.1999.1080p", Shape: library.UnitSet, FileCount: 1, EvidenceJSON: "{}"}})
	if err != nil {
		t.Fatal(err)
	}
	unit := inspect.Unit{Directory: "The.Example.Film.1999.1080p", Media: []inspect.File{write("The.Example.Film.1999.1080p/film.mkv")}}
	result, err := importer.ImportBatch(t.Context(), batch.Request{SessionID: sessionID, CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}, UnitIDs: ids})
	if err != nil {
		t.Fatal(err)
	}
	if err := sessions.SetUnitDecisions(t.Context(), sessionID, result.Decisions); err != nil {
		t.Fatalf("record the decision: %v", err)
	}
	units, err := sessions.ListUnits(t.Context(), sessionID)
	if err != nil || len(units) != 1 {
		t.Fatalf("units = %+v, %v", units, err)
	}
	const reason = "movie: refused by the import rules: length does not fit: file 2 min, expected 100 min"
	const held = `REFUSED|rules|[{"rule":"sample","got":"2 min","wanted":"100 min"}]`
	if got := units[0]; got.Decision != library.UnitQueue || got.WorkID != nil || got.EditionID != nil || got.Reason != held {
		t.Fatalf("unit = %+v, want it held for %q naming no work", got, held)
	}
	candidates, err := library.UnitCandidates(units[0].CandidatesJSON)
	if err != nil || len(candidates) != 1 || candidates[0].ExternalID == nil || candidates[0].ExternalID.ExternalID != "603" {
		t.Fatalf("candidates = %+v, %v; want the film it named", candidates, err)
	}
	if !result.NamedThenReleased(0) {
		t.Error("the unit is not marked as having named a film")
	}
	var works int
	if err := opened.Read().QueryRowContext(t.Context(), "SELECT COUNT(*) FROM work").Scan(&works); err != nil || works != 0 {
		t.Fatalf("works = %d, %v; want the added film gone", works, err)
	}

	// A person's pick of the same film is refused the same way and leaves nothing behind.
	_, err = importer.CommitHeld(t.Context(), batch.HeldRequest{
		SessionID: sessionID, CategoryID: 3, SourcePath: "/downloads", Unit: unit,
		As: &batch.Named{Provider: candidates[0].ExternalID.Provider, ExternalID: "603"},
	})
	var refused *batch.RejectedError
	if !errors.As(err, &refused) || refused.Error() != reason {
		t.Fatalf("CommitHeld = %v, want %q", err, reason)
	}
	if err := opened.Read().QueryRowContext(t.Context(), "SELECT COUNT(*) FROM work").Scan(&works); err != nil || works != 0 {
		t.Fatalf("works after the pick = %d, %v; want none", works, err)
	}
	if err := sessions.SetUnitDecisions(t.Context(), sessionID, result.Decisions); err != nil {
		t.Fatalf("record the decision again: %v", err)
	}
}

// A film its library cannot take yet keeps the film the unit waits for.
func TestImportThatWaitsForRoomKeepsTheFilmItAdded(t *testing.T) {
	importer, _, write, _, opened := newImporterFrom(t, byTitle{movies: []tmdb.Movie{simpleMovie(603, "The Example Film", "1999-03-30")}}, 0, noAcquisition{})
	unit := inspect.Unit{Directory: "The.Example.Film.1999.1080p", Media: []inspect.File{write("The.Example.Film.1999.1080p/film.mkv")}}
	result, err := importer.ImportBatch(t.Context(), batch.Request{SessionID: 1, CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}, UnitIDs: []int64{5}})
	if err != nil {
		t.Fatal(err)
	}
	var works int
	if err := opened.Read().QueryRowContext(t.Context(), "SELECT COUNT(*) FROM work").Scan(&works); err != nil || works != 1 {
		t.Fatalf("works = %d, %v, decision %+v; want the waited-for film kept", works, err, result.Decisions[0])
	}
}
