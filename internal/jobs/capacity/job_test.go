package capacity_test

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/jobs/capacity"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/migrations"
)

func newCache(t *testing.T) *settings.Cache {
	t.Helper()
	directory := t.TempDir()
	backups := filepath.Join(directory, "backups")
	if err := os.MkdirAll(backups, 0o755); err != nil {
		t.Fatalf("create backup directory: %v", err)
	}

	opened, err := storetest.Open(t, clock.NewFakeAtEpoch(), store.Config{
		Name: "settings", Path: filepath.Join(directory, "settings.db"),
		Logger: slog.New(slog.DiscardHandler),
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
	return cache
}

func TestJob_RunRefreshesAWritableRoot(t *testing.T) {
	cache := newCache(t)
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	if err := fsys.MkdirAll("/media/music", 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	fsys.SetDiskUsage(2_000_000_000_000, 800_000_000_000)

	root, err := cache.CreateRootFolder(t.Context(), "/media/music", "")
	if err != nil {
		t.Fatalf("CreateRootFolder: %v", err)
	}

	job := capacity.NewJob(capacity.Config{
		FS: fsys, Cache: cache, Clock: clock.NewFakeAtEpoch(), Logger: slog.New(slog.DiscardHandler),
	})
	if err := job.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	updated, found := cache.Snapshot().RootFolder(root.ID)
	if !found {
		t.Fatal("RootFolder not found after Run")
	}
	if !updated.Writable {
		t.Errorf("Writable = false, want true (the probe file wrote and removed cleanly)")
	}
	// Recorded so roots sharing a filesystem are recognised (it was never written before).
	if updated.FSID != "mem" {
		t.Errorf("FSID = %q, want the filesystem's id", updated.FSID)
	}
	if updated.TotalBytes == nil || *updated.TotalBytes != 2_000_000_000_000 {
		t.Errorf("TotalBytes = %v, want 2_000_000_000_000", updated.TotalBytes)
	}
	if updated.FreeBytes == nil || *updated.FreeBytes != 800_000_000_000 {
		t.Errorf("FreeBytes = %v, want 800_000_000_000", updated.FreeBytes)
	}
	if updated.CapacityCheckedAt == nil {
		t.Error("CapacityCheckedAt is nil, want it set")
	}
}

func TestJob_RunReportsAnUnwritableRootRatherThanFailingTheSweep(t *testing.T) {
	cache := newCache(t)
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	// /media/music is never created, so the write probe fails -- the same
	// shape an unmounted or permission-denied root produces for real.

	root, err := cache.CreateRootFolder(t.Context(), "/media/music", "")
	if err != nil {
		t.Fatalf("CreateRootFolder: %v", err)
	}

	job := capacity.NewJob(capacity.Config{
		FS: fsys, Cache: cache, Clock: clock.NewFakeAtEpoch(), Logger: slog.New(slog.DiscardHandler),
	})
	if err := job.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	updated, found := cache.Snapshot().RootFolder(root.ID)
	if !found {
		t.Fatal("RootFolder not found after Run")
	}
	if updated.Writable {
		t.Error("Writable = true, want false (the directory does not exist)")
	}
	if updated.WritableReason == "" {
		t.Error("WritableReason is empty, want a reason recorded")
	}
}

func TestJob_RunContinuesPastOneFailedRootToRefreshTheRest(t *testing.T) {
	cache := newCache(t)
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	if err := fsys.MkdirAll("/media/good", 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	// /media/bad is never created.

	bad, err := cache.CreateRootFolder(t.Context(), "/media/bad", "")
	if err != nil {
		t.Fatalf("CreateRootFolder: %v", err)
	}
	good, err := cache.CreateRootFolder(t.Context(), "/media/good", "")
	if err != nil {
		t.Fatalf("CreateRootFolder: %v", err)
	}

	job := capacity.NewJob(capacity.Config{
		FS: fsys, Cache: cache, Clock: clock.NewFakeAtEpoch(), Logger: slog.New(slog.DiscardHandler),
	})
	if err := job.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	updatedBad, _ := cache.Snapshot().RootFolder(bad.ID)
	if updatedBad.Writable {
		t.Error("bad root: Writable = true, want false")
	}
	updatedGood, _ := cache.Snapshot().RootFolder(good.ID)
	if !updatedGood.Writable {
		t.Error("good root: Writable = false, want true -- one bad root must not block the rest of the sweep")
	}
}

func TestJob_AnIdleDiskIsLeftAloneByBothScheduledChecks(t *testing.T) {
	cache := newCache(t)
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	if err := fsys.MkdirAll("/media/music", 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	root, err := cache.CreateRootFolder(t.Context(), "/media/music", "")
	if err != nil {
		t.Fatalf("CreateRootFolder: %v", err)
	}
	config := capacity.Config{
		FS: fsys, Cache: cache, Clock: clock.NewFakeAtEpoch(), Logger: slog.New(slog.DiscardHandler),
		Idle: func(settings.RootFolder) bool { return true },
	}
	if err := capacity.NewJob(config).Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatalf("capacity Run: %v", err)
	}
	if err := capacity.NewReachJob(config).Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatalf("reach Run: %v", err)
	}
	untouched, _ := cache.Snapshot().RootFolder(root.ID)
	if untouched.CapacityCheckedAt != nil {
		t.Fatalf("CapacityCheckedAt = %v, want nil: an idle disk must not be probed", *untouched.CapacityCheckedAt)
	}
	if _, err := fsys.Stat("/media/music/.mnx-write-probe"); err == nil {
		t.Fatal("a write probe was left behind")
	}
	config.Idle = func(settings.RootFolder) bool { return false }
	if err := capacity.NewJob(config).Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatalf("capacity Run: %v", err)
	}
	probed, _ := cache.Snapshot().RootFolder(root.ID)
	if probed.CapacityCheckedAt == nil {
		t.Fatal("a busy disk must be probed")
	}
}

func TestJob_AnIdleFolderWithoutAFilesystemIsMeasuredOnce(t *testing.T) {
	cache := newCache(t)
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	if err := fsys.MkdirAll("/media/music", 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	root, err := cache.CreateRootFolder(t.Context(), "/media/music", "")
	if err != nil {
		t.Fatalf("CreateRootFolder: %v", err)
	}
	if err := cache.SetRootFolderCapacity(t.Context(), root.ID, settings.RootFolderCapacity{TotalBytes: 1, CheckedAt: 1}); err != nil {
		t.Fatalf("SetRootFolderCapacity: %v", err)
	}
	config := capacity.Config{
		FS: fsys, Cache: cache, Clock: clock.NewFakeAtEpoch(), Logger: slog.New(slog.DiscardHandler),
		Idle: func(settings.RootFolder) bool { return true },
	}
	if err := capacity.NewJob(config).Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatalf("capacity Run: %v", err)
	}
	probed, _ := cache.Snapshot().RootFolder(root.ID)
	if probed.FSID != "mem" {
		t.Fatalf("FSID = %q, want it recorded", probed.FSID)
	}
}

// datasets is a pool whose datasets each have a filesystem number of their own.
type datasets struct{ *fsx.Mem }

func (datasets) FilesystemID(path string) (string, error) { return path, nil }

func TestJob_RunGivesTheDatasetsOfAPoolOneVolumeIdleOnesToo(t *testing.T) {
	cache := newCache(t)
	fsys := datasets{fsx.NewMem(clock.NewFakeAtEpoch())}
	fsys.SetDiskUsage(2_000_000_000_000, 800_000_000_000)
	if err := fsys.MkdirAll("/proc/self", 0o755); err != nil {
		t.Fatal(err)
	}
	table, err := fsys.Create("/proc/self/mountinfo")
	if err != nil {
		t.Fatal(err)
	}
	for index, name := range []string{"films", "songs"} {
		if err := fsys.MkdirAll("/media/"+name, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Fprintf(table, "%d 1 0:%d / /media/%s rw - zfs tank/%s rw\n", 40+index, 60+index, name, name); err != nil {
			t.Fatal(err)
		}
		if _, err := cache.CreateRootFolder(t.Context(), "/media/"+name, ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := table.Close(); err != nil {
		t.Fatal(err)
	}
	run := func(idle func(settings.RootFolder) bool) []settings.RootFolder {
		t.Helper()
		job := capacity.NewJob(capacity.Config{FS: fsys, Cache: cache, Clock: clock.NewFakeAtEpoch(), Logger: slog.New(slog.DiscardHandler), Idle: idle})
		if err := job.Run(t.Context(), jobs.Job{}); err != nil {
			t.Fatal(err)
		}
		return cache.Snapshot().RootFolders()
	}
	roots := run(nil)
	if roots[0].VolumeID == "" || roots[0].VolumeID != roots[1].VolumeID || roots[0].FSID == roots[1].FSID {
		t.Fatalf("volumes = %q %q on filesystems %q %q, want one volume", roots[0].VolumeID, roots[1].VolumeID, roots[0].FSID, roots[1].FSID)
	}
	fsys.SetDiskUsage(2_000_000_000_000, 300_000_000_000)
	roots = run(func(root settings.RootFolder) bool { return root.Path == "/media/songs" })
	if *roots[0].FreeBytes != 300_000_000_000 || *roots[1].FreeBytes != 300_000_000_000 || roots[0].VolumeID != roots[1].VolumeID {
		t.Errorf("after one idle sweep: %+v", roots)
	}
}

func TestJob_AFolderAddedDuringASweepIsMeasuredByIt(t *testing.T) {
	cache := newCache(t)
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	fsys.SetDiskUsage(2_000_000_000_000, 800_000_000_000)
	add := func(path string) {
		t.Helper()
		if err := fsys.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := cache.CreateRootFolder(t.Context(), path, ""); err != nil {
			t.Fatal(err)
		}
	}
	add("/media/films")
	sweeps := 0
	job := capacity.NewJob(capacity.Config{
		FS: fsys, Cache: cache, Clock: clock.NewFakeAtEpoch(), Logger: slog.New(slog.DiscardHandler),
		LibraryBytes: func(context.Context, int64) (int64, error) {
			if sweeps++; sweeps == 1 {
				add("/media/songs")
			}
			return 0, nil
		},
	})
	if err := job.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	roots := cache.Snapshot().RootFolders()
	if len(roots) != 2 || roots[1].VolumeID == "" || roots[0].VolumeID != roots[1].VolumeID || sweeps != 3 {
		t.Errorf("after %d readings: %+v", sweeps, roots)
	}
}
