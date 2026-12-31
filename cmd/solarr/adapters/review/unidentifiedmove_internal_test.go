package review

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/makearr/Solarr/cmd/solarr/adapters/settingsview"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/moving/moverjob"
	"github.com/makearr/Solarr/internal/moving/renamejob"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/migrations"
)

type moveEnv struct {
	store              *store.Store
	resolver           UnidentifiedResolver
	moves              library.MoveJobs
	queued             library.Unidentified
	fsys               *fsx.Mem
	object             int64
	films, shows       int64
	sourceRoot, destin int64
}

const gigabyte = 1_000_000_000

func openMigrated(t *testing.T, fake clock.Clock, name string, owner func() (store.Owner, error)) *store.Store {
	t.Helper()
	directory := t.TempDir()
	if err := os.MkdirAll(filepath.Join(directory, "backups"), 0o750); err != nil {
		t.Fatal(err)
	}
	opened, err := storetest.Open(t, fake, store.Config{Name: name, Path: filepath.Join(directory, name+".db"), Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	migration, err := owner()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(t.Context(), opened, filepath.Join(directory, "backups"), migration); err != nil {
		t.Fatal(err)
	}
	return opened
}

// newMoveEnv is a queued video under a film library's root, and a series library with a root of its own.
func newMoveEnv(t *testing.T) moveEnv {
	t.Helper()
	fake := clock.NewFakeAtEpoch()
	cache, err := settings.NewCache(t.Context(), openMigrated(t, fake, "settings", migrations.Settings))
	if err != nil {
		t.Fatal(err)
	}
	libraries, queue := openMigrated(t, fake, "library", migrations.Library), openMigrated(t, fake, "jobs", migrations.Jobs)
	env := moveEnv{store: libraries, moves: library.NewMoveJobs(libraries), queued: library.NewUnidentified(libraries), fsys: fsx.NewMem(fake)}
	for _, spec := range []struct {
		mediaType, path string
		category, root  *int64
	}{{"movie", "/films", &env.films, &env.sourceRoot}, {"tv", "/shows", &env.shows, &env.destin}} {
		category, err := cache.CreateCategory(t.Context(), spec.mediaType, spec.path, 100)
		if err != nil {
			t.Fatal(err)
		}
		root, err := cache.CreateRootFolder(t.Context(), spec.path, spec.path)
		if err != nil {
			t.Fatal(err)
		}
		if err := cache.AttachRootFolder(t.Context(), settings.CategoryRoot{CategoryID: category.ID, RootFolderID: root.ID, AcceptsNew: true}); err != nil {
			t.Fatal(err)
		}
		if err := cache.SetRootFolderCapacity(t.Context(), root.ID, settings.RootFolderCapacity{
			Writable: true, TotalBytes: 100 * gigabyte, FreeBytes: 50 * gigabyte, CheckedAt: 1, FSID: "one",
		}); err != nil {
			t.Fatal(err)
		}
		if err := cache.SetRootFolderOnline(t.Context(), root.ID, true); err != nil {
			t.Fatal(err)
		}
		*spec.category, *spec.root = category.ID, root.ID
	}
	for _, file := range []string{"/films/Zanu/ep.mkv", "/films/Zanu/ep.srt"} {
		if err := env.fsys.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		handle, err := env.fsys.Create(file)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = handle.Write([]byte("picture"))
		if err := handle.Close(); err != nil {
			t.Fatal(err)
		}
	}
	registered, err := library.NewPhysical(libraries).RegisterBatch(t.Context(), env.sourceRoot, []library.PhysicalFile{
		{RelPath: "Zanu/ep.mkv", SizeBytes: 7, QuickHash: "q1", FirstSeenAt: fake.Now()},
	})
	if err != nil {
		t.Fatal(err)
	}
	env.object = registered[0].MediaObjectID
	if err := env.queued.Record(t.Context(), []library.QueueEntry{{MediaObjectID: env.object, RootFolderID: env.sourceRoot, RelPath: "Zanu/ep.mkv", At: 1}}); err != nil {
		t.Fatal(err)
	}
	registry := jobs.NewRegistry()
	registry.MustRegister(moverjob.Definition)
	env.resolver = UnidentifiedResolver{
		Unidentified: env.queued, Cache: cache, Clock: fake, FS: env.fsys, Objects: library.NewPhysical(libraries),
		Moves: renamejob.Engine{
			Config: renamejob.Config{Roots: settingsview.DrainRoots{Cache: cache}, MoveJobs: env.moves, Queue: jobs.NewQueue(queue, fake, registry, jobs.NoJitter), Clock: fake},
			FS:     env.fsys,
		},
	}
	return env
}

func TestMoveUnidentified_PreviewsThenStartsOneHeldMove(t *testing.T) {
	env := newMoveEnv(t)
	preview, err := env.resolver.MoveUnidentified(t.Context(), env.object, env.shows, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	if preview.Refusal != "" || preview.From != "/films/Zanu/ep.mkv" || preview.To != "/shows/Zanu/ep.mkv" ||
		preview.SizeBytes != 7 || !preview.Instant || preview.Companions != 1 || preview.Started || preview.RootFolderID != env.destin {
		t.Errorf("preview %+v", preview)
	}
	if held, err := env.moves.List(t.Context(), ""); err != nil || len(held) != 0 {
		t.Fatalf("a preview made jobs %v %v", held, err)
	}

	started, err := env.resolver.MoveUnidentified(t.Context(), env.object, env.shows, env.destin, false)
	if err != nil || !started.Started {
		t.Fatalf("started %+v %v", started, err)
	}
	jobsList, err := env.moves.List(t.Context(), "")
	if err != nil || len(jobsList) != 1 {
		t.Fatalf("jobs %v %v", jobsList, err)
	}
	items, err := env.moves.ListItems(t.Context(), jobsList[0].ID)
	if err != nil || len(items) != 1 || items[0].MediaObjectID != env.object || items[0].DestRootID != env.destin || items[0].DestRelPath != "Zanu/ep.mkv" {
		t.Errorf("items %+v %v", items, err)
	}
}

func TestMoveUnidentified_Refuses(t *testing.T) {
	env := newMoveEnv(t)
	if _, err := env.resolver.MoveUnidentified(t.Context(), env.object, env.films, 0, true); err == nil {
		t.Error("a library that serves the folder was a destination")
	}
	if got, err := env.resolver.MoveUnidentified(t.Context(), env.object, env.shows, env.sourceRoot, true); err != nil || got.Refusal == "" {
		t.Errorf("a root the library has not: %+v %v", got, err)
	}
	if err := env.fsys.MkdirAll("/shows/Zanu", 0o755); err != nil {
		t.Fatal(err)
	}
	if handle, err := env.fsys.Create("/shows/Zanu/ep.mkv"); err != nil || handle.Close() != nil {
		t.Fatal(err)
	}
	got, err := env.resolver.MoveUnidentified(t.Context(), env.object, env.shows, 0, false)
	if err != nil || got.Refusal != "a file is already there" || got.Started {
		t.Errorf("onto a file: %+v %v", got, err)
	}
}
