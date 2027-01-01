package review_test

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/makearr/Solarr/cmd/solarr/adapters/review"
	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/importing/importjob"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/migrations"
)

type oneLibrary struct{ category settings.Category }

func (l oneLibrary) Category(id int64) (settings.Category, bool) {
	return l.category, id == l.category.ID
}

func migratedLibrary(t *testing.T) *store.Store {
	t.Helper()
	directory := t.TempDir()
	opened, err := storetest.Open(t, clock.NewFakeAtEpoch(), store.Config{
		Name: "library", Path: filepath.Join(directory, "library.db"), Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	owner, err := migrations.Library()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(directory, "backups"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(t.Context(), opened, filepath.Join(directory, "backups"), owner); err != nil {
		t.Fatal(err)
	}
	return opened
}

// A unit is moved only within its own session, to a library that exists and whose type commits held units by hand.
func TestMoveImportUnit_RefusesAnotherSessionsUnitAndALibraryThatCannotTakeIt(t *testing.T) {
	sessions := library.NewImportSessions(migratedLibrary(t))
	sessionID, err := sessions.Create(t.Context(), library.NewSession{SourcePath: "/downloads/x", Origin: "manual", StartedAt: 1})
	if err != nil {
		t.Fatal(err)
	}
	ids, err := sessions.AddUnits(t.Context(), sessionID, []library.NewUnit{
		{RelPath: "Album", Shape: "SET", FileCount: 2, Bytes: 9, EvidenceJSON: "{}"},
	})
	if err != nil {
		t.Fatal(err)
	}
	unitID := ids[0]
	move := review.ImportSessions{
		Sessions:    sessions,
		Libraries:   oneLibrary{settings.Category{ID: 9, MediaType: "audiobook"}},
		CommitsHeld: func(string) bool { return false },
	}

	for name, c := range map[string]struct {
		session, category int64
		want              error
	}{
		"another session's unit": {sessionID + 1, 9, sql.ErrNoRows},
		"no such library":        {sessionID, 8, apiserver.ErrInvalidChoice},
		"type that cannot":       {sessionID, 9, apiserver.ErrNotBuiltForMediaType},
	} {
		if _, err := move.MoveImportUnit(t.Context(), c.session, unitID, c.category); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

// A Best match session has no library, its units do: they are committed together once any of them has one.
func TestCommitHeldImportUnits_TakesASessionWhoseUnitsHaveTheirLibrary(t *testing.T) {
	sessions := library.NewImportSessions(migratedLibrary(t))
	sessionID, err := sessions.Create(t.Context(), library.NewSession{SourcePath: "/downloads/x", Origin: "manual", StartedAt: 1})
	if err != nil {
		t.Fatal(err)
	}
	ids, err := sessions.AddUnits(t.Context(), sessionID, []library.NewUnit{
		{RelPath: "Show", Shape: "SET", FileCount: 2, Bytes: 9, EvidenceJSON: "{}"},
		{RelPath: "Unknown", Shape: "SET", FileCount: 1, Bytes: 9, EvidenceJSON: "{}"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var queued []importjob.CommitPayload
	adapter := review.ImportSessions{Sessions: sessions, EnqueuePlacement: func(_ context.Context, payload importjob.CommitPayload) (jobs.EnqueueResult, error) {
		queued = append(queued, payload)
		return jobs.EnqueueResult{}, nil
	}}
	if _, err := adapter.CommitHeldImportUnits(t.Context(), sessionID, ids, apiserver.ImportChoice{}); !errors.Is(err, apiserver.ErrImportSessionHasNoCategory) || len(queued) != 0 {
		t.Errorf("no unit with a library: %v, queued %d, want a refusal", err, len(queued))
	}
	if err := sessions.SetUnitCategory(t.Context(), ids[0], 2); err != nil {
		t.Fatal(err)
	}
	if _, err := adapter.CommitHeldImportUnits(t.Context(), sessionID, ids, apiserver.ImportChoice{}); err != nil || len(queued) != 1 || queued[0].SessionID != sessionID {
		t.Errorf("one unit with a library: %v, queued %+v, want the session's placement", err, queued)
	}
}
