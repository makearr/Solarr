package app

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/config"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/logbuffer"
	"github.com/makearr/Solarr/internal/platform/measure"
)

func startOn(t *testing.T, loaded config.Config) *process {
	t.Helper()
	ring := logbuffer.NewRing(slog.DiscardHandler, 16)
	running := &process{timings: &timings{rec: measure.New(clock.NewSystem())}, config: loaded, fsys: fsx.NewOS(), logger: slog.New(ring), logRing: ring}
	if err := running.openDatabases(t.Context()); err != nil {
		running.close()
		t.Fatalf("openDatabases: %v", err)
	}
	return running
}

// A damaged library with no backup to take its place is rebuilt from what can be read, and the process starts.
func TestStartSalvagesALibraryNoBackupCanReplace(t *testing.T) {
	root := t.TempDir()
	loaded := config.Default()
	loaded.Paths = config.Paths{ConfigDir: root, DBDir: filepath.Join(root, "db"), CacheDir: filepath.Join(root, "cache"), MediaCoverDir: filepath.Join(root, "mediacover"), BackupDir: filepath.Join(root, "backups")}
	for _, dir := range []string{loaded.Paths.DBDir, loaded.Paths.CacheDir, loaded.Paths.MediaCoverDir, loaded.Paths.BackupDir} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	key, err := config.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	loaded.Security.EncryptionKey = key

	first := startOn(t, loaded)
	files := make([]library.PhysicalFile, 2000)
	for i := range files {
		name := strconv.Itoa(i)
		files[i] = library.PhysicalFile{RelPath: "Invented Artist/Invented Album/" + name + ".flac", SizeBytes: int64(1000 + i), QuickHash: "hash-" + name, FirstSeenAt: goldenSeededAt}
	}
	if _, err := library.NewPhysical(first.library).RegisterBatch(t.Context(), 1, files); err != nil {
		t.Fatal(err)
	}
	if err := first.library.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO work (media_type, canonical_title, sort_title, added_at, updated_at)
			VALUES ('music', 'Invented Lantern', 'invented lantern', 1, 1)`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	first.close()
	// Every backup goes: the copies made before the first migrations would otherwise be restored.
	if err := os.RemoveAll(loaded.Paths.BackupDir); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(loaded.Paths.BackupDir, 0o750); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(loaded.Paths.DBDir, "library.db")
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pageSize := int(binary.BigEndian.Uint16(content[16:18]))
	// A leaf of the files' own table, not one of the schema's.
	for page := 1; page < len(content)/pageSize; page++ {
		if start := page * pageSize; content[start] == 13 && bytes.Contains(content[start:start+pageSize], []byte("hash-1500")) {
			copy(content[start:start+pageSize], bytes.Repeat([]byte{0xAB}, pageSize))
			break
		}
	}
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.VerifyFile(context.Background(), fsx.NewOS(), "library", path); !errors.Is(err, store.ErrCorrupt) {
		t.Fatalf("the fixture is not damaged: %v", err)
	}

	second := startOn(t, loaded)
	defer second.close()
	if err := second.library.Check(t.Context(), true); err != nil {
		t.Errorf("salvaged library: %v", err)
	}
	var kept int
	if err := second.library.Read().QueryRowContext(t.Context(), "SELECT COUNT(*) FROM media_object").Scan(&kept); err != nil || kept < 1800 {
		t.Errorf("kept %d of 2000 files, %v", kept, err)
	}
	var dangling, found, keys int
	if err := second.library.Read().QueryRowContext(t.Context(), `SELECT (SELECT COUNT(*) FROM pragma_foreign_key_check),
		(SELECT COUNT(*) FROM title_search WHERE title_search MATCH 'lantern'), (SELECT COUNT(*) FROM work_sort_key)`).
		Scan(&dangling, &found, &keys); err != nil || dangling != 0 || found != 1 || keys != 1 {
		t.Errorf("dangling %d, title found %d, sort keys %d, %v", dangling, found, keys, err)
	}
	recovered, err := filepath.Glob(filepath.Join(loaded.Paths.DBDir, recoveryDirName, "*", "library.db"))
	if err != nil || len(recovered) != 1 {
		t.Errorf("damaged files kept = %v, %v", recovered, err)
	}
}
