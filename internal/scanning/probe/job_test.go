package probe_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/platform/paginate"
	"github.com/makearr/Solarr/internal/platform/previewstore"
	"github.com/makearr/Solarr/internal/scanning/probe"
	"github.com/makearr/Solarr/migrations"
)

func newLibrary(t *testing.T) *store.Store {
	t.Helper()
	directory := t.TempDir()
	if err := os.MkdirAll(filepath.Join(directory, "backups"), 0o755); err != nil {
		t.Fatalf("create backup directory: %v", err)
	}
	opened, err := storetest.Open(t, clock.NewFakeAtEpoch(), store.Config{
		Name: "library", Path: filepath.Join(directory, "library.db"),
		Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = opened.Close() })

	owner, err := migrations.Library()
	if err != nil {
		t.Fatalf("migrations: %v", err)
	}
	if err := store.Migrate(t.Context(), opened, filepath.Join(directory, "backups"), owner); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return opened
}

type fakeRoots map[int64]settings.RootFolder

func (f fakeRoots) RootFolder(id int64) (settings.RootFolder, bool) {
	root, found := f[id]
	return root, found
}

// fakeTool answers every path with the same fixed measurement.
type fakeTool struct{ measured mediatool.Measured }

func (f *fakeTool) Available(context.Context) error { return nil }

func (f *fakeTool) ReadTags(_ context.Context, paths []string) ([]mediatool.Probe, error) {
	probes := make([]mediatool.Probe, len(paths))
	for index, p := range paths {
		probes[index] = mediatool.Probe{Path: p, Measured: f.measured}
	}
	return probes, nil
}

func (f *fakeTool) WriteTags(context.Context, []mediatool.TagEdit) ([]mediatool.TagResult, error) {
	return nil, nil
}

func (*fakeTool) AudioStreamMD5(context.Context, string) (string, error) {
	return "", mediatool.ErrToolMissing
}

func (f *fakeTool) Fingerprint(context.Context, []string) ([]mediatool.Fingerprint, error) {
	return nil, nil
}

func TestJob_RunProbesEveryUnmeasuredFile(t *testing.T) {
	opened := newLibrary(t)
	physical := library.NewPhysical(opened)

	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "track.flac"), []byte("not real audio, the tool is faked"), 0o644); err != nil {
		t.Fatalf("write fixture file: %v", err)
	}

	ids, err := physical.RegisterBatch(t.Context(), 1, []library.PhysicalFile{
		{RelPath: "track.flac", SizeBytes: 34, QuickHash: "hash-1", FirstSeenAt: time.Unix(0, 0)},
	})
	if err != nil {
		t.Fatalf("RegisterBatch: %v", err)
	}

	job := probe.NewJob(probe.Config{
		Physical: physical,
		Coverage: library.NewProbeCoverage(opened, clock.NewFakeAtEpoch()),
		Roots:    fakeRoots{1: settings.RootFolder{ID: 1, Path: root, Online: true}},
		Tool: &fakeTool{measured: mediatool.Measured{
			FormatName: "flac", AudioCodec: "flac", SampleRate: 44100,
			BitDepth: 16, Channels: 2, AudioBitrate: 705600, OverallBitrate: 705600,
			Duration: 3 * time.Second,
		}},
		Clock:  clock.NewFakeAtEpoch(),
		Logger: slog.New(slog.DiscardHandler),
	})

	if err := job.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	object, err := librarydb.New(opened.Read()).GetMediaObject(t.Context(), ids[0].MediaObjectID)
	if err != nil {
		t.Fatalf("GetMediaObject: %v", err)
	}
	if !object.MeasuredAttributesID.Valid {
		t.Fatal("MeasuredAttributesID was not set after Run")
	}
	if object.OverallBitrate.Int64 != 705600 {
		t.Errorf("OverallBitrate = %d, want 705600", object.OverallBitrate.Int64)
	}

	attrs, err := librarydb.New(opened.Read()).GetAttributes(t.Context(), object.MeasuredAttributesID.Int64)
	if err != nil {
		t.Fatalf("GetAttributes: %v", err)
	}
	if attrs.AudioCodec.String != "flac" || !attrs.Lossless.Valid || attrs.Lossless.Int64 != 1 {
		t.Errorf("interned attributes = %+v, want audio_codec=flac lossless=true", attrs)
	}

	// A second run must find nothing left to probe -- the whole point of
	// ListUnmeasured's WHERE clause.
	files, err := physical.ListUnmeasured(t.Context(), 0, 100, 0)
	if err != nil {
		t.Fatalf("ListUnmeasured: %v", err)
	}
	if len(files) != 0 {
		t.Errorf("ListUnmeasured after Run = %+v, want none left", files)
	}
}

func TestJob_RunSurvivesAMissingRootFolder(t *testing.T) {
	opened := newLibrary(t)
	physical := library.NewPhysical(opened)

	if _, err := physical.RegisterBatch(t.Context(), 99, []library.PhysicalFile{
		{RelPath: "orphan.flac", SizeBytes: 10, QuickHash: "hash-2", FirstSeenAt: time.Unix(0, 0)},
	}); err != nil {
		t.Fatalf("RegisterBatch: %v", err)
	}

	job := probe.NewJob(probe.Config{
		Physical: physical,
		Coverage: library.NewProbeCoverage(opened, clock.NewFakeAtEpoch()),
		Roots:    fakeRoots{}, // root 99 is not configured
		Tool:     &fakeTool{},
		Clock:    clock.NewFakeAtEpoch(),
		Logger:   slog.New(slog.DiscardHandler),
	})

	// A file whose root vanished must not fail the whole sweep.
	if err := job.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatalf("Run: %v", err)
	}
}

// slowTool is fakeTool taking a minute of the fake clock per file.
type slowTool struct {
	fakeTool
	clock *clock.Fake
}

func (s *slowTool) ReadTags(ctx context.Context, paths []string) ([]mediatool.Probe, error) {
	s.clock.Advance(3 * time.Minute)
	return s.fakeTool.ReadTags(ctx, paths)
}

