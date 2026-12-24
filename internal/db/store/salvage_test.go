package store_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

const salvageParents = 600

// migrateFamily is a schema in which every way of referring to a parent occurs.
func migrateFamily(ctx context.Context, s *store.Store, _ string) error {
	return s.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		for _, statement := range []string{
			"CREATE TABLE id_high_water (name TEXT PRIMARY KEY, value INTEGER NOT NULL) WITHOUT ROWID",
			"INSERT INTO id_high_water VALUES ('parent', 0)",
			"CREATE TABLE parent (id INTEGER PRIMARY KEY, text TEXT NOT NULL)",
			"CREATE TABLE child (id INTEGER PRIMARY KEY, parent_id INTEGER NOT NULL REFERENCES parent(id) ON DELETE CASCADE)",
			"CREATE TABLE grandchild (child_id INTEGER PRIMARY KEY REFERENCES child)",
			"CREATE TABLE note (id INTEGER PRIMARY KEY, parent_id INTEGER REFERENCES parent ON DELETE SET NULL)",
			"CREATE TABLE pinned (id INTEGER PRIMARY KEY, parent_id INTEGER CHECK (parent_id IS NOT NULL) REFERENCES parent ON DELETE SET NULL)",
			"CREATE TABLE label (parent_id INTEGER NOT NULL REFERENCES parent(id) ON DELETE CASCADE, name TEXT, PRIMARY KEY (parent_id, name)) WITHOUT ROWID",
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	})
}

