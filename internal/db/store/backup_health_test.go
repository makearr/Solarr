package store_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

func damagedFiles(t *testing.T, directory string) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(directory, "*"+store.DamagedSuffix))
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestBackup_OfADamagedDatabaseIsKeptButIsNoBackup(t *testing.T) {
	fixture := newRecoveryFixture(t)
	fixture.seed(t, "one")
	corrupt(t, fixture.path)
	opened := fixture.open(t)
	defer func() { _ = opened.Close() }()

	_, err := opened.Backup(t.Context(), fixture.backupDir, store.BackupRotation)
	if !errors.Is(err, store.ErrCorrupt) {
		t.Fatalf("Backup err = %v, want ErrCorrupt", err)
	}
	listed, err := opened.ListBackups(fixture.backupDir)
	if err != nil || len(listed) != 0 {
		t.Errorf("listed = %+v, %v; a damaged copy is no backup", listed, err)
	}
	if found := damagedFiles(t, fixture.backupDir); len(found) != 1 {
		t.Errorf("kept = %v, want the damaged copy or the note of it", found)
	}
}

// Damage quick_check sees in the live database but VACUUM rebuilds away still marks the copy.
func TestBackup_OfADatabaseWithABrokenIndexIsMarkedDamaged(t *testing.T) {
	fixture := newRecoveryFixture(t)
	fixture.seed(t, "one")
	opened := fixture.open(t)
	err := opened.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		for _, statement := range []string{
			"CREATE TABLE tag (name TEXT NOT NULL CHECK (name <> ''))", "PRAGMA ignore_check_constraints = ON",
			"INSERT INTO tag VALUES ('')", "PRAGMA ignore_check_constraints = OFF",
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = opened.Close() }()
	if _, err := opened.Backup(t.Context(), fixture.backupDir, store.BackupRotation); !errors.Is(err, store.ErrCorrupt) {
		t.Fatalf("Backup err = %v, want ErrCorrupt", err)
	}
	if found := damagedFiles(t, fixture.backupDir); len(found) != 1 {
		t.Errorf("kept = %v", found)
	}
}

