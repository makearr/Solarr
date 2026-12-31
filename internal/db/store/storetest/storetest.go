// Package storetest opens migrated databases for tests from templates built once per test process.
package storetest

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/migrations"
)

var owners = map[string]func() (store.Owner, error){
	"library":    migrations.Library,
	"settings":   migrations.Settings,
	"jobs":       migrations.Jobs,
	"statistics": migrations.Statistics,
	"metadata":   migrations.Metadata,
}

var templates sync.Map // database name -> func() ([]byte, error)

// Open is store.Open for a test: a database that does not exist yet starts out migrated; closing stays the caller's.
func Open(t testing.TB, c clock.Clock, config store.Config) (*store.Store, error) {
	t.Helper()
	Seed(t, config.Name, config.Path)
	return store.Open(t.Context(), c, config)
}

// Seed writes the migrated database of that name at path, unless a file is there already; other names are left to the caller.
func Seed(t testing.TB, name, path string) {
	t.Helper()
	if _, known := owners[name]; !known {
		return
	}
	filesystem := fsx.NewOS()
	if _, err := filesystem.Stat(path); err == nil {
		return
	}
	build, _ := templates.LoadOrStore(name, sync.OnceValues(func() ([]byte, error) { return template(filesystem, t.TempDir(), name) }))
	content, err := build.(func() ([]byte, error))()
	if err != nil {
		t.Fatalf("%s template: %v", name, err)
	}
	if err := filesystem.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("seed %s: %v", name, err)
	}
	created, err := filesystem.CreateSecret(path)
	if err != nil {
		t.Fatalf("seed %s: %v", name, err)
	}
	if _, err := io.Copy(created, strings.NewReader(string(content))); err != nil {
		t.Fatalf("seed %s: %v", name, err)
	}
	if err := created.Close(); err != nil {
		t.Fatalf("seed %s: %v", name, err)
	}
}

// template migrates one database the way the server does and answers its bytes.
func template(filesystem fsx.FS, directory, name string) ([]byte, error) {
	ctx := context.Background()
	path := filepath.Join(directory, name+".db")
	opened, err := store.Open(ctx, clock.NewFakeAtEpoch(), store.Config{Name: name, Path: path, Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		return nil, err
	}
	owner, err := owners[name]()
	if err == nil {
		err = store.Migrate(ctx, opened, directory, owner)
	}
	// Closing the last connection folds the log into the file.
	if closeErr := opened.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, err
	}
	file, err := filesystem.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	return io.ReadAll(file)
}
