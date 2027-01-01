package importjob

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	importbatch "github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/migrations"
)

func abandonFixture(t *testing.T) (*Job, library.ImportSessions, int64, []int64) {
	t.Helper()
	directory := t.TempDir()
	if err := os.MkdirAll(filepath.Join(directory, "backups"), 0o750); err != nil {
		t.Fatal(err)
	}
	opened, err := storetest.Open(t, clock.NewFakeAtEpoch(), store.Config{Name: "library", Path: filepath.Join(directory, "library.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	owner, err := migrations.Library()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(t.Context(), opened, filepath.Join(directory, "backups"), owner); err != nil {
		t.Fatal(err)
	}
	sessions := library.NewImportSessions(opened)
	sessionID, err := sessions.Create(t.Context(), library.NewSession{SourcePath: "/dl", Origin: library.ImportOriginManual, Threshold: 0.9, StartedAt: 1})
	if err != nil {
		t.Fatal(err)
	}
	ids, err := sessions.AddUnits(t.Context(), sessionID, []library.NewUnit{
		{RelPath: "a", Shape: library.UnitSet, FileCount: 1, EvidenceJSON: "{}"}, {RelPath: "b", Shape: library.UnitSet, FileCount: 1, EvidenceJSON: "{}"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return &Job{sessions: sessions, logger: slog.New(slog.DiscardHandler)}, sessions, sessionID, ids
}

type typedImporter struct {
	extension string
	err       error
}

func (typedImporter) HoldsVideo(int64) bool { return true }

func (i typedImporter) Fit(unit inspect.Unit) float64 {
	if path.Ext(unit.Media[0].RelPath) == i.extension {
		return 0.9
	}
	return 0
}

func (i typedImporter) ImportBatch(_ context.Context, request importbatch.Request) (importbatch.Result, error) {
	if i.err != nil {
		return importbatch.Result{}, i.err
	}
	result := importbatch.Result{Placements: make([]*library.Placement, len(request.Units))}
	for k := range request.Units {
		result.Decisions = append(result.Decisions, library.UnitDecision{UnitID: request.UnitIDs[k], Decision: library.UnitCommit})
	}
	return result, nil
}

type openPolicy struct{}

func (openPolicy) ImportAddUnknown() bool { return true }

func (openPolicy) ImportAutoCommitConfidence() float64                      { return 0.9 }
func (openPolicy) RefusedByExclusion(string, string, *int64) (string, bool) { return "", false }

// A cluster of two media types whose second import fails keeps the first type's recorded unit and leaves the failed
// type's unit undecided, which the retry decides without recording the first one twice.
func TestCommitCluster_ALaterTypesFailureIsDecidedByTheRetry(t *testing.T) {
	job, sessions, sessionID, ids := abandonFixture(t)
	if err := sessions.DeleteUnits(t.Context(), sessionID, ids); err != nil {
		t.Fatal(err)
	}
	broken := errors.New("database is locked")
	job.importers = map[string]importbatch.Importer{
		"music": typedImporter{extension: ".flac"}, "tv": typedImporter{extension: ".mkv", err: broken},
	}
	job.policy = openPolicy{}
	job.libraries = func() []Library {
		return []Library{{CategoryID: 1, MediaType: "music", General: true}, {CategoryID: 2, MediaType: "tv", General: true}}
	}
	cluster := []inspect.Unit{
		{Directory: "Set", Media: []inspect.File{{RelPath: "Set/01.flac", SizeBytes: 5 << 20}}},
		{Directory: "Set", Media: []inspect.File{{RelPath: "Set/e01.mkv", SizeBytes: 5 << 20}}},
	}
	if err := job.commitCluster(t.Context(), sessionID, "/dl", false, nil, 0.9, false, true, nil, importbatch.Unknown{}, cluster); !errors.Is(err, broken) {
		t.Fatalf("commitCluster = %v, want the tv batch's failure", err)
	}
	outcomes := func() []string {
		units, err := sessions.ListUnits(t.Context(), sessionID)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, unit := range units {
			out = append(out, unit.Decision+" "+unit.Reason)
		}
		return out
	}
	if got, want := outcomes(), []string{"COMMIT ", "QUEUE IDENTIFYING"}; !slices.Equal(got, want) {
		t.Fatalf("after the failure = %q, want %q", got, want)
	}

	cursor, done, err := job.resumePoint(t.Context(), sessionID)
	if err != nil || cursor != "" || len(done["Set"]) != 1 {
		t.Fatalf("resume = %q, %+v, %v; want the folder walked again with one unit done", cursor, done, err)
	}
	remaining, err := job.undecided(t.Context(), done, cluster)
	if err != nil || len(remaining) != 1 || remaining[0].Media[0].RelPath != "Set/e01.mkv" {
		t.Fatalf("undecided = %+v, %v; want the video unit alone", remaining, err)
	}
	// Which unit of a shared folder is done is told by its files, not by the order the walk names them in.
	_, again, err := job.resumePoint(t.Context(), sessionID)
	if err != nil {
		t.Fatal(err)
	}
	reversed, err := job.undecided(t.Context(), again, []inspect.Unit{cluster[1], cluster[0]})
	if err != nil || len(reversed) != 1 || reversed[0].Media[0].RelPath != "Set/e01.mkv" {
		t.Fatalf("undecided in the other order = %+v, %v; want the video unit alone", reversed, err)
	}
	job.importers["tv"] = typedImporter{extension: ".mkv"}
	if err := job.commitCluster(t.Context(), sessionID, "/dl", false, nil, 0.9, false, true, nil, importbatch.Unknown{}, remaining); err != nil {
		t.Fatal(err)
	}
	if got, want := outcomes(), []string{"COMMIT ", "COMMIT "}; !slices.Equal(got, want) {
		t.Errorf("after the retry = %q, want %q", got, want)
	}
}

func (typedImporter) MatchUnits(_ context.Context, request importbatch.MatchRequest) []importbatch.UnitMatch {
	return make([]importbatch.UnitMatch, len(request.Units))
}
