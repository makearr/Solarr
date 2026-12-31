package settings_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/migrations"
)

// newCacheWithBackupDir is newCache plus access to the store and backup directory,
// which EnableBackupOnChange's tests need to inspect and newCache does not expose.
func newCacheWithBackupDir(t *testing.T) (*settings.Cache, *store.Store, string, *clock.Fake) {
	t.Helper()
	directory := t.TempDir()
	backups := filepath.Join(directory, "backups")
	if err := os.MkdirAll(backups, 0o755); err != nil {
		t.Fatalf("create backup directory: %v", err)
	}

	fake := clock.NewFakeAtEpoch()
	opened, err := storetest.Open(t, fake, store.Config{
		Name: "settings", Path: filepath.Join(directory, "settings.db"),
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = opened.Close() })

	owner, err := migrations.Settings()
	if err != nil {
		t.Fatalf("load migrations: %v", err)
	}
	if err := store.Migrate(t.Context(), opened, backups, owner); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	cache, err := settings.NewCache(t.Context(), opened)
	if err != nil {
		t.Fatalf("NewCache: %v", err)
	}
	return cache, opened, backups, fake
}

// rotationBackups counts only BackupRotation entries: Migrate's own pre-migration
// backup (Invariant 7) is always present and would otherwise throw every count here
// off by one.
func rotationBackups(t *testing.T, opened *store.Store, dir string) int {
	t.Helper()
	found, err := opened.ListBackups(dir)
	if err != nil {
		t.Fatalf("ListBackups: %v", err)
	}
	count := 0
	for _, backup := range found {
		if backup.Kind == store.BackupRotation {
			count++
		}
	}
	return count
}

func TestBackupOnChange_DisabledByDefault(t *testing.T) {
	cache, opened, backups, _ := newCacheWithBackupDir(t)

	if _, err := cache.CreateCategory(t.Context(), "music", "Music", 100); err != nil {
		t.Fatalf("CreateCategory: %v", err)
	}

	if count := rotationBackups(t, opened, backups); count != 0 {
		t.Errorf("rotation backups = %d, want 0 -- EnableBackupOnChange was never called", count)
	}
}

func TestBackupOnChange_OneAtStartupAndNoneForWritesWithinTheDay(t *testing.T) {
	cache, opened, backups, fake := newCacheWithBackupDir(t)
	cache.EnableBackupOnChange(t.Context(), fake, backups, 5, nil)

	for index := range 5 {
		if _, err := cache.CreateCategory(t.Context(), "music", fmt.Sprintf("Category %d", index), 100); err != nil {
			t.Fatalf("CreateCategory: %v", err)
		}
		fake.Advance(time.Hour)
	}

	if count := rotationBackups(t, opened, backups); count != 1 {
		t.Errorf("rotation backups = %d, want 1 (the startup one)", count)
	}
}

func TestBackupOnChange_AWriteAfterADayBacksUpOnceForTheWholeBurst(t *testing.T) {
	cache, opened, backups, fake := newCacheWithBackupDir(t)
	cache.EnableBackupOnChange(t.Context(), fake, backups, 5, nil)
	fake.Advance(25 * time.Hour)

	for index := range 4 {
		if _, err := cache.CreateCategory(t.Context(), "music", fmt.Sprintf("Category %d", index), 100); err != nil {
			t.Fatalf("CreateCategory: %v", err)
		}
	}

	if count := rotationBackups(t, opened, backups); count != 2 {
		t.Errorf("rotation backups = %d, want 2 (startup, then one for the burst)", count)
	}
}

func TestBackupOnChange_AScanFingerprintNeverBacksUp(t *testing.T) {
	cache, opened, backups, fake := newCacheWithBackupDir(t)
	cache.EnableBackupOnChange(t.Context(), fake, backups, 5, nil)
	fake.Advance(48 * time.Hour)

	if err := cache.SetScanFingerprint(t.Context(), fake, 1, "used=1;entries=2"); err != nil {
		t.Fatalf("SetScanFingerprint: %v", err)
	}

	if count := rotationBackups(t, opened, backups); count != 1 {
		t.Errorf("rotation backups = %d, want 1 (the startup one)", count)
	}
}

// Writes spread over days with keep=3 must leave exactly 3 rotation backups.
func TestBackupOnChange_PrunesToKeep(t *testing.T) {
	cache, opened, backups, fake := newCacheWithBackupDir(t)
	cache.EnableBackupOnChange(t.Context(), fake, backups, 3, nil)

	for index := range 5 {
		fake.Advance(25 * time.Hour)
		name := fmt.Sprintf("Category %d", index)
		if _, err := cache.CreateCategory(t.Context(), "music", name, 100); err != nil {
			t.Fatalf("CreateCategory: %v", err)
		}
	}

	if count := rotationBackups(t, opened, backups); count != 3 {
		t.Errorf("rotation backups = %d, want 3", count)
	}
}

// TouchAPIKey runs on every authenticated request and must never trigger a backup --
// unlike CreateCategory above, it bypasses Cache's write/Reload path entirely because
// API keys are not part of the Snapshot.
func TestBackupOnChange_APIKeyTouchNeverBacksUp(t *testing.T) {
	cache, opened, backups, _ := newCacheWithBackupDir(t)
	fake := clock.NewFakeAtEpoch()
	cache.EnableBackupOnChange(t.Context(), fake, backups, 5, nil)

	user, err := cache.CreateUser(t.Context(), fake, "admin", "hash", settings.RoleAdmin)
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	// CreateUser itself is a write and legitimately backs up; only what follows
	// matters here.
	before := rotationBackups(t, opened, backups)

	key, err := cache.CreateAPIKey(t.Context(), fake, settings.NewAPIKey{UserID: user.ID, Name: "test", Hash: "hash"})
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}
	if err := cache.TouchAPIKey(t.Context(), fake, key.ID); err != nil {
		t.Fatalf("TouchAPIKey: %v", err)
	}

	after := rotationBackups(t, opened, backups)
	if after != before {
		t.Errorf("rotation backups went from %d to %d after CreateAPIKey/TouchAPIKey, want unchanged",
			before, after)
	}
}

// A write that failed must not throttle the next use: only a recorded touch holds the five-minute window.
func TestTouchAPIKey_AFailedWriteDoesNotSuppressTheNextTouch(t *testing.T) {
	cache, opened, _, _ := newCacheWithBackupDir(t)
	fake := clock.NewFakeAtEpoch()
	user, err := cache.CreateUser(t.Context(), fake, "admin", "hash", settings.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	key, err := cache.CreateAPIKey(t.Context(), fake, settings.NewAPIKey{UserID: user.ID, Name: "test", Hash: "hash"})
	if err != nil {
		t.Fatal(err)
	}
	exec := func(statement string) {
		t.Helper()
		if err := opened.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, statement)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TRIGGER refuse_touch BEFORE UPDATE ON api_key BEGIN SELECT RAISE(ABORT, 'busy'); END`)
	if err := cache.TouchAPIKey(t.Context(), fake, key.ID); err != nil {
		t.Fatal(err)
	}
	cache.FlushTouches()
	exec(`DROP TRIGGER refuse_touch`)

	fake.Advance(time.Second)
	if err := cache.TouchAPIKey(t.Context(), fake, key.ID); err != nil {
		t.Fatal(err)
	}
	cache.FlushTouches()
	keys, err := cache.ListAPIKeys(t.Context(), user.ID)
	if err != nil || len(keys) != 1 || keys[0].LastUsedAt.IsZero() {
		t.Fatalf("keys = %+v, %v; want the second touch recorded after the first failed", keys, err)
	}
}
