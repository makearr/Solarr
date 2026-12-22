package importjob_test

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/importing/importjob"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// refusingFixture is a two-album source whose second album's decision the store refuses to write.
func refusingFixture(t *testing.T) (*fixture, *importjob.Job, []byte) {
	t.Helper()
	fx := newFixture(t, "Artist/Album1/01.flac", "Artist/Album2/01.flac")
	for _, album := range []string{"Artist/Album1/01.flac", "Artist/Album2/01.flac"} {
		fx.tool.byPath[filepath.Join(root, album)] = mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	}
	if _, err := fx.store.WriteDB().ExecContext(t.Context(), `CREATE TRIGGER refuse_decision BEFORE UPDATE ON import_unit
		WHEN NEW.decision = 'COMMIT' AND NEW.rel_path = 'Artist/Album2' BEGIN SELECT RAISE(ABORT, 'injected'); END`); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual})
	if err != nil {
		t.Fatal(err)
	}
	return fx, fx.job(t, 0.90), data
}

func (f *fixture) unitOutcomes(t *testing.T, state string) (library.Session, []string) {
	t.Helper()
	list, err := f.sessions().List(t.Context(), state, false)
	if err != nil || len(list) != 1 {
		t.Fatalf("%s sessions = %+v, %v; want one", state, list, err)
	}
	units, err := f.sessions().ListUnits(t.Context(), list[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, unit := range units {
		out = append(out, unit.RelPath+" "+unit.Decision+" "+unit.Reason)
	}
	return list[0], out
}

// A unit whose decision could not be written is decided again by the retry, and no unit is recorded twice.
func TestJob_ARetryDecidesTheUnitWhoseDecisionWasNotWritten(t *testing.T) {
	fx, job, data := refusingFixture(t)
	if err := job.Run(t.Context(), jobs.Job{Type: importjob.JobType, Payload: data, MaxAttempts: 3}); err == nil {
		t.Fatal("Run succeeded, want the store's refusal")
	}
	if _, got := fx.unitOutcomes(t, library.ImportInspecting); !slices.Equal(got, []string{"Artist/Album1 COMMIT ", "Artist/Album2 QUEUE IDENTIFYING"}) {
		t.Fatalf("units after the failure = %q", got)
	}
	if _, err := fx.store.WriteDB().ExecContext(t.Context(), "DROP TRIGGER refuse_decision"); err != nil {
		t.Fatal(err)
	}
	if err := job.Run(t.Context(), jobs.Job{Type: importjob.JobType, Payload: data, Attempts: 1, MaxAttempts: 3}); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if _, got := fx.unitOutcomes(t, library.ImportDone); !slices.Equal(got, []string{"Artist/Album1 COMMIT ", "Artist/Album2 COMMIT "}) {
		t.Errorf("units after the retry = %q", got)
	}
}

// When the last attempt fails the undecided unit is failed with the cause, and so is the session.
func TestJob_TheLastAttemptFailsTheUndecidedUnitWithItsCause(t *testing.T) {
	fx, job, data := refusingFixture(t)
	_ = job.Run(t.Context(), jobs.Job{Type: importjob.JobType, Payload: data, MaxAttempts: 2})
	err := job.Run(t.Context(), jobs.Job{Type: importjob.JobType, Payload: data, Attempts: 1, MaxAttempts: 2})
	if err == nil {
		t.Fatal("Run succeeded, want the store's refusal")
	}
	session, got := fx.unitOutcomes(t, library.ImportFailed)
	want := []string{"Artist/Album1 COMMIT ", "Artist/Album2 FAILED the import could not finish: " + err.Error()}
	if session.Error != err.Error() || !slices.Equal(got, want) || !strings.Contains(err.Error(), "injected") || session.UnitsFailed != 1 {
		t.Errorf("session = %+v, units = %q; want %q", session, got, want)
	}
}

// An import without a library says its units wait for one, not what a type made of their files.
func TestJob_AnImportDecidedLaterSaysItWaitsForALibrary(t *testing.T) {
	fx := newFixture(t, "Film.2001/Film.2001.mkv")
	writeFile(t, fx.fsys, filepath.Join(root, "Film.2001/Film.2001.mkv"), 1<<20)
	if err := fx.run(t, fx.job(t, 0.90), importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual}); err != nil {
		t.Fatal(err)
	}
	if _, got := fx.unitOutcomes(t, library.ImportDone); !slices.Equal(got, []string{"Film.2001 QUEUE it waits for a library"}) {
		t.Errorf("units = %q", got)
	}
}
