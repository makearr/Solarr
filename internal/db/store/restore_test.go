package store_test

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

func packed(t *testing.T, members map[string][]byte) []byte {
	t.Helper()
	var out bytes.Buffer
	encoder, err := zstd.NewWriter(&out)
	if err != nil {
		t.Fatal(err)
	}
	archive := tar.NewWriter(encoder)
	for name, content := range members {
		if err := archive.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(content))}); err != nil {
			t.Fatal(err)
		}
		if _, err := archive.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(archive.Close(), encoder.Close()); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func knownAt(version int) map[string]store.Owner {
	owner := store.Owner{Name: store.CoreOwner, Migrations: []store.Migration{{Version: version, Up: "CREATE TABLE t (i INTEGER);"}}}
	return map[string]store.Owner{"settings": owner, "jobs": owner, "library": owner, "statistics": owner}
}

// schemaDatabase is a database file that records one core migration.
func schemaDatabase(t *testing.T, version int) []byte {
	return migratedDatabase(t, version, "CREATE TABLE t (i INTEGER);")
}

func migratedDatabase(t *testing.T, version int, up string) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), "one.db")
	opened, err := store.Open(t.Context(), clock.NewSystem(), store.Config{Name: "one", Path: path})
	if err != nil {
		t.Fatal(err)
	}
	err = store.Migrate(t.Context(), opened, t.TempDir(), store.Owner{Name: store.CoreOwner, Migrations: []store.Migration{
		{Version: version, Up: up},
	}})
	if err := errors.Join(err, opened.Close()); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestStage_SaysWhyABundleCannotBeRestored(t *testing.T) {
	good, newer := schemaDatabase(t, 3), schemaDatabase(t, 9)
	changed := migratedDatabase(t, 3, "CREATE TABLE t (i INTEGER, j INTEGER);")
	known := knownAt(3)
	whole := func() map[string][]byte {
		return map[string][]byte{"config.yml": []byte("security:\n"), "settings.db": good, "jobs.db": good, "library.db": good, "statistics.db": good}
	}
	wrongSum, err := json.Marshal(store.Manifest{Databases: []store.ManifestDatabase{{Name: "library", SHA256: "00"}}})
	if err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		change func(map[string][]byte)
		want   []string
	}{
		"whole":        {func(map[string][]byte) {}, nil},
		"newer":        {func(m map[string][]byte) { m["library.db"] = newer }, []string{"library.db cannot be opened by this build: store: database was migrated by a newer build"}},
		"other build":  {func(m map[string][]byte) { m["jobs.db"] = changed }, []string{"jobs.db cannot be opened by this build: store: applied migration"}},
		"short":        {func(m map[string][]byte) { delete(m, "jobs.db") }, []string{"it holds no jobs.db"}},
		"no config":    {func(m map[string][]byte) { delete(m, "config.yml") }, []string{"it holds no config.yml"}},
		"not ours":     {func(m map[string][]byte) { m["library.db"] = []byte(strings.Repeat("x", 4096)) }, []string{"library.db fails its check"}},
		"wrong sum":    {func(m map[string][]byte) { m["manifest.json"] = wrongSum }, []string{"settings.db is not", "jobs.db is not", "library.db is not", "statistics.db is not"}},
		"extra member": {func(m map[string][]byte) { m["evil.sh"] = []byte("x") }, nil},
	} {
		members := whole()
		test.change(members)
		found, err := store.Stage(t.Context(), fsx.NewOS(), bytes.NewReader(packed(t, members)), t.TempDir(), known)
		if name == "extra member" {
			if !errors.Is(err, store.ErrInvalidBundle) {
				t.Errorf("%s: err = %v", name, err)
			}
			continue
		}
		if err != nil || len(found.Problems) != len(test.want) {
			t.Errorf("%s: problems = %q, %v", name, found.Problems, err)
			continue
		}
		for _, want := range test.want {
			if !slices.ContainsFunc(found.Problems, func(got string) bool { return strings.HasPrefix(got, want) }) {
				t.Errorf("%s: problems = %q, want %q", name, found.Problems, want)
			}
		}
	}
}