func TestPruneBackups_NeverRemovesTheNewestSoundCopy(t *testing.T) {
	fixture := newRecoveryFixture(t)
	fixture.seed(t, "one")
	opened := fixture.open(t)
	defer func() { _ = opened.Close() }()
	var paths []string
	for range 5 {
		fixture.clock.Advance(time.Hour)
		path, err := opened.Backup(t.Context(), fixture.backupDir, store.BackupRotation)
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	// The three newest have gone bad since they were written.
	for _, path := range paths[2:] {
		corrupt(t, path)
	}
	removed, err := opened.PruneBackups(t.Context(), fixture.backupDir, 3)
	if err != nil || !slices.Equal(removed, []string{paths[0]}) {
		t.Errorf("removed = %v, %v; want only the oldest, the newest sound one stays", removed, err)
	}
}

func TestPruneBundles_NeverRemovesTheNewestSoundOne(t *testing.T) {
	fixture := newRecoveryFixture(t)
	fixture.seed(t, "one")
	configPath := filepath.Join(t.TempDir(), "config.yml")
	if err := os.WriteFile(configPath, []byte("x: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var paths []string
	for index := range 5 {
		members := []store.BundleMember{{Name: "library.db", Path: fixture.path}, {Name: store.ConfigMember, Path: configPath}}
		if index >= 2 {
			members = []store.BundleMember{{Name: "library.db", Path: configPath}, {Name: store.ConfigMember, Path: configPath}}
		}
		path, err := store.WriteBundle(fsx.NewOS(), fixture.backupDir, fixture.clock.Now().Add(time.Duration(index)*time.Hour), members)
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	removed, err := store.PruneBundles(t.Context(), fsx.NewOS(), fixture.backupDir, t.TempDir(), 3, time.Time{})
	if err != nil || !slices.Equal(removed, []string{paths[0]}) {
		t.Errorf("removed = %v, %v; want only the oldest", removed, err)
	}
}

// migrateNotes is the schema of the salvage fixture: a table with rowids, one without, and a trigger keeping a count.
func migrateNotes(ctx context.Context, s *store.Store, _ string) error {
	return s.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		for _, statement := range []string{
			"CREATE TABLE note (id INTEGER PRIMARY KEY, text TEXT NOT NULL)",
			"CREATE TABLE label (name TEXT PRIMARY KEY, text TEXT NOT NULL) WITHOUT ROWID",
			"CREATE TABLE tally (added INTEGER NOT NULL)", "INSERT INTO tally VALUES (0)",
			"CREATE TRIGGER note_added AFTER INSERT ON note BEGIN UPDATE tally SET added = added + 1; END",
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	})
}

func TestSalvage_KeepsWhatCanBeReadAndTheDamagedFiles(t *testing.T) {
	fixture := newRecoveryFixture(t)
	opened := fixture.open(t)
	if err := migrateNotes(t.Context(), opened, ""); err != nil {
		t.Fatal(err)
	}
	err := opened.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		for i := range 600 {
			if _, err := tx.ExecContext(ctx, "INSERT INTO note (text) VALUES (?)", strings.Repeat("x", 200)); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO label VALUES (?, ?)", i, strings.Repeat("y", 100)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := opened.Close(); err != nil {
		t.Fatal(err)
	}
	corruptLeaf(t, fixture.path)
	damaged, err := os.ReadFile(fixture.path)
	if err != nil {
		t.Fatal(err)
	}
	recoveryDir := filepath.Join(t.TempDir(), "recovery")

	report, err := store.Salvage(t.Context(), fixture.clock, fixture.config(), recoveryDir, migrateNotes, nil)
	if err != nil {
		t.Fatalf("Salvage: %v", err)
	}
	kept, err := os.ReadFile(filepath.Join(report.Kept, "library.db"))
	if err != nil || string(kept) != string(damaged) {
		t.Errorf("the damaged file is not kept as it was: %v", err)
	}
	salvaged := fixture.open(t)
	defer func() { _ = salvaged.Close() }()
	if err := salvaged.Check(t.Context(), true); err != nil {
		t.Errorf("salvaged database: %v", err)
	}
	var notes, labels, added, triggers int
	row := salvaged.Read().QueryRowContext(t.Context(), `SELECT (SELECT COUNT(*) FROM note), (SELECT COUNT(*) FROM label), (SELECT added FROM tally),
		(SELECT COUNT(*) FROM sqlite_master WHERE type = 'trigger')`)
	if err := row.Scan(&notes, &labels, &added, &triggers); err != nil {
		t.Fatal(err)
	}
	// One page of one table is gone; rows on both sides of it are kept, and the trigger counted none of them again.
	lost, uncounted := report.Lost()
	if notes < 500 || labels < 500 || notes+labels >= 1200 || added != 600 || triggers != 1 || (lost == 0 && !uncounted) {
		t.Errorf("notes %d, labels %d, tally %d, triggers %d, lost %d %v, tables %+v", notes, labels, added, triggers, lost, uncounted, report.Tables)
	}
}

func TestSalvage_RefusesAHealthyDatabase(t *testing.T) {
	fixture := newRecoveryFixture(t)
	fixture.seed(t, "one")
	before, err := os.ReadFile(fixture.path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.Salvage(t.Context(), fixture.clock, fixture.config(), t.TempDir(), migrateNotes, nil)
	after, readErr := os.ReadFile(fixture.path)
	if !errors.Is(err, store.ErrHealthy) || readErr != nil || string(after) != string(before) {
		t.Errorf("err = %v, unchanged = %v", err, string(after) == string(before))
	}
}

// corruptLeaf scribbles over a page in the middle of the file, a leaf of one of the tables rather than a root.
func corruptLeaf(t *testing.T, path string) {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pageSize := int(binary.BigEndian.Uint16(content[16:18]))
	// A table leaf page starts with 13, a WITHOUT ROWID leaf with 10.
	for page := len(content) / pageSize / 2; page < len(content)/pageSize; page++ {
		if start := page * pageSize; content[start] == 13 || content[start] == 10 {
			copy(content[start:start+pageSize], bytes.Repeat([]byte{0xAB}, pageSize))
			if err := os.WriteFile(path, content, 0o600); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatal("no leaf page in the second half")
}

// Each of the two checks alone must mark a copy: damage that arrives after the source was checked is found in the
// copy, and damage VACUUM repairs on the way is found in the source.
func TestBackup_EitherCheckAloneMarksTheCopy(t *testing.T) {
	t.Run("copy", func(t *testing.T) {
		fixture := newRecoveryFixture(t)
		fixture.seed(t, "one")
		opened := fixture.open(t)
		defer func() { _ = opened.Close() }()
		opened.HoldCopies(func() {
			err := opened.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
				for _, statement := range []string{
					"CREATE TABLE tag (name TEXT NOT NULL CHECK (name <> ''))", "PRAGMA ignore_check_constraints = ON",
					"INSERT INTO tag VALUES ('')", "PRAGMA ignore_check_constraints = OFF",
				} {
					if _, err := tx.ExecContext(ctx, statement); err != nil {
						return err
					}
				}
				return nil
			})
			if err != nil {
				t.Error(err)
			}
		})
		if _, err := opened.Backup(t.Context(), fixture.backupDir, store.BackupRotation); !errors.Is(err, store.ErrCorrupt) {
			t.Fatalf("Backup err = %v, want ErrCorrupt", err)
		}
	})
	t.Run("source", func(t *testing.T) {
		fixture := newRecoveryFixture(t)
		fixture.seed(t, "one")
		// The header claims free pages there are none of; VACUUM writes a copy without the mistake.
		content, err := os.ReadFile(fixture.path)
		if err != nil {
			t.Fatal(err)
		}
		binary.BigEndian.PutUint32(content[36:40], 7)
		if err := os.WriteFile(fixture.path, content, 0o600); err != nil {
			t.Fatal(err)
		}
		opened := fixture.open(t)
		defer func() { _ = opened.Close() }()
		if _, err := opened.Backup(t.Context(), fixture.backupDir, store.BackupRotation); !errors.Is(err, store.ErrCorrupt) {
			t.Fatalf("Backup err = %v, want ErrCorrupt", err)
		}
		if found := damagedFiles(t, fixture.backupDir); len(found) != 1 {
			t.Errorf("kept = %v", found)
		}
	})
}