// damagedFamily fills the schema and destroys the page holding the last parents.
func damagedFamily(t *testing.T) *recoveryFixture {
	t.Helper()
	fixture := newRecoveryFixture(t)
	opened := fixture.open(t)
	if err := migrateFamily(t.Context(), opened, ""); err != nil {
		t.Fatal(err)
	}
	err := opened.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		for id := 1; id <= salvageParents; id++ {
			if _, err := tx.ExecContext(ctx, "INSERT INTO parent VALUES (?, ?)", id, fmt.Sprintf("p%04d%s", id, strings.Repeat("x", 200))); err != nil {
				return err
			}
			for _, statement := range []string{
				"INSERT INTO child VALUES (?1, ?1)", "INSERT INTO grandchild VALUES (?1)", "INSERT INTO note VALUES (?1, ?1)",
				"INSERT INTO pinned VALUES (?1, ?1)", "INSERT INTO label VALUES (?1, 'a')",
			} {
				if _, err := tx.ExecContext(ctx, statement, id); err != nil {
					return err
				}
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
	content, err := os.ReadFile(fixture.path)
	if err != nil {
		t.Fatal(err)
	}
	pageSize := int(binary.BigEndian.Uint16(content[16:18]))
	for page := 1; page < len(content)/pageSize; page++ {
		if start := page * pageSize; content[start] == 13 && bytes.Contains(content[start:start+pageSize], []byte("p0600x")) {
			copy(content[start:start+pageSize], bytes.Repeat([]byte{0xAB}, pageSize))
		}
	}
	if err := os.WriteFile(fixture.path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return fixture
}

// What referred to a lost row is resolved as the schema says, so a later rebuilding migration finds nothing dangling.
func TestSalvage_ResolvesWhatReferredToLostRows(t *testing.T) {
	fixture := damagedFamily(t)
	recoveryDir := filepath.Join(t.TempDir(), "recovery")
	report, err := store.Salvage(t.Context(), fixture.clock, fixture.config(), recoveryDir, migrateFamily, nil)
	if err != nil {
		t.Fatalf("Salvage: %v", err)
	}
	if _, err := os.Stat(filepath.Join(report.Kept, "work")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the working copy stayed: %v", err)
	}
	salvaged := fixture.open(t)
	defer func() { _ = salvaged.Close() }()
	var broken, parents, children, grandchildren, notes, emptied, pinned, labels, high int
	row := salvaged.Read().QueryRowContext(t.Context(), `SELECT (SELECT COUNT(*) FROM pragma_foreign_key_check),
		(SELECT COUNT(*) FROM parent), (SELECT COUNT(*) FROM child), (SELECT COUNT(*) FROM grandchild), (SELECT COUNT(*) FROM note),
		(SELECT COUNT(*) FROM note WHERE parent_id IS NULL), (SELECT COUNT(*) FROM pinned), (SELECT COUNT(*) FROM label),
		(SELECT value FROM id_high_water)`)
	if err := row.Scan(&broken, &parents, &children, &grandchildren, &notes, &emptied, &pinned, &labels, &high); err != nil {
		t.Fatal(err)
	}
	gone := salvageParents - parents
	if broken != 0 || gone == 0 || parents < 500 || children != parents || grandchildren != parents || notes != salvageParents ||
		emptied != gone || pinned != parents || labels != parents || high != salvageParents {
		t.Errorf("broken %d parents %d children %d grandchildren %d notes %d emptied %d pinned %d labels %d high water %d",
			broken, parents, children, grandchildren, notes, emptied, pinned, labels, high)
	}
	// Four tables of rows that lost their parent: child, grandchild, pinned and label. The parents cannot be counted.
	if lost, uncounted := report.Lost(); !uncounted || lost != int64(4*gone) {
		t.Errorf("lost %d %v, want %d; %+v", lost, uncounted, 4*gone, report.Tables)
	}
	rebuild := store.Migration{Version: 1, DisablesForeignKeys: true, Up: `CREATE TABLE child_new (id INTEGER PRIMARY KEY, parent_id INTEGER NOT NULL REFERENCES parent(id) ON DELETE CASCADE);
		INSERT INTO child_new SELECT * FROM child; DROP TABLE child; ALTER TABLE child_new RENAME TO child`}
	if err := store.Migrate(t.Context(), salvaged, t.TempDir(), coreOwner(rebuild)); err != nil {
		t.Errorf("a later table rebuild: %v", err)
	}
}

// A container restarting on a failing salvage must not fill the disk.
func TestSalvage_AFailedAttemptLeavesNothingBehind(t *testing.T) {
	fixture := damagedFamily(t)
	recoveryDir := filepath.Join(t.TempDir(), "recovery")
	broken := errors.New("no schema")
	fail := func(context.Context, *store.Store, string) error { return broken }
	for range 2 {
		report, err := store.Salvage(t.Context(), fixture.clock, fixture.config(), recoveryDir, fail, nil)
		if !errors.Is(err, broken) || report.Kept != "" {
			t.Fatalf("Salvage = %q, %v", report.Kept, err)
		}
	}
	if _, err := os.Stat(recoveryDir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the recovery folder stayed: %v", err)
	}

	// An earlier attempt's folder of the same second is neither reused nor removed.
	earlier := filepath.Join(recoveryDir, strings.ReplaceAll(fixture.clock.Now().UTC().Format("2006-01-02T15:04:05Z"), ":", "-"))
	if err := os.MkdirAll(earlier, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Salvage(t.Context(), fixture.clock, fixture.config(), recoveryDir, fail, nil); !errors.Is(err, broken) {
		t.Fatal(err)
	}
	left, err := os.ReadDir(recoveryDir)
	if err != nil || len(left) != 1 || filepath.Join(recoveryDir, left[0].Name()) != earlier {
		t.Errorf("left = %v, %v", left, err)
	}
}

type scarceDisk struct {
	fsx.FS
	free int64
}

func (d scarceDisk) DiskUsage(string) (int64, int64, error) { return 1 << 40, d.free, nil }

func TestSalvage_RefusesWhenTheDiskCannotHoldTheCopies(t *testing.T) {
	fixture := damagedFamily(t)
	info, err := os.Stat(fixture.path)
	if err != nil {
		t.Fatal(err)
	}
	config := fixture.config()
	config.FS = scarceDisk{FS: fsx.NewOS(), free: 3*info.Size() - 1}
	recoveryDir := filepath.Join(t.TempDir(), "recovery")
	_, err = store.Salvage(t.Context(), fixture.clock, config, recoveryDir, migrateFamily, nil)
	if _, statErr := os.Stat(recoveryDir); !errors.Is(err, store.ErrSalvageSpace) || !errors.Is(statErr, fs.ErrNotExist) {
		t.Errorf("Salvage = %v, recovery folder %v", err, statErr)
	}
}

func TestPrune_RemovesNothingWhenNoCopyPassesItsCheck(t *testing.T) {
	fixture := newRecoveryFixture(t)
	fixture.seed(t, "one")
	opened := fixture.open(t)
	defer func() { _ = opened.Close() }()
	for index := range 5 {
		fixture.clock.Advance(1e12)
		path, err := opened.Backup(t.Context(), fixture.backupDir, store.BackupRotation)
		if err != nil {
			t.Fatal(err)
		}
		corrupt(t, path)
		if _, err := store.WriteBundle(fsx.NewOS(), fixture.backupDir, fixture.clock.Now(), []store.BundleMember{{Name: "library.db", Path: path}}); err != nil {
			t.Fatalf("bundle %d: %v", index, err)
		}
	}
	if removed, err := opened.PruneBackups(t.Context(), fixture.backupDir, 3); err != nil || len(removed) != 0 {
		t.Errorf("backups removed = %v, %v", removed, err)
	}
	if removed, err := store.PruneBundles(t.Context(), fsx.NewOS(), fixture.backupDir, t.TempDir(), 3, fixture.clock.Now().Add(1e12)); err != nil || len(removed) != 0 {
		t.Errorf("bundles removed = %v, %v", removed, err)
	}
}

// Rows dropped from a table that could not be counted are still lost rows.
func TestSalvageReport_Lost(t *testing.T) {
	report := store.SalvageReport{Tables: []store.SalvagedTable{
		{Name: "counted", Copied: 8, Expected: 10, Removed: 2}, {Name: "uncounted", Copied: 5, Expected: -1, Removed: 3},
	}}
	if lost, uncounted := report.Lost(); lost != 5 || uncounted {
		t.Errorf("lost %d %v, want 5", lost, uncounted)
	}
}
