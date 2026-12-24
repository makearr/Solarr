package app

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

func TestABundleOfADamagedDatabaseKeepsTheCopyAndWritesNoBundle(t *testing.T) {
	root := t.TempDir()
	path, backups := filepath.Join(root, "library.db"), filepath.Join(root, "backups")
	if err := os.MkdirAll(backups, 0o750); err != nil {
		t.Fatal(err)
	}
	open := func() *store.Store {
		opened, err := store.Open(t.Context(), clock.NewSystem(), store.Config{Name: "library", Path: path})
		if err != nil {
			t.Fatal(err)
		}
		return opened
	}
	if err := open().Close(); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// The header claims free pages there are none of.
	binary.BigEndian.PutUint32(content[36:40], 7)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	opened := open()
	defer func() { _ = opened.Close() }()

	_, err = bundleBackup{FS: fsx.NewOS(), Directory: backups, Stores: []*store.Store{opened}, Clock: clock.NewSystem(), Staging: &sync.Mutex{}}.Take(t.Context())
	if !errors.Is(err, store.ErrCorrupt) {
		t.Fatalf("Take err = %v, want ErrCorrupt", err)
	}
	kept, _ := filepath.Glob(filepath.Join(backups, "library.db.rotation.*"+store.DamagedSuffix))
	bundles, listErr := store.ListBundles(fsx.NewOS(), backups)
	if len(kept) != 1 || listErr != nil || len(bundles) != 0 {
		t.Errorf("kept = %v, bundles = %v, %v", kept, bundles, listErr)
	}
}
