package review

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/importjob"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/migrations"
)

// statedTrack puts the work's one part on disc 1, track 1.
type statedTrack struct{}

func (statedTrack) MediaType() string { return "music" }

func (statedTrack) Place(library.WorkDetail, library.PartDetail) (importjob.UseFile, error) {
	return importjob.UseFile{Provider: "musicbrainz:test", ExternalID: "rg-1", Disc: 1, Track: 1}, nil
}

// statedPairing reads any file as the track it is told to.
type statedPairing struct {
	batch.Importer
	disc, track int
	durationMs  int64
}

func (s *statedPairing) Pairing(_ context.Context, request batch.HeldRequest, _ bool) (batch.Pairing, error) {
	return batch.Pairing{
		As: *request.As, ReleaseID: "rel-1",
		Files:  []batch.PairedFile{{RelPath: request.Unit.Media[0].RelPath, Title: "Glass Meridian", Codec: "mp3", DurationMs: s.durationMs, Disc: s.disc, Track: s.track}},
		Tracks: []batch.PairTrack{{Disc: 1, Position: 1, Title: "Glass Meridian", DurationMs: 200000}},
	}, nil
}

func (s *statedPairing) PlannedPath(context.Context, batch.HeldRequest) (string, error) {
	return "/music/Mirela Tovan/01.mp3", nil
}