// A first sweep of a large library must not hold the one-slot maintenance pool for hours: after
// a batch past its time budget the run yields, keeping what it measured.
func TestJob_RunYieldsOnceItsTimeIsSpent(t *testing.T) {
	opened := newLibrary(t)
	physical := library.NewPhysical(opened)
	root := t.TempDir()
	files := make([]library.PhysicalFile, 150)
	for index := range files {
		name := fmt.Sprintf("track-%03d.flac", index)
		if err := os.WriteFile(filepath.Join(root, name), []byte("faked"), 0o644); err != nil {
			t.Fatalf("write fixture file: %v", err)
		}
		files[index] = library.PhysicalFile{RelPath: name, SizeBytes: 5, QuickHash: name, FirstSeenAt: time.Unix(0, 0)}
	}
	if _, err := physical.RegisterBatch(t.Context(), 1, files); err != nil {
		t.Fatalf("RegisterBatch: %v", err)
	}
	fake := clock.NewFakeAtEpoch()
	job := probe.NewJob(probe.Config{
		Physical: physical,
		Coverage: library.NewProbeCoverage(opened, fake),
		Roots:    fakeRoots{1: settings.RootFolder{ID: 1, Path: root, Online: true}},
		Tool: &slowTool{clock: fake, fakeTool: fakeTool{measured: mediatool.Measured{
			FormatName: "flac", AudioCodec: "flac", SampleRate: 44100, Duration: time.Second,
		}}},
		Clock:  fake,
		Logger: slog.New(slog.DiscardHandler),
	})

	if err := job.Run(t.Context(), jobs.Job{}); !errors.Is(err, jobs.ErrYield) {
		t.Fatalf("Run = %v, want it to yield", err)
	}
	left, err := physical.ListUnmeasured(t.Context(), 0, 200, 0)
	if err != nil {
		t.Fatalf("ListUnmeasured: %v", err)
	}
	if len(left) != 50 {
		t.Errorf("%d files left unmeasured, want the 50 past the first batch", len(left))
	}
}

// With nothing waiting in the pool the sweep runs on past its time budget: one long task, not a new one every two minutes.
func TestJob_RunKeepsGoingWhileNothingWaitsForItsSlot(t *testing.T) {
	opened := newLibrary(t)
	physical := library.NewPhysical(opened)
	root := t.TempDir()
	files := make([]library.PhysicalFile, 150)
	for index := range files {
		name := fmt.Sprintf("track-%03d.flac", index)
		if err := os.WriteFile(filepath.Join(root, name), []byte("faked"), 0o644); err != nil {
			t.Fatalf("write fixture file: %v", err)
		}
		files[index] = library.PhysicalFile{RelPath: name, SizeBytes: 5, QuickHash: name, FirstSeenAt: time.Unix(0, 0)}
	}
	if _, err := physical.RegisterBatch(t.Context(), 1, files); err != nil {
		t.Fatalf("RegisterBatch: %v", err)
	}
	fake := clock.NewFakeAtEpoch()
	waiting := false
	job := probe.NewJob(probe.Config{
		Physical: physical,
		Coverage: library.NewProbeCoverage(opened, fake),
		Roots:    fakeRoots{1: settings.RootFolder{ID: 1, Path: root, Online: true}},
		Tool: &slowTool{clock: fake, fakeTool: fakeTool{measured: mediatool.Measured{
			FormatName: "flac", AudioCodec: "flac", SampleRate: 44100, Duration: time.Second,
		}}},
		Clock:         fake,
		Logger:        slog.New(slog.DiscardHandler),
		OthersWaiting: func(context.Context) bool { return waiting },
	})
	progress := jobs.NewRunning(fake).Start(jobs.Job{ID: 1})
	if err := job.Run(t.Context(), jobs.Job{Progress: progress}); err != nil {
		t.Fatalf("Run = %v, want it to finish: nobody waits for the slot", err)
	}
	left, err := physical.ListUnmeasured(t.Context(), 0, 200, 0)
	if err != nil || len(left) != 0 {
		t.Fatalf("left unmeasured %d, %v; want none", len(left), err)
	}
}