func TestSwap_ChecksFirstKeepsWhatItReplacesAndResumes(t *testing.T) {
	root := t.TempDir()
	directory, kept := filepath.Join(root, "restore"), filepath.Join(root, "kept")
	write := func(path, text string) {
		t.Helper()
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(text), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) string {
		data, _ := os.ReadFile(path)
		return string(data)
	}
	sum := func(text string) string {
		path := filepath.Join(t.TempDir(), "s")
		write(path, text)
		manifest, err := store.NewManifest(t.Context(), fsx.NewOS(), nil, "", "", clock.NewSystem().Now())
		if err != nil || manifest.KeyFingerprint != "" {
			t.Fatal(manifest, err)
		}
		return store.FileSum(fsx.NewOS(), path)
	}
	write(filepath.Join(root, "library.db"), "old library")
	write(filepath.Join(root, "library.db-wal"), "old log")
	write(filepath.Join(root, "jobs.db"), "old jobs")
	write(filepath.Join(directory, "staged", "library.db"), "new library")
	write(filepath.Join(directory, "staged", "jobs.db"), "tampered")
	pending := store.PendingRestore{Kept: kept, Databases: []store.ManifestDatabase{
		{Name: "library", SHA256: sum("new library")}, {Name: "jobs", SHA256: sum("new jobs")},
	}}
	if err := store.Swap(fsx.NewOS(), root, directory, pending); !errors.Is(err, store.ErrInvalidBundle) {
		t.Fatalf("err = %v", err)
	}
	if read(filepath.Join(root, "library.db")) != "old library" {
		t.Fatal("a bundle that failed its check replaced a database")
	}
	write(filepath.Join(directory, "staged", "jobs.db"), "new jobs")
	for range 2 {
		if err := store.Swap(fsx.NewOS(), root, directory, pending); err != nil {
			t.Fatal(err)
		}
	}
	got := []string{
		read(filepath.Join(root, "library.db")), read(filepath.Join(root, "library.db-wal")), read(filepath.Join(root, "jobs.db")),
		read(filepath.Join(kept, "library.db")), read(filepath.Join(kept, "library.db-wal")), read(filepath.Join(kept, "jobs.db")),
	}
	if want := []string{"new library", "", "new jobs", "old library", "old log", "old jobs"}; !slices.Equal(got, want) {
		t.Errorf("files = %q, want %q", got, want)
	}
}

func TestSwap_CutShortAndThenDamagedSaysSoInsteadOfDroppingIt(t *testing.T) {
	root := t.TempDir()
	directory, kept := filepath.Join(root, "restore"), filepath.Join(root, "kept")
	write := func(path, text string) {
		t.Helper()
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(text), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	sum := func(text string) string {
		path := filepath.Join(t.TempDir(), "s")
		write(path, text)
		return store.FileSum(fsx.NewOS(), path)
	}
	pending := store.PendingRestore{Kept: kept, Databases: []store.ManifestDatabase{
		{Name: "library", SHA256: sum("new library")}, {Name: "jobs", SHA256: sum("new jobs")},
	}}
	staged := filepath.Join(directory, "staged", "jobs.db")
	for name, test := range map[string]struct {
		leave func()
		want  error
	}{
		"nothing moved yet, the other gone": {func() {
			write(filepath.Join(root, "library.db"), "old library")
			write(filepath.Join(directory, "staged", "library.db"), "new library")
		}, store.ErrInvalidBundle},
		"one already swapped, the other damaged": {func() {
			write(filepath.Join(root, "library.db"), "new library")
			write(staged, "tampered")
		}, store.ErrRestoreHalfDone},
		"one already swapped, the other gone": {func() { write(filepath.Join(root, "library.db"), "new library") }, store.ErrRestoreHalfDone},
		"only the old log moved, then damaged": {func() {
			write(filepath.Join(root, "library.db"), "old library")
			write(filepath.Join(directory, "staged", "library.db"), "new library")
			write(filepath.Join(kept, "library.db-wal"), "old log")
			write(staged, "tampered")
		}, store.ErrRestoreHalfDone},
	} {
		if err := errors.Join(os.RemoveAll(directory), os.RemoveAll(kept), os.RemoveAll(filepath.Join(root, "library.db"))); err != nil {
			t.Fatal(err)
		}
		test.leave()
		err := store.Swap(fsx.NewOS(), root, directory, pending)
		if !errors.Is(err, test.want) {
			t.Errorf("%s: err = %v, want %v", name, err, test.want)
		}
	}
}