// A preview queues nothing; a file that looks like another track or another length is refused until said to be used
// anyway, and a track that has a file takes none.
func TestFileUse_AsksBeforeUsingAFileThatMayBeAnotherTrack(t *testing.T) {
	fake := clock.NewFakeAtEpoch()
	cache, err := settings.NewCache(t.Context(), openMigrated(t, fake, "settings", migrations.Settings))
	if err != nil {
		t.Fatal(err)
	}
	category, err := cache.CreateCategory(t.Context(), "music", "Music", 100)
	if err != nil {
		t.Fatal(err)
	}
	libraries := openMigrated(t, fake, "library", migrations.Library)
	identity := library.NewIdentity(libraries)
	works, err := identity.ResolveWorks(t.Context(), fake.Now(), []library.WorkLink{{
		Provider: "musicbrainz:test", ExternalID: "rg-1", Confidence: 1,
		Work: library.WorkIdentity{MediaType: "music", CanonicalTitle: "Quiet Meridian"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	var partID int64
	if err := libraries.Write(t.Context(), store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		created, err := librarydb.New(tx).CreateWorkPart(ctx, librarydb.CreateWorkPartParams{WorkID: works[0], MediaRef: "disc1:track1", SortKey: "0001", Monitored: 1})
		partID = created.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	fsys := fsx.NewMem(fake)
	if err := fsys.MkdirAll("/shelf", 0o755); err != nil {
		t.Fatal(err)
	}
	handle, err := fsys.Create("/shelf/track.mp3")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := handle.Write(make([]byte, 4<<20)); err != nil {
		t.Fatal(err)
	}
	if err := handle.Close(); err != nil {
		t.Fatal(err)
	}
	registry := jobs.NewRegistry()
	registry.MustRegister(importjob.Definition)
	queue := jobs.NewQueue(openMigrated(t, fake, "jobs", migrations.Jobs), fake, registry, jobs.NoJitter)
	pairing := &statedPairing{disc: 1, track: 1, durationMs: 209000}
	use := FileUse{
		Works: library.NewWorks(libraries), Physical: library.NewPhysical(libraries), Settings: cache, Queue: queue,
		Manual: importjob.NewManualCommitter(fsys, library.NewImportSessions(libraries), library.NewPacks(libraries),
			func(int64) batch.Importer { return pairing }),
		CheckSource: func(string) error { return nil }, Track: statedTrack{},
	}
	path, apply, anyway := "/shelf/track.mp3", true, true
	ask := func(apply, anyway *bool) (gen.UseFilePreview, error) {
		return use.UseFile(t.Context(), works[0], partID, gen.UseFileRequest{CategoryId: category.ID, Path: &path, Apply: apply, Anyway: anyway})
	}
	queued := func() bool {
		t.Helper()
		active, err := queue.HasActive(t.Context(), importjob.ActionKeyOf(importjob.Payload{
			SourcePath: path, Use: &importjob.UseFile{ExternalID: "rg-1", Disc: 1, Track: 1},
		}))
		if err != nil {
			t.Fatal(err)
		}
		return active
	}

	view, err := ask(nil, nil)
	want := gen.UseFilePreview{
		Path: path, Title: "Glass Meridian", Codec: "mp3", DurationMs: 209000, TrackTitle: "Glass Meridian", TrackDurationMs: 200000,
		PlannedPath: "/music/Mirela Tovan/01.mp3", Mismatches: []gen.UseFilePreviewMismatches{},
	}
	if err != nil || !reflect.DeepEqual(view, want) || queued() {
		t.Fatalf("preview = %+v, %v, queued %t", view, err, queued())
	}
	for name, stated := range map[string]statedPairing{
		"another track":  {disc: 1, track: 2, durationMs: 200000},
		"nothing":        {durationMs: 200000},
		"another length": {disc: 1, track: 1, durationMs: 189000},
	} {
		*pairing = stated
		if _, err := ask(&apply, nil); !errors.Is(err, apiserver.ErrFileMismatch) || queued() {
			t.Errorf("%s: %v, queued %t; want it asked about", name, err, queued())
		}
	}
	view, err = ask(&apply, &anyway)
	if err != nil || !view.Queued || !queued() {
		t.Errorf("use it anyway = %+v, %v, queued %t", view, err, queued())
	}

	held, err := library.NewPhysical(libraries).RegisterBatch(t.Context(), 1, []library.PhysicalFile{{RelPath: "held.mp3", SizeBytes: 1, QuickHash: "h", FirstSeenAt: fake.Now()}})
	if err != nil {
		t.Fatal(err)
	}
	desired := library.NewDesired(libraries)
	item, err := desired.EnsureAlbumItem(t.Context(), library.AlbumRequest{WorkID: works[0], CategoryID: category.ID, ProfileID: 1, Monitored: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := libraries.Write(t.Context(), store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).AttachFile(ctx, librarydb.AttachFileParams{DesiredItemID: item.ID, MediaObjectID: held[0].MediaObjectID, Role: "primary", MediaRef: "disc1:track1", AddedAt: 1})
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := ask(nil, nil); !errors.Is(err, apiserver.ErrInvalidChoice) {
		t.Errorf("a track with a file: %v", err)
	}
}

// stuckImporter reads until the request's limit ends it.
type stuckImporter struct{ batch.Importer }

func (stuckImporter) Pairing(ctx context.Context, _ batch.HeldRequest, _ bool) (batch.Pairing, error) {
	<-ctx.Done()
	return batch.Pairing{}, ctx.Err()
}

func (stuckImporter) PlannedPath(context.Context, batch.HeldRequest) (string, error) { return "", nil }

// A reading that does not finish is said so, before the server would cut the answer off.
func TestFileUse_AReadingThatDoesNotFinishSaysSo(t *testing.T) {
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	if err := fsys.MkdirAll("/music", 0o755); err != nil {
		t.Fatal(err)
	}
	handle, err := fsys.Create("/music/01.flac")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := handle.Write(make([]byte, 4<<20)); err != nil {
		t.Fatal(err)
	}
	if err := handle.Close(); err != nil {
		t.Fatal(err)
	}
	use := FileUse{
		ReadLimit: 10 * time.Millisecond,
		Manual:    importjob.NewManualCommitter(fsys, library.ImportSessions{}, library.Packs{}, func(int64) batch.Importer { return stuckImporter{} }),
	}
	if _, err := use.preview(t.Context(), 1, "/music/01.flac", importjob.UseFile{Disc: 1, Track: 1}); !errors.Is(err, apiserver.ErrFileUnread) {
		t.Errorf("error = %v, want ErrFileUnread", err)
	}
}
