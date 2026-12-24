package app

import (
	"context"
	"database/sql"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/config"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/ramcopy"
)

// A killed process leaves its last writes in the log beside the database; the RAM copy must hold them, and must not
// take up a log an earlier run left in the RAM folder.
func TestMemoryCopy_TakesWhatAKilledProcessLeftInTheLog(t *testing.T) {
	ctx, fsys, root := t.Context(), fsx.NewOS(), t.TempDir()
	running := &process{fsys: fsys, logger: slog.New(slog.DiscardHandler), config: config.Default()}
	running.config.Paths.DBDir = filepath.Join(root, "db")
	running.config.Memory.TmpfsDir = filepath.Join(root, "ram")
	running.memory = &memoryCopy{p: running, stamps: map[string]string{}}

	live := storeAt(t, filepath.Join(root, "live", "library.db"))
	err := live.Write(ctx, store.PrioNormal, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "CREATE TABLE kept (name TEXT); INSERT INTO kept VALUES ('last write')")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := fsys.MkdirAll(running.config.Paths.DBDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"library.db", "library.db-wal"} {
		if err := ramcopy.CopyFile(fsys, filepath.Join(root, "live", name), filepath.Join(running.config.Paths.DBDir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if fileBytes(fsys, filepath.Join(running.config.Paths.DBDir, "library.db-wal")) == 0 {
		t.Fatal("the fixture has no log, so it shows nothing")
	}
	stale := filepath.Join(root, "ram", "db", "library.db-wal")
	putFile(t, fsys, stale, "another run's log")

	if !running.foldLogs(ctx, libraryProfile, settingsProfile) {
		t.Fatal("the log was not written into the database")
	}
	if err := running.memory.start(ctx, false, true); err != nil {
		t.Fatalf("start: %v", err)
	}
	if size := fileBytes(fsys, stale); size != 0 {
		t.Errorf("the earlier run's log is still in the RAM folder (%d bytes)", size)
	}
	var kept string
	if err := storeAt(t, filepath.Join(root, "ram", "db", "library.db")).Read().QueryRowContext(ctx, "SELECT name FROM kept").Scan(&kept); err != nil || kept != "last write" {
		t.Errorf("the RAM copy holds %q, %v; want the last write", kept, err)
	}
}

func storeAt(t *testing.T, path string) *store.Store {
	t.Helper()
	if err := fsx.NewOS().MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	opened, err := store.Open(t.Context(), clock.NewSystem(), store.Config{Name: "library", Path: path})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	return opened
}
