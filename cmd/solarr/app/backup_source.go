package app

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strings"
	"sync"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// backupSource satisfies apiserver.Backups from the backup directory (not a record, since a backup not on disk is not one); it lives here because it needs the *store.Store values the adapters layer cannot reach.
type backupSource struct {
	FS         fsx.FS
	Directory  string
	ConfigPath string
	// Stores is what RunNow backs up, in the order it backs them up.
	Stores []*store.Store
	// Staging is the lock bundleBackup takes.
	Staging *sync.Mutex
	// Version is the build a bundle's manifest names.
	Version string
}

// List answers every backup file present, newest first.
func (a backupSource) List(context.Context) ([]apiserver.BackupFileRow, error) {
	entries, err := a.FS.ReadDir(a.Directory)
	if err != nil {
		return nil, fmt.Errorf("adapters: read backup directory %q: %w", a.Directory, err)
	}
	rows := make([]apiserver.BackupFileRow, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir {
			continue
		}
		info, err := a.FS.Stat(path.Join(a.Directory, entry.Name))
		if err != nil {
			// A file that vanished between the listing and the stat is not an
			// error worth failing the whole screen for.
			continue
		}
		rows = append(rows, apiserver.BackupFileRow{
			Name: entry.Name, SizeBytes: info.Size, TakenAt: info.ModTime,
			PreMigration: strings.Contains(entry.Name, string(store.BackupPreMigration)),
		})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].TakenAt.After(rows[j].TakenAt) })
	return rows, nil
}

// RunNow takes one verified bundle of every store and config.yml and answers it. A failure on any store fails the
// whole request: reporting a partial backup as a backup is how someone discovers at restore time that half is missing.
func (a backupSource) RunNow(ctx context.Context) ([]apiserver.BackupFileRow, error) {
	bundlePath, err := bundleBackup{
		FS: a.FS, Directory: a.Directory, ConfigPath: a.ConfigPath, Stores: a.Stores, Clock: clock.NewSystem(), Staging: a.Staging, Version: a.Version,
	}.Take(ctx)
	if err != nil {
		return nil, fmt.Errorf("adapters: back up: %w", err)
	}
	info, err := a.FS.Stat(bundlePath)
	if err != nil {
		return nil, fmt.Errorf("adapters: stat backup %q: %w", bundlePath, err)
	}
	return []apiserver.BackupFileRow{{Name: path.Base(bundlePath), SizeBytes: info.Size, TakenAt: info.ModTime}}, nil
}

// Latest opens the newest bundle for download.
func (a backupSource) Latest(context.Context) (apiserver.BackupDownload, error) {
	bundles, err := store.ListBundles(a.FS, a.Directory)
	if err != nil {
		return apiserver.BackupDownload{}, err
	}
	if len(bundles) == 0 {
		return apiserver.BackupDownload{}, apiserver.ErrNoBackup
	}
	info, err := a.FS.Stat(bundles[0].Path)
	if err != nil {
		return apiserver.BackupDownload{}, fmt.Errorf("adapters: stat backup %q: %w", bundles[0].Path, err)
	}
	file, err := a.FS.Open(bundles[0].Path)
	if err != nil {
		return apiserver.BackupDownload{}, fmt.Errorf("adapters: open backup %q: %w", bundles[0].Path, err)
	}
	return apiserver.BackupDownload{Name: path.Base(bundles[0].Path), SizeBytes: info.Size, Content: file}, nil
}
