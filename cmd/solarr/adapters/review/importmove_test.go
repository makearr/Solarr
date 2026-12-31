package review_test

import (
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
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/migrations"
)

type oneLibrary struct{ category settings.Category }

func (l oneLibrary) Category(id int64) (settings.Category, bool) {
	return l.category, id == l.category.ID
}

// A unit is moved only within its own session, to a library that exists and whose type commits held units by hand.
func TestMoveImportUnit_RefusesAnotherSessionsUnitAndALibraryThatCannotTakeIt(t *testing.T) {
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
	sessions := library.NewImportSessions(opened)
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