// A file measured before the probe read lyrics languages is read again, once.
func TestJob_RunReadsAgainAFileMeasuredBeforeLyricsLanguages(t *testing.T) {
	opened := newLibrary(t)
	physical := library.NewPhysical(opened)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "track.flac"), []byte("not real audio, the tool is faked"), 0o644); err != nil {
		t.Fatal(err)
	}
	ids, err := physical.RegisterBatch(t.Context(), 1, []library.PhysicalFile{
		{RelPath: "track.flac", SizeBytes: 34, QuickHash: "hash-1", FirstSeenAt: time.Unix(0, 0)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := physical.RecordMeasured(t.Context(), ids[0].MediaObjectID, library.AttributeClaim{AudioCodec: "flac"},
		library.MeasuredScalars{}, "", 1); err != nil {
		t.Fatal(err)
	}
	if stale, err := physical.ListStaleProbes(t.Context(), 0, 10, 0); err != nil || len(stale) != 1 {
		t.Fatalf("stale before = %+v, %v; want the one file", stale, err)
	}

	job := probe.NewJob(probe.Config{
		Physical: physical, Coverage: library.NewProbeCoverage(opened, clock.NewFakeAtEpoch()),
		Roots: fakeRoots{1: settings.RootFolder{ID: 1, Path: root, Online: true}},
		Tool: &fakeTool{measured: mediatool.Measured{
			AudioCodec: "flac", Duration: 3 * time.Second, LyricsLanguages: []string{"de"},
		}},
		Clock: clock.NewFakeAtEpoch(), Logger: slog.New(slog.DiscardHandler),
	})
	if err := job.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if stale, err := physical.ListStaleProbes(t.Context(), 0, 10, 0); err != nil || len(stale) != 0 {
		t.Errorf("stale after = %+v, %v; want none", stale, err)
	}
	object, err := librarydb.New(opened.Read()).GetMediaObject(t.Context(), ids[0].MediaObjectID)
	if err != nil {
		t.Fatal(err)
	}
	attrs, err := librarydb.New(opened.Read()).GetAttributes(t.Context(), object.MeasuredAttributesID.Int64)
	if err != nil || attrs.LyricsLanguages.String != `["de"]` {
		t.Errorf("lyrics languages = %q, %v; want [\"de\"]", attrs.LyricsLanguages.String, err)
	}
}

func TestJob_RunHashesVideoScannedBeforeTheHashExisted(t *testing.T) {
	opened := newLibrary(t)
	physical := library.NewPhysical(opened)
	root := t.TempDir()
	content := make([]byte, 70000)
	for index := range content {
		content[index] = byte(index % 251)
	}
	for _, name := range []string{"big.mkv", "small.mkv"} {
		data := content
		if name == "small.mkv" {
			data = content[:100]
		}
		if err := os.WriteFile(filepath.Join(root, name), data, 0o644); err != nil {
			t.Fatalf("write fixture file: %v", err)
		}
	}
	ids, err := physical.RegisterBatch(t.Context(), 1, []library.PhysicalFile{
		{RelPath: "big.mkv", SizeBytes: 70000, QuickHash: "big", FirstSeenAt: time.Unix(0, 0)},
		{RelPath: "small.mkv", SizeBytes: 100, QuickHash: "small", FirstSeenAt: time.Unix(0, 0)},
	})
	if err != nil {
		t.Fatalf("RegisterBatch: %v", err)
	}
	job := probe.NewJob(probe.Config{
		Physical: physical,
		Coverage: library.NewProbeCoverage(opened, clock.NewFakeAtEpoch()),
		Roots:    fakeRoots{1: settings.RootFolder{ID: 1, Path: root, Online: true}},
		Tool:     &fakeTool{measured: mediatool.Measured{FormatName: "matroska", Duration: time.Second}},
		FS:       fsx.NewOS(),
		Clock:    clock.NewFakeAtEpoch(),
		Logger:   slog.New(slog.DiscardHandler),
	})
	if err := job.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	want, err := library.OSHash(fsx.NewOS(), filepath.Join(root, "big.mkv"), 70000)
	if err != nil || want == "" {
		t.Fatalf("OSHash = %q, %v", want, err)
	}
	for index, wantHash := range []string{want, ""} {
		object, err := librarydb.New(opened.Read()).GetMediaObject(t.Context(), ids[index].MediaObjectID)
		if err != nil {
			t.Fatalf("GetMediaObject: %v", err)
		}
		if object.Oshash.String != wantHash {
			t.Errorf("file %d oshash = %q, want %q", index, object.Oshash.String, wantHash)
		}
	}
}

// hashingTool also answers the Stash phash; it fails for one file name to show the pass goes on.
type hashingTool struct {
	fakeTool
	failFor string
}

func (h *hashingTool) StashPhash(_ context.Context, path string) (uint64, error) {
	if filepath.Base(path) == h.failFor {
		return 0, mediatool.ErrNoFrames
	}
	return 0xF0F0F0F0F0F0F0F0, nil
}

// hashVideos runs one sweep over a.mkv, broken.mkv (which cannot be hashed) and old.mkv, with hashing switched as given.
func hashVideos(t *testing.T, hashing func() bool) (*store.Store, []librarydb.ListHashedVideosRow, []library.RegisteredFile) {
	t.Helper()
	opened := newLibrary(t)
	physical := library.NewPhysical(opened)
	root := t.TempDir()
	for _, name := range []string{"a.mkv", "broken.mkv", "old.mkv"} {
		if err := os.WriteFile(filepath.Join(root, name), make([]byte, 100), 0o644); err != nil {
			t.Fatalf("write fixture file: %v", err)
		}
	}
	ids, err := physical.RegisterBatch(t.Context(), 1, []library.PhysicalFile{
		{RelPath: "a.mkv", SizeBytes: 100, QuickHash: "a", FirstSeenAt: time.Unix(0, 0)},
		{RelPath: "broken.mkv", SizeBytes: 100, QuickHash: "b", FirstSeenAt: time.Unix(0, 0)},
		{RelPath: "old.mkv", SizeBytes: 100, QuickHash: "c", FirstSeenAt: time.Unix(0, 0)},
	})
	if err != nil {
		t.Fatalf("RegisterBatch: %v", err)
	}
	job := probe.NewJob(probe.Config{
		Physical:          physical,
		Coverage:          library.NewProbeCoverage(opened, clock.NewFakeAtEpoch()),
		Roots:             fakeRoots{1: settings.RootFolder{ID: 1, Path: root, Online: true}},
		Tool:              &hashingTool{fakeTool: fakeTool{measured: mediatool.Measured{FormatName: "matroska", Duration: time.Second}}, failFor: "broken.mkv"},
		FS:                fsx.NewOS(),
		PerceptualHashing: hashing,
		Clock:             clock.NewFakeAtEpoch(),
		Logger:            slog.New(slog.DiscardHandler),
	})
	if err := job.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	rows, err := librarydb.New(opened.Read()).ListHashedVideos(t.Context())
	if err != nil {
		t.Fatalf("ListHashedVideos: %v", err)
	}
	return opened, rows, ids
}

func TestJob_RunStoresPerceptualHashOfVideoAndSkipsTheOneThatFails(t *testing.T) {
	opened, rows, ids := hashVideos(t, nil)
	mean := sql.NullInt64{Int64: int64(-0x0F0F0F0F0F0F0F10), Valid: true}
	second := sql.NullInt64{Int64: 1000, Valid: true}
	want := []librarydb.ListHashedVideosRow{
		{ID: ids[0].MediaObjectID, SizeBytes: 100, Phash: mean, DurationMs: second, RootFolderID: 1, RelPath: "a.mkv"},
		{ID: ids[2].MediaObjectID, SizeBytes: 100, Phash: mean, DurationMs: second, RootFolderID: 1, RelPath: "old.mkv"},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("hashed videos = %+v, want %+v", rows, want)
	}
	broken, err := librarydb.New(opened.Read()).GetMediaObject(t.Context(), ids[1].MediaObjectID)
	if err != nil || broken.Phash.Valid {
		t.Errorf("broken.mkv phash = %+v, %v; want none", broken.Phash, err)
	}
}

func TestJob_RunHashesNothingWhileHashingIsSwitchedOff(t *testing.T) {
	_, rows, _ := hashVideos(t, func() bool { return false })
	if len(rows) != 0 {
		t.Errorf("hashed videos = %+v, want none while hashing is off", rows)
	}
}

// askedTool records every path it is asked to read.
type askedTool struct {
	fakeTool
	asked []string
}

func (a *askedTool) ReadTags(ctx context.Context, paths []string) ([]mediatool.Probe, error) {
	a.asked = append(a.asked, paths...)
	return a.fakeTool.ReadTags(ctx, paths)
}

func TestJob_RunNeverAsksTheToolAboutAnEbook(t *testing.T) {
	opened := newLibrary(t)
	physical := library.NewPhysical(opened)
	root := t.TempDir()
	for _, name := range []string{"story.epub", "track.flac"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("fixture"), 0o644); err != nil {
			t.Fatalf("write fixture file: %v", err)
		}
	}
	if _, err := physical.RegisterBatch(t.Context(), 1, []library.PhysicalFile{
		{RelPath: "story.epub", SizeBytes: 7, QuickHash: "hash-1", FirstSeenAt: time.Unix(0, 0)},
		{RelPath: "track.flac", SizeBytes: 7, QuickHash: "hash-2", FirstSeenAt: time.Unix(0, 0)},
	}); err != nil {
		t.Fatalf("RegisterBatch: %v", err)
	}
	tool := &askedTool{fakeTool: fakeTool{measured: mediatool.Measured{FormatName: "flac", AudioCodec: "flac", Duration: time.Second}}}
	job := probe.NewJob(probe.Config{
		Physical: physical, Coverage: library.NewProbeCoverage(opened, clock.NewFakeAtEpoch()),
		Roots: fakeRoots{1: settings.RootFolder{ID: 1, Path: root, Online: true}}, Tool: tool,
		Clock: clock.NewFakeAtEpoch(), Logger: slog.New(slog.DiscardHandler),
	})
	if err := job.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(tool.asked) != 1 || filepath.Base(tool.asked[0]) != "track.flac" {
		t.Errorf("tool was asked about %v, want only track.flac", tool.asked)
	}
}

// previewingTool also makes the pictures; it hands back a fixed one per file.
type previewingTool struct{ hashingTool }

func (p *previewingTool) HashAndPreview(_ context.Context, path string, previews bool) (mediatool.VideoHash, mediatool.Preview, error) {
	if filepath.Base(path) == p.failFor {
		return mediatool.VideoHash{}, mediatool.Preview{}, mediatool.ErrNoFrames
	}
	if !previews {
		return mediatool.VideoHash{}, mediatool.Preview{}, nil
	}
	return mediatool.VideoHash{}, mediatool.Preview{Frame: []byte("frame:" + filepath.Base(path)), Sheet: []byte("sheet:" + filepath.Base(path))}, nil
}

// With previews on, one read per video gives the hash and both pictures, written under the previews folder and recorded;
// a video that cannot be read gets neither, and turning previews on hashes even with the hashing switch off.
func TestJob_RunKeepsPreviewPicturesBesideTheHashWhenPreviewsAreOn(t *testing.T) {
	opened := newLibrary(t)
	physical := library.NewPhysical(opened)
	root, previews := t.TempDir(), t.TempDir()
	for _, name := range []string{"a.mkv", "broken.mkv"} {
		if err := os.WriteFile(filepath.Join(root, name), make([]byte, 100), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ids, err := physical.RegisterBatch(t.Context(), 1, []library.PhysicalFile{
		{RelPath: "a.mkv", SizeBytes: 100, QuickHash: "a", FirstSeenAt: time.Unix(0, 0)},
		{RelPath: "broken.mkv", SizeBytes: 100, QuickHash: "b", FirstSeenAt: time.Unix(0, 0)},
	})
	if err != nil {
		t.Fatal(err)
	}
	job := probe.NewJob(probe.Config{
		Physical:          physical,
		Coverage:          library.NewProbeCoverage(opened, clock.NewFakeAtEpoch()),
		Roots:             fakeRoots{1: settings.RootFolder{ID: 1, Path: root, Online: true}},
		Tool:              &previewingTool{hashingTool{fakeTool: fakeTool{measured: mediatool.Measured{FormatName: "matroska", Duration: time.Second}}, failFor: "broken.mkv"}},
		FS:                fsx.NewOS(),
		PerceptualHashing: func() bool { return false },
		VideoPreviews:     func() bool { return true },
		PreviewsDir:       previews,
		Clock:             clock.NewFakeAtEpoch(),
		Logger:            slog.New(slog.DiscardHandler),
	})
	if err := job.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	for kind, want := range map[string]string{previewstore.Frame: "frame:a.mkv", previewstore.Sheet: "sheet:a.mkv"} {
		got, err := os.ReadFile(previewstore.Path(previews, ids[0].MediaObjectID, kind, ".webp"))
		if err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want %q", kind, got, err, want)
		}
	}
	if _, err := os.Stat(previewstore.Path(previews, ids[1].MediaObjectID, previewstore.Frame, ".webp")); !os.IsNotExist(err) {
		t.Errorf("the video that could not be read has a preview: %v", err)
	}
	var recorded int
	err = opened.Read().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM video_preview WHERE media_object_id = ? AND has_frame = 1 AND has_sheet = 1 AND algorithm_version = ?`,
		ids[0].MediaObjectID, library.PreviewVersion).Scan(&recorded)
	if err != nil || recorded != 1 {
		t.Errorf("recorded previews of a.mkv = %d, %v; want 1", recorded, err)
	}
	rows, err := librarydb.New(opened.Read()).ListHashedVideos(t.Context())
	if err != nil || len(rows) != 1 {
		t.Errorf("hashed videos = %d, %v; want a.mkv hashed though hashing was off", len(rows), err)
	}
}

// The on-demand sweep hashes whatever the settings say, and makes the pictures only in previews mode.
func TestJob_ForcedPicturesAreMadeWhateverTheSettingsSay(t *testing.T) {
	for _, mode := range []probe.PicturesMode{probe.PicturesHashesOnly, probe.PicturesWithPreviews} {
		t.Run(string(mode), func(t *testing.T) {
			opened := newLibrary(t)
			physical := library.NewPhysical(opened)
			root, previews := t.TempDir(), t.TempDir()
			if err := os.WriteFile(filepath.Join(root, "a.mkv"), make([]byte, 100), 0o644); err != nil {
				t.Fatal(err)
			}
			ids, err := physical.RegisterBatch(t.Context(), 1, []library.PhysicalFile{{RelPath: "a.mkv", SizeBytes: 100, QuickHash: "a", FirstSeenAt: time.Unix(0, 0)}})
			if err != nil {
				t.Fatal(err)
			}
			job := probe.NewJob(probe.Config{
				Physical: physical, Coverage: library.NewProbeCoverage(opened, clock.NewFakeAtEpoch()),
				Roots:             fakeRoots{1: settings.RootFolder{ID: 1, Path: root, Online: true}},
				Tool:              &previewingTool{hashingTool{fakeTool: fakeTool{measured: mediatool.Measured{FormatName: "matroska", Duration: time.Second}}}},
				FS:                fsx.NewOS(),
				PerceptualHashing: func() bool { return false },
				VideoPreviews:     func() bool { return false },
				PreviewsDir:       previews,
				Clock:             clock.NewFakeAtEpoch(),
				Logger:            slog.New(slog.DiscardHandler),
			})
			if err := job.Force(mode); err != nil {
				t.Fatal(err)
			}
			if err := job.Run(t.Context(), jobs.Job{}); err != nil {
				t.Fatalf("Run: %v", err)
			}
			rows, err := librarydb.New(opened.Read()).ListHashedVideos(t.Context())
			if err != nil || len(rows) != 1 {
				t.Errorf("hashed videos = %d, %v; want 1", len(rows), err)
			}
			_, statErr := os.Stat(previewstore.Path(previews, ids[0].MediaObjectID, previewstore.Frame, ".webp"))
			if made := statErr == nil; made != (mode == probe.PicturesWithPreviews) {
				t.Errorf("frame made = %v in mode %s", made, mode)
			}
		})
	}
}

// A job still queued under the old pictures type does not run a second copy of the sweep: it asks the one sweep to
// make the pictures, and that is all.
func TestPicturesJob_HandsOverToTheOneSweepInsteadOfRunningIt(t *testing.T) {
	directory := t.TempDir()
	if err := os.MkdirAll(filepath.Join(directory, "backups"), 0o755); err != nil {
		t.Fatal(err)
	}
	fake := clock.NewFakeAtEpoch()
	jobsStore, err := storetest.Open(t, fake, store.Config{Name: "jobs", Path: filepath.Join(directory, "jobs.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = jobsStore.Close() })
	owner, err := migrations.Jobs()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(t.Context(), jobsStore, filepath.Join(directory, "backups"), owner); err != nil {
		t.Fatal(err)
	}
	registry := jobs.NewRegistry()
	registry.MustRegister(probe.Definition)
	queue := jobs.NewQueue(jobsStore, fake, registry, jobs.NoJitter)

	opened := newLibrary(t)
	job := probe.NewJob(probe.Config{
		Physical: library.NewPhysical(opened), Coverage: library.NewProbeCoverage(opened, fake),
		Roots: fakeRoots{}, Tool: &fakeTool{}, PreviewsDir: t.TempDir(), Clock: fake, Logger: slog.New(slog.DiscardHandler),
	})
	handover := probe.NewPicturesJob(job, queue)
	if err := handover.Run(t.Context(), jobs.Job{Payload: []byte(`{"mode":"previews"}`)}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if err := handover.Run(t.Context(), jobs.Job{Payload: []byte(`{"mode":"hashes"}`)}); err != nil {
		t.Fatalf("second Run: %v", err)
	}
	page, err := queue.ListPage(t.Context(), jobs.Visibility{System: true}, "", paginate.Cursor{}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].Type != probe.JobType {
		t.Fatalf("queued %+v, want exactly one probe sweep, however often the old type is handed over", page.Items)
	}
}

// failingTool cannot read any file whose path ends in a name it is told to fail on, and counts every path it is asked for.
type failingTool struct {
	fakeTool
	failOn string
	asked  map[string]int
}

func (f *failingTool) ReadTags(ctx context.Context, paths []string) ([]mediatool.Probe, error) {
	probes, err := f.fakeTool.ReadTags(ctx, paths)
	for index, p := range paths {
		f.asked[filepath.Base(p)]++
		if filepath.Base(p) == f.failOn {
			probes[index].Err = errors.New("moov atom not found")
			probes[index].Raw = "{ \"streams\": [] }"
		}
	}
	return probes, err
}

func TestJob_AFileFfprobeCannotReadIsLeftAloneUntilItsWaitIsOverOrItChanges(t *testing.T) {
	opened := newLibrary(t)
	physical := library.NewPhysical(opened)
	root := t.TempDir()
	for _, name := range []string{"good.flac", "bad.flac"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("faked"), 0o644); err != nil {
			t.Fatalf("write fixture file: %v", err)
		}
	}
	ids, err := physical.RegisterBatch(t.Context(), 1, []library.PhysicalFile{
		{RelPath: "bad.flac", SizeBytes: 5, QuickHash: "bad", FirstSeenAt: time.Unix(0, 0)},
		{RelPath: "good.flac", SizeBytes: 5, QuickHash: "good", FirstSeenAt: time.Unix(0, 0)},
	})
	if err != nil {
		t.Fatalf("RegisterBatch: %v", err)
	}
	fake := clock.NewFakeAtEpoch()
	tool := &failingTool{fakeTool: fakeTool{measured: mediatool.Measured{FormatName: "flac", AudioCodec: "flac"}}, failOn: "bad.flac", asked: map[string]int{}}
	job := probe.NewJob(probe.Config{
		Physical: physical, Coverage: library.NewProbeCoverage(opened, fake),
		Roots: fakeRoots{1: settings.RootFolder{ID: 1, Path: root, Online: true}},
		Tool:  tool, Clock: fake, Logger: slog.New(slog.DiscardHandler),
	})
	run := func(stage string) {
		t.Helper()
		if err := job.Run(t.Context(), jobs.Job{}); err != nil {
			t.Fatalf("%s: Run: %v", stage, err)
		}
	}

	run("first")
	run("second")
	if tool.asked["bad.flac"] != 1 || tool.asked["good.flac"] != 1 {
		t.Fatalf("asked %v, want each file once: the failure is remembered, the success measured", tool.asked)
	}
	if failures, err := physical.CountProbeFailures(t.Context()); err != nil || failures != 1 {
		t.Fatalf("CountProbeFailures = %d, %v; want 1", failures, err)
	}

	if raw, err := physical.ProbeFailureRaw(t.Context(), ids[0].MediaObjectID); err != nil || raw != `{ "streams": [] }` {
		t.Fatalf("ProbeFailureRaw = %q, %v; want what ffprobe printed", raw, err)
	}

	err = opened.Write(t.Context(), store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		_, execErr := tx.ExecContext(ctx, `UPDATE media_object SET size_bytes = 6 WHERE id = ?`, ids[0].MediaObjectID)
		return execErr
	})
	if err != nil {
		t.Fatalf("change the size: %v", err)
	}
	run("after a size change")
	if tool.asked["bad.flac"] != 2 {
		t.Fatalf("asked %v, want a file whose size changed asked again at once", tool.asked)
	}

	fake.Advance(3 * 24 * time.Hour)
	run("after the wait")
	if tool.asked["bad.flac"] != 3 {
		t.Fatalf("asked %v, want a file asked again once its wait is over", tool.asked)
	}

	tool.failOn = ""
	fake.Advance(30 * 24 * time.Hour)
	run("healed")
	if failures, err := physical.CountProbeFailures(t.Context()); err != nil || failures != 0 {
		t.Fatalf("CountProbeFailures after a good probe = %d, %v; want 0", failures, err)
	}
}

func TestProbeRetryAfter_DoublesFromADayUpToThirtyDays(t *testing.T) {
	var got []time.Duration
	for attempts := int64(1); attempts <= 7; attempts++ {
		got = append(got, library.ProbeRetryAfter(attempts))
	}
	day := 24 * time.Hour
	want := []time.Duration{day, 2 * day, 4 * day, 8 * day, 16 * day, 30 * day, 30 * day}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("waits = %v, want %v", got, want)
	}
}

// fingerprintingTool also answers the raw audio fingerprint; it fails for one file name to show the pass goes on.
type fingerprintingTool struct {
	fakeTool
	failFor string
}

func (f *fingerprintingTool) AudioFingerprint(_ context.Context, path string) (mediatool.AudioFingerprint, error) {
	if filepath.Base(path) == f.failFor {
		return mediatool.AudioFingerprint{}, errors.New("fpcalc returned none")
	}
	return mediatool.AudioFingerprint{Values: []uint32{7, 8, 9}}, nil
}

func TestJob_RunFingerprintsAudioOnceAndRemembersAFileItCannotRead(t *testing.T) {
	opened := newLibrary(t)
	physical := library.NewPhysical(opened)
	root := t.TempDir()
	var files []library.PhysicalFile
	for _, name := range []string{"good.flac", "broken.flac"} {
		if err := os.WriteFile(filepath.Join(root, name), make([]byte, 100), 0o644); err != nil {
			t.Fatal(err)
		}
		files = append(files, library.PhysicalFile{RelPath: name, SizeBytes: 100, QuickHash: name, FirstSeenAt: time.Unix(0, 0)})
	}
	ids, err := physical.RegisterBatch(t.Context(), 1, files)
	if err != nil {
		t.Fatal(err)
	}
	tool := &fingerprintingTool{fakeTool: fakeTool{measured: mediatool.Measured{FormatName: "flac", Duration: time.Second}}, failFor: "broken.flac"}
	job := probe.NewJob(probe.Config{
		Physical: physical, Coverage: library.NewProbeCoverage(opened, clock.NewFakeAtEpoch()),
		Roots: fakeRoots{1: settings.RootFolder{ID: 1, Path: root, Online: true}}, Tool: tool, FS: fsx.NewOS(),
		Clock: clock.NewFakeAtEpoch(), Logger: slog.New(slog.DiscardHandler),
	})
	if err := job.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	good, err := librarydb.New(opened.Read()).GetMediaObject(t.Context(), ids[0].MediaObjectID)
	if err != nil {
		t.Fatal(err)
	}
	var stored []byte
	if err := opened.Read().QueryRowContext(t.Context(), "SELECT audio_fp FROM media_object_fingerprint WHERE media_object_id = ?", good.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if got := library.DecodeFingerprint(stored); !slices.Equal(got, []uint32{7, 8, 9}) || good.AudioFpPrefix.Int64 != 7 {
		t.Errorf("good fingerprint = %v prefix %d, want [7 8 9] prefix 7", got, good.AudioFpPrefix.Int64)
	}
	again, err := physical.ListAudioWithoutFingerprint(t.Context(), 0, 10)
	if err != nil || len(again) != 0 {
		t.Errorf("files still to fingerprint = %+v, %v; want none: the unreadable one is remembered as having none", again, err)
	}
}

// concurrentHasher answers every video and records how many hashes ran at the same moment and how often each file was read.
type concurrentHasher struct {
	fakeTool
	mu      sync.Mutex
	running int
	peak    int
	reads   map[string]int
}

func (h *concurrentHasher) StashPhash(_ context.Context, path string) (uint64, error) {
	h.mu.Lock()
	h.running++
	h.peak = max(h.peak, h.running)
	h.reads[filepath.Base(path)]++
	h.mu.Unlock()
	time.Sleep(20 * time.Millisecond)
	h.mu.Lock()
	h.running--
	h.mu.Unlock()
	return 1, nil
}

func TestJob_RunHashesSeveralVideosAtOnceUpToTheSetLimitAndEachOnce(t *testing.T) {
	for _, test := range []struct {
		workers  int
		wantPeak int
	}{{1, 1}, {4, 4}} {
		opened := newLibrary(t)
		physical := library.NewPhysical(opened)
		root := t.TempDir()
		var files []library.PhysicalFile
		for index := range 12 {
			name := fmt.Sprintf("v%02d.mkv", index)
			if err := os.WriteFile(filepath.Join(root, name), make([]byte, 100), 0o644); err != nil {
				t.Fatal(err)
			}
			files = append(files, library.PhysicalFile{RelPath: name, SizeBytes: 100, QuickHash: name, FirstSeenAt: time.Unix(0, 0)})
		}
		if _, err := physical.RegisterBatch(t.Context(), 1, files); err != nil {
			t.Fatal(err)
		}
		tool := &concurrentHasher{fakeTool: fakeTool{measured: mediatool.Measured{FormatName: "matroska", Duration: time.Second}}, reads: map[string]int{}}
		job := probe.NewJob(probe.Config{
			Physical: physical, Coverage: library.NewProbeCoverage(opened, clock.NewFakeAtEpoch()),
			Roots: fakeRoots{1: settings.RootFolder{ID: 1, Path: root, Online: true}}, Tool: tool, FS: fsx.NewOS(),
			PerceptualHashing: func() bool { return true }, ParallelFiles: func() int { return test.workers },
			Clock: clock.NewFakeAtEpoch(), Logger: slog.New(slog.DiscardHandler),
		})
		if err := job.Run(t.Context(), jobs.Job{}); err != nil {
			t.Fatalf("Run: %v", err)
		}
		if len(tool.reads) != 12 {
			t.Errorf("workers %d: %d files hashed, want 12", test.workers, len(tool.reads))
		}
		for name, count := range tool.reads {
			if count != 1 {
				t.Errorf("workers %d: %s hashed %d times, want once", test.workers, name, count)
			}
		}
		if tool.peak != test.wantPeak {
			t.Errorf("workers %d: %d files at once, want %d", test.workers, tool.peak, test.wantPeak)
		}
	}
}

// stashPhasher answers Stash's phash of every video but one, and counts the reads of each.
type stashPhasher struct {
	fakeTool
	failFor string
	reads   map[string]int
}

func (s *stashPhasher) StashPhash(_ context.Context, path string) (uint64, error) {
	s.reads[filepath.Base(path)]++
	if filepath.Base(path) == s.failFor {
		return 0, mediatool.ErrNoDuration
	}
	return 0xabc, nil
}

// Each video is read for its phash once, an unreadable one too; its library is told of the waiting ones of a root that recognises by it.
func TestJob_RunTakesTheStashPhashOfEachWaitingVideoOnce(t *testing.T) {
	opened := newLibrary(t)
	physical := library.NewPhysical(opened)
	directory := t.TempDir()
	for root, names := range map[int64][]string{1: {"good.mp4", "broken.mp4"}, 2: {"elsewhere.mp4"}} {
		var files []library.PhysicalFile
		for _, name := range names {
			if err := os.WriteFile(filepath.Join(directory, name), make([]byte, 100), 0o644); err != nil {
				t.Fatal(err)
			}
			files = append(files, library.PhysicalFile{RelPath: name, SizeBytes: 100, QuickHash: name, FirstSeenAt: time.Unix(0, 0)})
		}
		registered, err := physical.RegisterBatch(t.Context(), root, files)
		if err != nil {
			t.Fatal(err)
		}
		for index, file := range registered {
			entry := library.QueueEntry{MediaObjectID: file.MediaObjectID, RootFolderID: root, RelPath: names[index], At: 1}
			if err := library.NewUnidentified(opened).Record(t.Context(), []library.QueueEntry{entry}); err != nil {
				t.Fatal(err)
			}
		}
	}
	tool := &stashPhasher{fakeTool: fakeTool{measured: mediatool.Measured{FormatName: "mov,mp4", Duration: time.Second}}, failFor: "broken.mp4", reads: map[string]int{}}
	told := 0
	job := probe.NewJob(probe.Config{
		Physical: physical, Coverage: library.NewProbeCoverage(opened, clock.NewFakeAtEpoch()),
		Roots: fakeRoots{1: {ID: 1, Path: directory, Online: true}, 2: {ID: 2, Path: directory, Online: true}}, Tool: tool, FS: fsx.NewOS(),
		Clock: clock.NewFakeAtEpoch(), Logger: slog.New(slog.DiscardHandler),
		StashPhashRoots: func() []int64 { return []int64{1} },
		StashPhashed:    func(context.Context) { told++ },
	})
	for range 2 {
		if err := job.Run(t.Context(), jobs.Job{}); err != nil {
			t.Fatalf("Run: %v", err)
		}
	}
	if want := map[string]int{"good.mp4": 1, "broken.mp4": 1, "elsewhere.mp4": 1}; !reflect.DeepEqual(tool.reads, want) || told != 1 {
		t.Errorf("reads = %v, told %d times; want %v and told once", tool.reads, told, want)
	}
	phashes, err := physical.StashPhashesAt(t.Context(), 1, []string{"good.mp4", "broken.mp4"})
	if err != nil || !reflect.DeepEqual(phashes, map[string]uint64{"good.mp4": 0xabc}) {
		t.Errorf("phashes = %v, %v; want the good file's", phashes, err)
	}
}

// A video that is not on disk (its root is unmounted, or the file moved) is not recorded as unreadable: it is hashed when it is back.
func TestJob_RunLeavesAMissingVideoUnattempted(t *testing.T) {
	opened := newLibrary(t)
	physical := library.NewPhysical(opened)
	if _, err := physical.RegisterBatch(t.Context(), 1, []library.PhysicalFile{{RelPath: "gone.mkv", SizeBytes: 100, QuickHash: "g", FirstSeenAt: time.Unix(0, 0)}}); err != nil {
		t.Fatal(err)
	}
	job := probe.NewJob(probe.Config{
		Physical: physical, Coverage: library.NewProbeCoverage(opened, clock.NewFakeAtEpoch()),
		Roots: fakeRoots{1: settings.RootFolder{ID: 1, Path: t.TempDir(), Online: true}},
		Tool:  &hashingTool{fakeTool: fakeTool{measured: mediatool.Measured{FormatName: "matroska", Duration: time.Second}}}, FS: fsx.NewOS(),
		Clock: clock.NewFakeAtEpoch(), Logger: slog.New(slog.DiscardHandler),
	})
	if err := job.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	files, err := physical.ListVideoWithoutHashOrPreview(t.Context(), 0, 10, false)
	if err != nil || len(files) != 1 {
		t.Errorf("videos still to hash = %+v, %v; want gone.mkv", files, err)
	}
}

// The backlog of existing videos is hashed only while nothing else uses their disk; a video imported within the hour is
// hashed at once.
func TestJob_RunHashesTheBacklogOnlyWhileTheDiskIsQuietAndANewImportAtOnce(t *testing.T) {
	opened := newLibrary(t)
	physical := library.NewPhysical(opened)
	directory := t.TempDir()
	fake := clock.NewFakeAtEpoch()
	fake.Advance(10 * time.Hour)
	var files []library.PhysicalFile
	for name, seen := range map[string]time.Time{"old.mp4": time.Unix(0, 0), "new.mp4": fake.Now().Add(-time.Minute)} {
		if err := os.WriteFile(filepath.Join(directory, name), make([]byte, 100), 0o644); err != nil {
			t.Fatal(err)
		}
		files = append(files, library.PhysicalFile{RelPath: name, SizeBytes: 100, QuickHash: name, FirstSeenAt: seen})
	}
	if _, err := physical.RegisterBatch(t.Context(), 1, files); err != nil {
		t.Fatal(err)
	}
	tool := &stashPhasher{fakeTool: fakeTool{measured: mediatool.Measured{FormatName: "mov,mp4", Duration: time.Second}}, reads: map[string]int{}}
	quiet := false
	job := probe.NewJob(probe.Config{
		Physical: physical, Coverage: library.NewProbeCoverage(opened, fake),
		Roots: fakeRoots{1: {ID: 1, Path: directory, Online: true}}, Tool: tool, FS: fsx.NewOS(),
		Clock: fake, Logger: slog.New(slog.DiscardHandler),
		DiskQuiet: func(int64) bool { return quiet },
	})
	run := func() {
		t.Helper()
		if err := job.Run(t.Context(), jobs.Job{}); err != nil {
			t.Fatalf("Run: %v", err)
		}
	}
	run()
	if want := map[string]int{"new.mp4": 1}; !reflect.DeepEqual(tool.reads, want) {
		t.Errorf("reads on a busy disk = %v, want only the new import %v", tool.reads, want)
	}
	quiet = true
	run()
	if want := map[string]int{"new.mp4": 1, "old.mp4": 1}; !reflect.DeepEqual(tool.reads, want) {
		t.Errorf("reads on a quiet disk = %v, want the backlog hashed too %v", tool.reads, want)
	}
}

// refusingTool is fakeTool that cannot read any file, and what fpcalc would answer.
type refusingTool struct {
	fakeTool
	fingerprinted int
}

func (r *refusingTool) ReadTags(_ context.Context, paths []string) ([]mediatool.Probe, error) {
	probes := make([]mediatool.Probe, len(paths))
	for index, p := range paths {
		probes[index] = mediatool.Probe{Path: p, Err: errors.New("no such file")}
	}
	return probes, nil
}

func (r *refusingTool) AudioFingerprint(context.Context, string) (mediatool.AudioFingerprint, error) {
	r.fingerprinted++
	return mediatool.AudioFingerprint{}, errors.New("no such file")
}

// A disk that is away says nothing about its files: none is remembered as unreadable or as having no fingerprint.
func TestJob_AFileOutOfReachIsNotRememberedAsBroken(t *testing.T) {
	opened := newLibrary(t)
	physical := library.NewPhysical(opened)
	if _, err := physical.RegisterBatch(t.Context(), 1, []library.PhysicalFile{{RelPath: "a.flac", SizeBytes: 5, QuickHash: "a", FirstSeenAt: time.Unix(0, 0)}}); err != nil {
		t.Fatal(err)
	}
	tool := &refusingTool{}
	job := probe.NewJob(probe.Config{
		Physical: physical, Coverage: library.NewProbeCoverage(opened, clock.NewFakeAtEpoch()),
		Roots: fakeRoots{1: settings.RootFolder{ID: 1, Path: t.TempDir(), Online: true}},
		Tool:  tool, FS: fsx.NewOS(), Clock: clock.NewFakeAtEpoch(), Logger: slog.New(slog.DiscardHandler),
	})
	if err := job.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if files, err := physical.ListUnmeasured(t.Context(), 0, 100, 0); err != nil || len(files) != 1 {
		t.Errorf("unmeasured = %v, %v; want the file asked about again at once", files, err)
	}
	if tool.fingerprinted != 0 {
		t.Errorf("fpcalc was asked %d times about a file that is not there", tool.fingerprinted)
	}
}

// askingTool asks for previews while the sweep already makes hashes, as a person pressing the button meanwhile does.
type askingTool struct {
	previewingTool
	ask func()
}

func (a *askingTool) StashPhash(ctx context.Context, path string) (uint64, error) {
	a.ask()
	return a.previewingTool.StashPhash(ctx, path)
}

func TestJob_PicturesAskedForWhileItRunsAreMadeToo(t *testing.T) {
	opened := newLibrary(t)
	physical := library.NewPhysical(opened)
	root, previews := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.mkv"), make([]byte, 100), 0o644); err != nil {
		t.Fatal(err)
	}
	ids, err := physical.RegisterBatch(t.Context(), 1, []library.PhysicalFile{{RelPath: "a.mkv", SizeBytes: 100, QuickHash: "a", FirstSeenAt: time.Unix(0, 0)}})
	if err != nil {
		t.Fatal(err)
	}
	tool := &askingTool{previewingTool: previewingTool{hashingTool{fakeTool: fakeTool{measured: mediatool.Measured{FormatName: "matroska", Duration: time.Second}}}}}
	job := probe.NewJob(probe.Config{
		Physical: physical, Coverage: library.NewProbeCoverage(opened, clock.NewFakeAtEpoch()),
		Roots: fakeRoots{1: settings.RootFolder{ID: 1, Path: root, Online: true}},
		Tool:  tool, FS: fsx.NewOS(), VideoPreviews: func() bool { return false }, PreviewsDir: previews,
		Clock: clock.NewFakeAtEpoch(), Logger: slog.New(slog.DiscardHandler),
	})
	tool.ask = func() {
		if err := job.Force(probe.PicturesWithPreviews); err != nil {
			t.Error(err)
		}
	}
	if err := job.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if _, err := os.Stat(previewstore.Path(previews, ids[0].MediaObjectID, previewstore.Frame, ".webp")); err != nil {
		t.Errorf("the pictures asked for during the sweep were not made: %v", err)
	}
}
