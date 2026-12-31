package scan_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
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
	"github.com/makearr/Solarr/internal/platform/iogate"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/scanning/scan"
	"github.com/makearr/Solarr/migrations"
)

// fakeRoots stands in for settings.db, which is policy the scan asks about rather
// than reads (ADR-25).
type fakeRoots map[int64]settings.RootFolder

func (f fakeRoots) RootFolder(id int64) (settings.RootFolder, bool) {
	root, found := f[id]
	return root, found
}

// fakeTool answers every path with the same tags unless told to fail.
type fakeTool struct {
	mu        sync.Mutex
	tags      mediatool.Tags
	failPath  string
	batchErr  error
	batchSize []int
}

func (f *fakeTool) Available(context.Context) error { return nil }

func (f *fakeTool) ReadTags(_ context.Context, paths []string) ([]mediatool.Probe, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.batchErr != nil {
		return nil, f.batchErr
	}
	f.batchSize = append(f.batchSize, len(paths))
	probes := make([]mediatool.Probe, len(paths))
	for index, p := range paths {
		probes[index] = mediatool.Probe{Path: p, Tags: f.tags}
		if f.failPath != "" && p == f.failPath {
			probes[index] = mediatool.Probe{Path: p, Err: errors.New("moov atom not found")}
		}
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

// recorder is the Consumer under test's stand-in for library.db.
// The scan observes several directories at once, so it is safe for concurrent use.
type recorder struct {
	mu              sync.Mutex
	seen            []scan.Observed
	seenCategoryIDs []int64
	batches         int
	// failDirectory's batch fails with failure; every other batch commits.
	failDirectory string
	failure       error
}

func (r *recorder) Observe(_ context.Context, _ settings.RootFolder, categoryID int64, batch []scan.Observed) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failure != nil && len(batch) > 0 && path.Dir(batch[0].File.RelPath) == r.failDirectory {
		return r.failure
	}
	r.batches++
	r.seen = append(r.seen, batch...)
	r.seenCategoryIDs = append(r.seenCategoryIDs, categoryID)
	return nil
}

// paths is every path seen, sorted: batches arrive in whatever order they finish.
func (r *recorder) paths() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	found := make([]string, len(r.seen))
	for index, observed := range r.seen {
		found[index] = observed.File.RelPath
	}
	slices.Sort(found)
	return found
}

// jobFixture is a real library store, a real filesystem under a temporary directory,
// and fakes for everything the scan only asks questions of.
type jobFixture struct {
	root string
	// The walked filesystem is fsx.Mem, on the *same* fake clock as the sweep.
	// The sweep compares that clock against filesystem mtimes, so a fake clock
	// over the real filesystem makes every directory look newer than every
	// watermark. library.db is a real store; only the walk is in memory.
	fsys     *fsx.Mem
	store    *store.Store
	clock    *clock.Fake
	tool     *fakeTool
	recorder *recorder
	roots    fakeRoots
}

func newJobFixture(t *testing.T, files ...string) *jobFixture {
	t.Helper()
	directory := t.TempDir()
	backups := filepath.Join(directory, "backups")
	if err := os.MkdirAll(backups, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", backups, err)
	}

	const mediaRoot = "/media/music"
	fake := clock.NewFakeAtEpoch()
	memory := fsx.NewMem(fake)
	if err := memory.MkdirAll(mediaRoot, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", mediaRoot, err)
	}
	opened, err := storetest.Open(t, fake, store.Config{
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
	if err := store.Migrate(t.Context(), opened, backups, owner); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	fixture := &jobFixture{
		root: mediaRoot, fsys: memory, store: opened, clock: fake,
		tool:     &fakeTool{tags: mediatool.Tags{"artist": "Vessa Lund"}},
		recorder: &recorder{},
		roots:    fakeRoots{1: {ID: 1, Path: mediaRoot, Label: "music", Online: true}},
	}
	for _, file := range files {
		fixture.write(t, file)
	}
	return fixture
}

// write creates a file and every directory above it, advancing the clock first so
// each change lands at a distinct time, as a real filesystem does.
func (f *jobFixture) write(t *testing.T, relPath string) {
	t.Helper()
	f.clock.Advance(time.Second)
	full := path.Join(f.root, relPath)
	if err := f.fsys.MkdirAll(path.Dir(full), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", path.Dir(full), err)
	}
	file, err := f.fsys.Create(full)
	if err != nil {
		t.Fatalf("Create(%q): %v", full, err)
	}
	if _, err := file.Write([]byte(relPath)); err != nil {
		t.Fatalf("Write(%q): %v", full, err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("Close(%q): %v", full, err)
	}
}

func (f *jobFixture) job(t *testing.T, include func(string) bool) *scan.Job {
	t.Helper()
	return scan.NewJob(scan.Config{
		FS: f.fsys, Scans: library.NewScans(f.store), Roots: f.roots,
		Tool: f.tool, Sweeps: scan.Always{Consumer: f.recorder, Include: include}, Physical: library.NewPhysical(f.store),
		Clock: f.clock, Logger: slog.New(slog.DiscardHandler),
	})
}

// stalePath inserts a library_path row directly, bypassing the sweep entirely, so a
// test can plant something for the mark-missing pass to find without it ever being a
// file the walk would see. lastSeenAt is Unix seconds.
func (f *jobFixture) stalePath(t *testing.T, relPath string, lastSeenAt int64) int64 {
	t.Helper()
	var id int64
	err := f.store.Write(t.Context(), store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(f.store.Read()).WithTx(tx)
		objectID, err := queries.CreateMediaObject(ctx, librarydb.CreateMediaObjectParams{
			SizeBytes: 1, QuickHash: relPath, FirstSeenAt: lastSeenAt,
		})
		if err != nil {
			return err
		}
		id, err = queries.AddLibraryPath(ctx, librarydb.AddLibraryPathParams{
			MediaObjectID: objectID, RootFolderID: 1, RelPath: relPath,
			LinkKind: "primary", IsPrimary: 1, CreatedAt: lastSeenAt, LastSeenAt: lastSeenAt,
		})
		return err
	})
	if err != nil {
		t.Fatalf("stalePath(%q): %v", relPath, err)
	}
	return id
}

// missingSince reads back whether one library_path is currently marked missing.
func (f *jobFixture) missingSince(t *testing.T, pathID int64) sql.NullInt64 {
	t.Helper()
	var missing sql.NullInt64
	if err := f.store.Read().QueryRowContext(t.Context(), "SELECT missing_since FROM library_path WHERE id = ?", pathID).Scan(&missing); err != nil {
		t.Fatalf("path %d: %v", pathID, err)
	}
	return missing
}

func (f *jobFixture) run(t *testing.T, handler *scan.Job, payload scan.Payload) error {
	t.Helper()
	// A sweep happens after the writes it is looking for, never in the same instant.
	f.clock.Advance(time.Second)
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	return handler.Run(t.Context(), jobs.Job{Type: scan.JobType, Payload: encoded})
}

func (f *jobFixture) progress(t *testing.T) library.ScanProgress {
	t.Helper()
	progress, err := library.NewScans(f.store).Progress(t.Context(), 1)
	if err != nil {
		t.Fatalf("Progress: %v", err)
	}
	return progress
}

func TestJob_SweepsProbesAndRecordsTheWatermark(t *testing.T) {
	fixture := newJobFixture(t,
		"Vessa Lund/Quiet Harbour/01.flac",
		"Vessa Lund/Quiet Harbour/02.flac",
		"Bokuf Lipad/Rupe of Fofu/01.flac",
	)
	handler := fixture.job(t, scan.IsAudio)

	if err := fixture.run(t, handler, scan.Payload{RootFolderID: 1, Full: true}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if len(fixture.recorder.seen) != 3 {
		t.Errorf("consumer saw %v, want three files", fixture.recorder.paths())
	}
	// Every file was probed, and the probe travelled with the file it belongs to.
	for _, observed := range fixture.recorder.seen {
		if observed.Probe.Err != nil {
			t.Errorf("%s carried a probe error: %v", observed.File.RelPath, observed.Probe.Err)
		}
		if observed.Probe.Tags["artist"] != "Vessa Lund" {
			t.Errorf("%s carried no tags", observed.File.RelPath)
		}
		if !strings.HasSuffix(observed.Probe.Path, observed.File.RelPath) {
			t.Errorf("probe %q does not belong to %q", observed.Probe.Path, observed.File.RelPath)
		}
	}

	progress := fixture.progress(t)
	if progress.SweptThrough.IsZero() || progress.Running() {
		t.Errorf("progress = %+v, want a completed sweep", progress)
	}
	if progress.FilesFound != 3 {
		t.Errorf("FilesFound = %d, want 3", progress.FilesFound)
	}
}

// A finished sweep says so, so the library's counts catch up without waiting for their daily task.
func TestJob_TellsOnSweptAfterASweep(t *testing.T) {
	fixture := newJobFixture(t, "Vessa Lund/Quiet Harbour/01.flac")
	told := 0
	handler := scan.NewJob(scan.Config{
		FS: fixture.fsys, Scans: library.NewScans(fixture.store), Roots: fixture.roots,
		Tool: fixture.tool, Physical: library.NewPhysical(fixture.store),
		Sweeps: scan.Always{Consumer: fixture.recorder, Include: scan.IsAudio, OnSwept: func(context.Context) { told++ }},
		Clock:  fixture.clock, Logger: slog.New(slog.DiscardHandler),
	})

	if err := fixture.run(t, handler, scan.Payload{RootFolderID: 1, Full: true}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if told != 1 {
		t.Errorf("OnSwept called %d times, want 1", told)
	}

	// Single directories say so too, or a watched folder's new album waits for the periodic runs.
	directories := []string{"Vessa Lund/Quiet Harbour"}
	if err := fixture.run(t, handler, scan.Payload{RootFolderID: 1, Directories: directories}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if told != 2 {
		t.Errorf("OnSwept called %d times after a rescan of one directory, want 2", told)
	}
	// Except when a refresh asked for the rescan: telling it would start that refresh again.
	if err := fixture.run(t, handler, scan.Payload{RootFolderID: 1, Directories: directories, Realign: true}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if told != 2 {
		t.Errorf("OnSwept called %d times after a realigning rescan, want still 2", told)
	}
}

// The category a scan is scoped to travels through to the consumer, batch by
// batch -- todo 4.4's desired-item discovery needs it to know which policy
// (category.monitor_discovered) governs what it finds.
func TestJob_CarriesTheCategoryIDThroughToTheConsumer(t *testing.T) {
	fixture := newJobFixture(t, "Vessa Lund/Quiet Harbour/01.flac")
	handler := fixture.job(t, scan.IsAudio)

	if err := fixture.run(t, handler, scan.Payload{RootFolderID: 1, CategoryID: 7, Full: true}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	for _, seen := range fixture.recorder.seenCategoryIDs {
		if seen != 7 {
			t.Errorf("consumer saw category %d, want 7", seen)
		}
	}
	if len(fixture.recorder.seenCategoryIDs) == 0 {
		t.Fatal("consumer was never called")
	}
}

// The second run is the point of the whole subsystem: at 500k files a rescan is not
// an answer.
func TestJob_SecondRunSeesOnlyWhatChanged(t *testing.T) {
	fixture := newJobFixture(t,
		"Vessa Lund/Quiet Harbour/01.flac",
		"Bokuf Lipad/Rupe of Fofu/01.flac",
	)
	handler := fixture.job(t, scan.IsAudio)
	if err := fixture.run(t, handler, scan.Payload{RootFolderID: 1, Full: true}); err != nil {
		t.Fatalf("first Run: %v", err)
	}

	fixture.recorder.seen = nil
	fixture.write(t, "Vessa Lund/Quiet Harbour/02.flac")
	if err := fixture.run(t, handler, scan.Payload{RootFolderID: 1}); err != nil {
		t.Fatalf("second Run: %v", err)
	}

	// The whole changed directory comes back: the mtime says the listing moved,
	// not which entry.
	want := map[string]bool{
		"Vessa Lund/Quiet Harbour/01.flac": true,
		"Vessa Lund/Quiet Harbour/02.flac": true,
	}
	if len(fixture.recorder.seen) != len(want) {
		t.Fatalf("second run saw %v, want %v", fixture.recorder.paths(), want)
	}
	for _, relPath := range fixture.recorder.paths() {
		if !want[relPath] {
			t.Errorf("second run saw %q, which did not change", relPath)
		}
	}
}

// A scan across 500k files is a job with progress: what the consumer refused must
// come back, and what it accepted must not.
func TestJob_ResumesFromWhatTheConsumerCommitted(t *testing.T) {
	fixture := newJobFixture(t, "a/01.flac", "b/01.flac", "c/01.flac")
	handler := fixture.job(t, scan.IsAudio)

	refused := errors.New("write queue closed")
	fixture.recorder.failDirectory = "c"
	fixture.recorder.failure = refused
	if err := fixture.run(t, handler, scan.Payload{RootFolderID: 1, Full: true}); !errors.Is(err, refused) {
		t.Fatalf("Run = %v, want the consumer's error", err)
	}

	// The watermark must not have moved, or the resumed run would skip everything.
	progress := fixture.progress(t)
	if !progress.SweptThrough.IsZero() {
		t.Errorf("SweptThrough = %s after an interrupted scan", progress.SweptThrough)
	}
	if !progress.Running() {
		t.Error("an interrupted scan does not look interrupted, so nothing would resume it")
	}
	if progress.Cursor != "b" {
		t.Errorf("Cursor = %q, want the last directory committed", progress.Cursor)
	}

	fixture.recorder.failure = nil
	fixture.recorder.seen = nil
	if err := fixture.run(t, handler, scan.Payload{RootFolderID: 1, Full: true}); err != nil {
		t.Fatalf("resumed Run: %v", err)
	}
	if got := fixture.recorder.paths(); len(got) != 1 || got[0] != "c/01.flac" {
		t.Errorf("resumed run saw %v, want only what was left", got)
	}
	if fixture.progress(t).SweptThrough.IsZero() {
		t.Error("the resumed run did not complete")
	}
}

// An unmounted disk must not look like the loss of an entire library (section 10.4),
// so it retries rather than concluding anything.
func TestJob_RefusesToScanAnOfflineRootAndRetries(t *testing.T) {
	fixture := newJobFixture(t, "a/01.flac")
	fixture.roots[1] = settings.RootFolder{ID: 1, Path: fixture.root, Online: false}
	handler := fixture.job(t, scan.IsAudio)

	err := fixture.run(t, handler, scan.Payload{RootFolderID: 1, Full: true})
	if err == nil {
		t.Fatal("scanning an offline root succeeded")
	}
	var classified *jobs.Error
	if !errors.As(err, &classified) || classified.Class != jobs.ClassRetryable {
		t.Errorf("Run = %v, want a retryable error: the disk may come back", err)
	}
	if len(fixture.recorder.seen) != 0 {
		t.Errorf("an offline root yielded %v", fixture.recorder.paths())
	}
}

// A root that is not configured will not become configured on a retry.
func TestJob_FailsTerminallyForAnUnknownRoot(t *testing.T) {
	fixture := newJobFixture(t)
	handler := fixture.job(t, scan.IsAudio)

	err := fixture.run(t, handler, scan.Payload{RootFolderID: 99})
	var classified *jobs.Error
	if !errors.As(err, &classified) || classified.Class != jobs.ClassTerminal {
		t.Errorf("Run = %v, want a terminal error for an unconfigured root", err)
	}
}

func TestJob_FailsTerminallyForAPayloadItCannotRead(t *testing.T) {
	fixture := newJobFixture(t)
	handler := fixture.job(t, scan.IsAudio)

	err := handler.Run(t.Context(), jobs.Job{Type: scan.JobType, Payload: []byte("{not json")})
	var classified *jobs.Error
	if !errors.As(err, &classified) || classified.Class != jobs.ClassTerminal {
		t.Errorf("Run = %v, want a terminal error: a bad payload will not parse next time", err)
	}
}

// One unreadable file is normal at 500k and must not stop the scan -- but it reaches
// the consumer carrying its error, so nothing downstream mistakes it for a file with
// no tags.
func TestJob_CarriesAnUnreadableFileThroughRatherThanStopping(t *testing.T) {
	fixture := newJobFixture(t, "a/01.flac", "a/broken.m4a")
	fixture.tool.failPath = path.Join(fixture.root, "a/broken.m4a")
	handler := fixture.job(t, scan.IsAudio)

	if err := fixture.run(t, handler, scan.Payload{RootFolderID: 1, Full: true}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(fixture.recorder.seen) != 2 {
		t.Fatalf("consumer saw %v, want both files", fixture.recorder.paths())
	}
	var withError int
	for _, observed := range fixture.recorder.seen {
		if observed.Probe.Err != nil {
			withError++
		}
	}
	if withError != 1 {
		t.Errorf("%d files carried a probe error, want exactly the broken one", withError)
	}
	if fixture.progress(t).SweptThrough.IsZero() {
		t.Error("one unreadable file stopped the scan from completing")
	}
}

// No consumer takes a file it cannot read and an incremental scan never revisits its folder, so the scan itself lists it.
func TestJob_ListsAFileFfprobeCannotReadAsWaitingToBeIdentified(t *testing.T) {
	fixture := newJobFixture(t, "a/01.flac", "a/broken.m4a")
	fixture.tool.failPath = path.Join(fixture.root, "a/broken.m4a")
	handler := scan.NewJob(scan.Config{
		FS: fixture.fsys, Scans: library.NewScans(fixture.store), Roots: fixture.roots,
		Tool: fixture.tool, Sweeps: scan.Always{Consumer: fixture.recorder, Include: scan.IsAudio}, Physical: library.NewPhysical(fixture.store),
		Waiting: library.NewUnidentified(fixture.store),
		Clock:   fixture.clock, Logger: slog.New(slog.DiscardHandler),
	})
	if err := fixture.run(t, handler, scan.Payload{RootFolderID: 1, Full: true}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	rows, err := fixture.store.Read().QueryContext(t.Context(), "SELECT rel_path FROM identification_queue")
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var waiting []string
	for rows.Next() {
		var relPath string
		if err := rows.Scan(&relPath); err != nil {
			t.Fatalf("scan: %v", err)
		}
		waiting = append(waiting, relPath)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	if !slices.Equal(waiting, []string{"a/broken.m4a"}) {
		t.Fatalf("waiting = %v, want only the unreadable file", waiting)
	}
}

// A full rescan reads again what changed or was never placed; a file measured, attached and untouched since is only noted as seen.
func TestJob_AFullRescanLeavesAnUnchangedAttachedFileAlone(t *testing.T) {
	fixture := newJobFixture(t, "a/01.flac", "a/02.flac")
	handler := fixture.job(t, scan.IsAudio)
	physical := library.NewPhysical(fixture.store)
	if err := fixture.run(t, handler, scan.Payload{RootFolderID: 1, Full: true}); err != nil {
		t.Fatalf("first Run: %v", err)
	}
	registered, err := physical.RegisterBatch(t.Context(), 1, []library.PhysicalFile{
		{RelPath: "a/01.flac", SizeBytes: int64(len("a/01.flac")), QuickHash: "q1", FirstSeenAt: fixture.clock.Now()},
		{RelPath: "a/02.flac", SizeBytes: int64(len("a/02.flac")), QuickHash: "q2", FirstSeenAt: fixture.clock.Now()},
	})
	if err != nil {
		t.Fatalf("RegisterBatch: %v", err)
	}
	for index, file := range registered {
		if err := physical.RecordMeasured(t.Context(), file.MediaObjectID, library.AttributeClaim{}, library.MeasuredScalars{}, "", 1); err != nil {
			t.Fatalf("RecordMeasured: %v", err)
		}
		if err := fixture.store.Write(t.Context(), store.PrioNormal, func(ctx context.Context, tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (1, 'music', 'x', 'x', 1, 1)"); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, "INSERT INTO work_file (work_id, media_object_id, first_seen_at) VALUES (1, ?, 1)", file.MediaObjectID)
			return err
		}); err != nil {
			t.Fatalf("attach %d: %v", index, err)
		}
	}
	// This pass reads both and keeps their modification times.
	if err := fixture.run(t, handler, scan.Payload{RootFolderID: 1, Full: true}); err != nil {
		t.Fatalf("second Run: %v", err)
	}
	seen := len(fixture.recorder.seen)
	// The recording consumer touches no paths, so the second sweep marked them missing, as a consumer's registration would not.
	if err := fixture.store.Write(t.Context(), store.PrioNormal, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE library_path SET missing_since = NULL")
		return err
	}); err != nil {
		t.Fatalf("clear missing: %v", err)
	}
	fixture.write(t, "a/03.flac")
	if err := fixture.run(t, handler, scan.Payload{RootFolderID: 1, Full: true}); err != nil {
		t.Fatalf("third Run: %v", err)
	}
	fresh := fixture.recorder.seen[seen:]
	if len(fresh) != 1 || fresh[0].File.RelPath != "a/03.flac" {
		t.Fatalf("third scan observed %v, want only the new file", fresh)
	}
	var missing int
	if err := fixture.store.Read().QueryRowContext(t.Context(), "SELECT COUNT(*) FROM library_path WHERE missing_since IS NOT NULL").Scan(&missing); err != nil || missing != 0 {
		t.Fatalf("%d paths marked missing (%v), want none: a skipped file was still seen", missing, err)
	}
}

// A person took the match of this file back: no scan hands it to a consumer, and none marks it missing.
func TestJob_AHeldFileIsNeitherObservedNorMarkedMissing(t *testing.T) {
	fixture := newJobFixture(t, "a/01.flac", "a/02.flac")
	handler := fixture.job(t, scan.IsAudio)
	registered, err := library.NewPhysical(fixture.store).RegisterBatch(t.Context(), 1, []library.PhysicalFile{
		{RelPath: "a/01.flac", SizeBytes: int64(len("a/01.flac")), QuickHash: "q1", FirstSeenAt: fixture.clock.Now()},
	})
	if err != nil {
		t.Fatalf("RegisterBatch: %v", err)
	}
	if err := fixture.store.Write(t.Context(), store.PrioNormal, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "INSERT INTO identification_hold (media_object_id, held_at) VALUES (?, 1)", registered[0].MediaObjectID)
		return err
	}); err != nil {
		t.Fatalf("hold: %v", err)
	}
	if err := fixture.run(t, handler, scan.Payload{RootFolderID: 1, Full: true}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := fixture.recorder.paths(); !slices.Equal(got, []string{"a/02.flac"}) {
		t.Fatalf("consumer saw %v, want only the file that is not held", got)
	}
	var missing int
	if err := fixture.store.Read().QueryRowContext(t.Context(), "SELECT COUNT(*) FROM library_path WHERE missing_since IS NOT NULL").Scan(&missing); err != nil || missing != 0 {
		t.Fatalf("%d paths missing (%v), want none: a held file was still seen", missing, err)
	}
}

// A media type decides what its own files look like (ADR-23); the sweep has no view.
func TestJob_ProbesOnlyWhatIncludeAccepts(t *testing.T) {
	fixture := newJobFixture(t, "a/01.flac", "a/cover.jpg", "a/notes.txt")
	handler := fixture.job(t, scan.IsAudio)

	if err := fixture.run(t, handler, scan.Payload{RootFolderID: 1, Full: true}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := fixture.recorder.paths(); len(got) != 1 || got[0] != "a/01.flac" {
		t.Errorf("consumer saw %v, want only the audio", got)
	}
}

func TestJob_ProbesOnlyWhatProbeAcceptsAndPassesTheRestUnprobed(t *testing.T) {
	fixture := newJobFixture(t, "a/01.flac", "a/book.epub")
	handler := scan.NewJob(scan.Config{
		FS: fixture.fsys, Scans: library.NewScans(fixture.store), Roots: fixture.roots, Tool: fixture.tool,
		Sweeps:   scan.Always{Consumer: fixture.recorder, Probe: scan.IsAudio},
		Physical: library.NewPhysical(fixture.store), Clock: fixture.clock, Logger: slog.New(slog.DiscardHandler),
	})
	if err := fixture.run(t, handler, scan.Payload{RootFolderID: 1, Full: true}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := fixture.recorder.paths(); !slices.Equal(got, []string{"a/01.flac", "a/book.epub"}) {
		t.Errorf("consumer saw %v, want both files", got)
	}
	if !slices.Equal(fixture.tool.batchSize, []int{1}) {
		t.Errorf("probed batches = %v, want one of the audio file alone", fixture.tool.batchSize)
	}
	for _, observed := range fixture.recorder.seen {
		if probed := observed.Probe.Path != ""; probed != (observed.File.RelPath == "a/01.flac") {
			t.Errorf("%s probed = %v", observed.File.RelPath, probed)
		}
	}
}

func TestIsAudio_AcceptsTheContainersStageThreeReads(t *testing.T) {
	for _, relPath := range []string{"a/01.FLAC", "a/01.mp3", "a/01.m4a", "a/01.Opus"} {
		if !scan.IsAudio(relPath) {
			t.Errorf("IsAudio(%q) = false", relPath)
		}
	}
	for _, relPath := range []string{"a/cover.jpg", "a/notes.txt", "a/01.flac.part", "a"} {
		if scan.IsAudio(relPath) {
			t.Errorf("IsAudio(%q) = true", relPath)
		}
	}
}

// The safety-critical behaviour of the whole feature (section 10.4): only a full
// sweep visited every directory, so only a full sweep is evidence that a path it
// never touched is actually gone.
func TestJob_FullSweepMarksStalePathsMissing(t *testing.T) {
	fixture := newJobFixture(t, "a/01.flac")
	// Planted directly, well before the sweep runs, at a location the walk never
	// visits -- the walk finishing without seeing it is exactly what should mark it.
	staleID := fixture.stalePath(t, "gone/vanished.flac", fixture.clock.Now().Unix())
	handler := fixture.job(t, scan.IsAudio)

	if err := fixture.run(t, handler, scan.Payload{RootFolderID: 1, Full: true}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if missing := fixture.missingSince(t, staleID); !missing.Valid {
		t.Error("a path the full sweep never saw again was not marked missing")
	}
}

// A failed mount looks like a deleted library: a full sweep that finds most of a root gone marks none of it and holds
// the count for a person to accept.
func TestJob_AMassVanishIsHeldNotMarked(t *testing.T) {
	fixture := newJobFixture(t, "a/01.flac")
	var stale []int64
	for index := range 60 {
		stale = append(stale, fixture.stalePath(t, fmt.Sprintf("gone/%02d.flac", index), fixture.clock.Now().Unix()))
	}
	if err := fixture.run(t, fixture.job(t, scan.IsAudio), scan.Payload{RootFolderID: 1, Full: true}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	for _, id := range stale {
		if fixture.missingSince(t, id).Valid {
			t.Fatalf("path %d was marked missing in a mass vanish", id)
		}
	}
	progress, err := library.NewScans(fixture.store).Progress(t.Context(), 1)
	if err != nil {
		t.Fatalf("Progress: %v", err)
	}
	if progress.VanishedHeld != 60 || progress.VanishedThrough.IsZero() {
		t.Errorf("held %d through %v, want 60 through the sweep's start", progress.VanishedHeld, progress.VanishedThrough)
	}
}

func TestMassVanish(t *testing.T) {
	for _, test := range []struct {
		vanishing, total int64
		want             bool
	}{
		{vanishing: 50, total: 60, want: false},
		{vanishing: 51, total: 60, want: true},
		{vanishing: 51, total: 1020, want: false},
		{vanishing: 51, total: 1019, want: true},
		{vanishing: 0, total: 0, want: false},
	} {
		if got := scan.MassVanish(test.vanishing, test.total); got != test.want {
			t.Errorf("MassVanish(%d, %d) = %v, want %v", test.vanishing, test.total, got, test.want)
		}
	}
}

// An incremental sweep can skip whole directories whose mtime did not move, so a
// path it did not re-observe is not evidence of anything -- marking it missing here
// would be wrong, not merely unhelpful.
func TestJob_IncrementalSweepDoesNotMarkPathsMissing(t *testing.T) {
	fixture := newJobFixture(t, "a/01.flac")
	handler := fixture.job(t, scan.IsAudio)
	// A completed full sweep first, so the second run is a genuine incremental one.
	if err := fixture.run(t, handler, scan.Payload{RootFolderID: 1, Full: true}); err != nil {
		t.Fatalf("first Run: %v", err)
	}

	staleID := fixture.stalePath(t, "gone/vanished.flac", fixture.clock.Now().Unix())
	if err := fixture.run(t, handler, scan.Payload{RootFolderID: 1}); err != nil {
		t.Fatalf("second Run: %v", err)
	}

	if missing := fixture.missingSince(t, staleID); missing.Valid {
		t.Error("an incremental sweep marked a path missing, but it never re-examined that directory")
	}
}

// At most one scan of a root may be active: two sweeps would fight over one cursor.
func TestActionKeyFor_IsPerRoot(t *testing.T) {
	if scan.ActionKeyFor(1) == scan.ActionKeyFor(2) {
		t.Error("two roots share an action key, so only one could ever be queued")
	}
	if !strings.Contains(scan.ActionKeyFor(7), "7") {
		t.Errorf("ActionKeyFor(7) = %q, want it to name the root", scan.ActionKeyFor(7))
	}
}

// A scoped rescan reads only the albums it names, nothing beneath them, and
// records no progress: it did not walk the root, so it is no watermark.
func TestJob_RescansOnlyTheNamedDirectoriesAndRecordsNoProgress(t *testing.T) {
	fixture := newJobFixture(t,
		"Heka/Detisisu Binip (1991)/01.m4a",
		"Heka/Detisisu Binip (1991)/02.m4a",
		"Heka/Detisisu Binip (1991)/scans/cover.m4a",
		"Heka/Zanuvode (1988)/01.m4a",
		"P!po/Kovalune (2023)/01.m4a",
	)
	handler := fixture.job(t, scan.IsAudio)

	if err := fixture.run(t, handler, scan.Payload{
		RootFolderID: 1, CategoryID: 3,
		Directories: []string{"Heka/Detisisu Binip (1991)", "P!po/Kovalune (2023)", "Gone/Deleted (2000)"},
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	got := fixture.recorder.paths()
	slices.Sort(got)
	want := []string{
		"Heka/Detisisu Binip (1991)/01.m4a",
		"Heka/Detisisu Binip (1991)/02.m4a",
		"P!po/Kovalune (2023)/01.m4a",
	}
	if !slices.Equal(got, want) {
		t.Errorf("observed %v, want only the named directories' own files %v", got, want)
	}
	if progress := fixture.progress(t); progress != (library.ScanProgress{RootFolderID: 1}) {
		t.Errorf("progress = %+v, want none recorded by a scoped rescan", progress)
	}
}

// What a conversion or an upgrade recycles is reported by the folder watcher too, and must not come back as library content.
func TestJob_ARescanNeverReadsTheRecycleBin(t *testing.T) {
	fixture := newJobFixture(t, "Heka/01.m4a", "recycle-bin/2026-09-24/02.m4a", "recycle-bin/.transcode/3.0.m4a", "quarantine/2026-09-20/04.m4a")
	if err := fixture.run(t, fixture.job(t, scan.IsAudio), scan.Payload{
		RootFolderID: 1, CategoryID: 3,
		Directories: []string{"Heka", "recycle-bin", "recycle-bin/2026-09-24", "recycle-bin/.transcode", "quarantine/2026-09-20"},
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got, want := fixture.recorder.paths(), []string{"Heka/01.m4a"}; !slices.Equal(got, want) {
		t.Errorf("observed %v, want %v", got, want)
	}
}

// byCategory answers a sweep only for the categories it lists.
type byCategory map[int64]scan.Sweep

func (b byCategory) SweepFor(categoryID int64) (scan.Sweep, bool) {
	sweep, found := b[categoryID]
	return sweep, found
}

// A library's media type decides who is handed its files; a second type's consumer must see none of them.
func TestJob_HandsTheFilesToTheSweepOfTheCategory(t *testing.T) {
	fixture := newJobFixture(t, "A Folder/01.flac")
	other := &recorder{}
	handler := scan.NewJob(scan.Config{
		FS: fixture.fsys, Scans: library.NewScans(fixture.store), Roots: fixture.roots,
		Tool: fixture.tool, Physical: library.NewPhysical(fixture.store),
		Sweeps: byCategory{7: {Consumer: fixture.recorder}, 8: {Consumer: other}},
		Clock:  fixture.clock, Logger: slog.New(slog.DiscardHandler),
	})

	if err := fixture.run(t, handler, scan.Payload{RootFolderID: 1, CategoryID: 7, Full: true}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := [2]int{fixture.recorder.batches, other.batches}; got != [2]int{1, 0} {
		t.Errorf("batches handed to (category 7, category 8) = %v, want [1 0]", got)
	}
}

// A category whose media type has no module cannot be scanned, and retrying will not change that.
func TestJob_RefusesACategoryNoMediaTypeScans(t *testing.T) {
	fixture := newJobFixture(t, "A Folder/01.flac")
	handler := scan.NewJob(scan.Config{
		FS: fixture.fsys, Scans: library.NewScans(fixture.store), Roots: fixture.roots,
		Tool: fixture.tool, Physical: library.NewPhysical(fixture.store), Sweeps: byCategory{},
		Clock: fixture.clock, Logger: slog.New(slog.DiscardHandler),
	})

	err := fixture.run(t, handler, scan.Payload{RootFolderID: 1, CategoryID: 9, Full: true})
	if jobs.Classify(err) != jobs.ClassTerminal {
		t.Fatalf("Run = %v, want a terminal error", err)
	}
	if fixture.recorder.batches != 0 {
		t.Errorf("consumer was handed %d batches, want none", fixture.recorder.batches)
	}
}

func TestJob_AWalkOverItsSliceBudgetYieldsAndFinishesNothing(t *testing.T) {
	fixture := newJobFixture(t, "Artist/Album/01.flac", "Artist/Album/02.flac")
	handler := scan.NewJob(scan.Config{
		FS: fixture.fsys, Scans: library.NewScans(fixture.store), Roots: fixture.roots,
		Tool: fixture.tool, Sweeps: scan.Always{Consumer: fixture.recorder, Include: scan.IsAudio}, Physical: library.NewPhysical(fixture.store),
		Clock: fixture.clock, Logger: slog.New(slog.DiscardHandler), SliceBudget: time.Nanosecond,
	})

	err := fixture.run(t, handler, scan.Payload{RootFolderID: 1})
	if !errors.Is(err, jobs.ErrYield) {
		t.Fatalf("Run = %v, want a yield", err)
	}
	if progress := fixture.progress(t); !progress.SweptThrough.IsZero() {
		t.Errorf("progress = %+v, want the sweep left unfinished for the next slice", progress)
	}
}

func TestJob_AFullSweepYieldsToo(t *testing.T) {
	fixture := newJobFixture(t, "Artist/Album/01.flac")
	handler := scan.NewJob(scan.Config{
		FS: fixture.fsys, Scans: library.NewScans(fixture.store), Roots: fixture.roots,
		Tool: fixture.tool, Sweeps: scan.Always{Consumer: fixture.recorder, Include: scan.IsAudio}, Physical: library.NewPhysical(fixture.store),
		Clock: fixture.clock, Logger: slog.New(slog.DiscardHandler), SliceBudget: time.Nanosecond,
	})
	if err := fixture.run(t, handler, scan.Payload{RootFolderID: 1, Full: true}); !errors.Is(err, jobs.ErrYield) {
		t.Fatalf("Run = %v, want a yield", err)
	}
}

// A full sweep that took two runs saw everything, the first run what lies before the cursor: it proves what it did not
// see is gone, and its watermark is when it began, or a change behind the first run's walk is never read.
func TestJob_AFullSweepResumedInALaterRunProvesPathsGone(t *testing.T) {
	fixture := newJobFixture(t, "a/01.flac", "b/01.flac")
	began := fixture.clock.Now()
	staleID := fixture.stalePath(t, "gone/vanished.flac", began.Add(-time.Hour).Unix())
	scans := library.NewScans(fixture.store)
	if err := scans.Start(t.Context(), 1, began, library.ScanRun{StartedAt: began, Full: true}); err != nil {
		t.Fatal(err)
	}
	if err := scans.Advance(t.Context(), 1, "a", 1); err != nil {
		t.Fatal(err)
	}
	fixture.clock.Advance(time.Hour)

	if err := fixture.run(t, fixture.job(t, scan.IsAudio), scan.Payload{RootFolderID: 1, Full: true}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if missing := fixture.missingSince(t, staleID); !missing.Valid {
		t.Error("a path the two-run sweep never saw was not marked missing")
	}
	progress := fixture.progress(t)
	if !progress.SweptThrough.Equal(began) || progress.FilesFound != 2 {
		t.Errorf("progress = %+v, want the watermark at %s and both runs' files counted", progress, began)
	}
	if got := fixture.recorder.paths(); !slices.Equal(got, []string{"b/01.flac"}) {
		t.Errorf("read %v, want only what lay past the cursor", got)
	}
}

// A cursor with no recorded start may be an incremental sweep's: resuming it proves nothing.
func TestJob_AResumedSweepOfUnknownStartMarksNothing(t *testing.T) {
	fixture := newJobFixture(t, "a/01.flac", "b/01.flac")
	staleID := fixture.stalePath(t, "gone/vanished.flac", fixture.clock.Now().Add(-time.Hour).Unix())
	scans := library.NewScans(fixture.store)
	if err := scans.Start(t.Context(), 1, fixture.clock.Now(), library.ScanRun{StartedAt: time.Unix(0, 0)}); err != nil {
		t.Fatal(err)
	}
	if err := scans.Advance(t.Context(), 1, "a", 1); err != nil {
		t.Fatal(err)
	}
	if err := fixture.run(t, fixture.job(t, scan.IsAudio), scan.Payload{RootFolderID: 1, Full: true}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if missing := fixture.missingSince(t, staleID); missing.Valid {
		t.Error("a sweep of unknown start marked a path missing")
	}
}

// An incremental scan counts what changed, which must not become the root's size: that is what a full scan's progress reads.
func TestJob_AnIncrementalSweepKeepsTheRootsSize(t *testing.T) {
	fixture := newJobFixture(t, "a/01.flac", "b/01.flac")
	handler := fixture.job(t, scan.IsAudio)
	if err := fixture.run(t, handler, scan.Payload{RootFolderID: 1, Full: true}); err != nil {
		t.Fatalf("full: %v", err)
	}
	fixture.clock.Advance(time.Hour)
	if err := fixture.run(t, handler, scan.Payload{RootFolderID: 1}); err != nil {
		t.Fatalf("incremental: %v", err)
	}
	if progress := fixture.progress(t); progress.FilesFound != 2 {
		t.Errorf("FilesFound = %d, want the full scan's 2", progress.FilesFound)
	}
}

// A directory listed in full is evidence about its own files: what it no longer holds is marked missing, and a file
// the media type does not include, a file in a subfolder, and a file still on disk are left alone.
func TestJob_ARescannedDirectoryMarksTheFilesItNoLongerHolds(t *testing.T) {
	fixture := newJobFixture(t, "a/01.flac", "a/cover.jpg", "a/sub/02.flac")
	handler := fixture.job(t, scan.IsAudio)
	now := fixture.clock.Now().Unix()
	goneID := fixture.stalePath(t, "a/gone.flac", now)
	stayIDs := []int64{
		fixture.stalePath(t, "a/01.flac", now), fixture.stalePath(t, "a/cover.jpg", now),
		fixture.stalePath(t, "a/sub/02.flac", now), fixture.stalePath(t, "b/other.flac", now),
	}

	if err := fixture.run(t, handler, scan.Payload{RootFolderID: 1, CategoryID: 3, Directories: []string{"a"}}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if !fixture.missingSince(t, goneID).Valid {
		t.Error("a file the listed directory no longer holds was not marked missing")
	}
	for _, id := range stayIDs {
		if fixture.missingSince(t, id).Valid {
			t.Errorf("path %d was marked missing though its directory still holds it or was not read", id)
		}
	}
}

func TestJob_ARescannedDirectoryThatVanishedMarksItsFilesUnlessTheRootLooksUnmounted(t *testing.T) {
	fixture := newJobFixture(t, "keep/01.flac")
	handler := fixture.job(t, scan.IsAudio)
	now := fixture.clock.Now().Unix()
	goneID := fixture.stalePath(t, "Artist/Album/01.flac", now)
	topID := fixture.stalePath(t, "Top/01.flac", now)
	belowID := fixture.stalePath(t, "Top/CD1/01.flac", now)

	if err := fixture.run(t, handler, scan.Payload{RootFolderID: 1, Directories: []string{"Artist/Album", "Top"}}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !fixture.missingSince(t, goneID).Valid || !fixture.missingSince(t, topID).Valid || !fixture.missingSince(t, belowID).Valid {
		t.Error("the files of directories that vanished from a readable root were not marked missing")
	}

	empty := newJobFixture(t)
	emptyID, nestedID := empty.stalePath(t, "Top/01.flac", empty.clock.Now().Unix()), empty.stalePath(t, "Artist/Album/01.flac", empty.clock.Now().Unix())
	if err := empty.run(t, empty.job(t, scan.IsAudio), scan.Payload{RootFolderID: 1, Directories: []string{"Top", "Artist/Album"}}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if empty.missingSince(t, emptyID).Valid || empty.missingSince(t, nestedID).Valid {
		t.Error("a folder vanishing from an empty root was taken as deleted, not as an unmounted share")
	}
}

func TestJob_AnIncrementalSweepMarksTheFilesOfADirectoryItReadAgain(t *testing.T) {
	fixture := newJobFixture(t, "a/01.flac", "b/01.flac")
	handler := fixture.job(t, scan.IsAudio)
	if err := fixture.run(t, handler, scan.Payload{RootFolderID: 1, Full: true}); err != nil {
		t.Fatalf("first Run: %v", err)
	}
	goneID := fixture.stalePath(t, "a/gone.flac", fixture.clock.Now().Unix())
	untouchedID := fixture.stalePath(t, "b/gone.flac", fixture.clock.Now().Unix())
	fixture.write(t, "a/02.flac")

	if err := fixture.run(t, handler, scan.Payload{RootFolderID: 1}); err != nil {
		t.Fatalf("second Run: %v", err)
	}
	if !fixture.missingSince(t, goneID).Valid {
		t.Error("the sweep read directory a again and did not mark the file it lost")
	}
	if fixture.missingSince(t, untouchedID).Valid {
		t.Error("a directory the sweep did not read had a file marked missing")
	}
}

type recordedTurns struct {
	mu    sync.Mutex
	paths []string
}

func (r *recordedTurns) AcquirePaths(_ context.Context, _ string, paths []string) (func(), error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.paths = append(r.paths, paths...)
	return func() {}, nil
}

// Listing a directory is one turn on its disk, so a scan of a whole library yields to a stream or an import between directories.
func TestJob_ListingEachDirectoryTakesATurnOnItsDisk(t *testing.T) {
	fixture := newJobFixture(t, "Vessa Lund/Quiet Harbour/01.flac", "Bokuf Lipad/Rupe of Fofu/01.flac")
	handler := fixture.job(t, scan.IsAudio)
	turns := &recordedTurns{}
	fixture.clock.Advance(time.Second)
	encoded, err := json.Marshal(scan.Payload{RootFolderID: 1, Full: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx := iogate.WithTurns(t.Context(), turns)
	if err := handler.Run(ctx, jobs.Job{Type: scan.JobType, Payload: encoded}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	for _, directory := range []string{"/Vessa Lund", "/Vessa Lund/Quiet Harbour", "/Bokuf Lipad/Rupe of Fofu"} {
		if !slices.ContainsFunc(turns.paths, func(p string) bool { return strings.HasSuffix(p, directory) }) {
			t.Errorf("no turn taken for directory %q; turns on %v", directory, turns.paths)
		}
	}
}

// slowListing delays the listing of one directory, which is how a slow share looks to the walk.
type slowListing struct {
	fsx.FS
	directory string
	delay     time.Duration
}

func (s slowListing) ReadDir(name string) ([]fsx.DirEntry, error) {
	if strings.HasSuffix(name, "/"+s.directory) {
		time.Sleep(s.delay)
	}
	return s.FS.ReadDir(name)
}

// A slice that ends inside a run of unchanged directories keeps its place, or every later slice walks them again and
// the sweep never finishes.
func TestJob_ASliceEndedAfterUnchangedDirectoriesResumesPastThem(t *testing.T) {
	fixture := newJobFixture(t, "a/01.flac", "b/01.flac", "c/01.flac", "e/01.flac")
	handler := fixture.job(t, scan.IsAudio)
	if err := fixture.run(t, handler, scan.Payload{RootFolderID: 1, Full: true}); err != nil {
		t.Fatalf("first Run: %v", err)
	}
	fixture.write(t, "e/02.flac")

	slow := scan.NewJob(scan.Config{
		FS: slowListing{FS: fixture.fsys, directory: "e", delay: 300 * time.Millisecond}, Scans: library.NewScans(fixture.store),
		Roots: fixture.roots, Tool: fixture.tool, Sweeps: scan.Always{Consumer: fixture.recorder, Include: scan.IsAudio},
		Physical: library.NewPhysical(fixture.store), Clock: fixture.clock, Logger: slog.New(slog.DiscardHandler),
		SliceBudget: 100 * time.Millisecond,
	})
	if err := fixture.run(t, slow, scan.Payload{RootFolderID: 1}); !errors.Is(err, jobs.ErrYield) {
		t.Fatalf("Run = %v, want a yield", err)
	}
	if got := fixture.progress(t).Cursor; got != "c" {
		t.Fatalf("Cursor = %q after the slice, want the last unchanged directory passed", got)
	}

	fixture.recorder.seen = nil
	if err := fixture.run(t, handler, scan.Payload{RootFolderID: 1}); err != nil {
		t.Fatalf("resumed Run: %v", err)
	}
	if fixture.progress(t).FinishedAt.IsZero() || fixture.progress(t).Cursor != "" {
		t.Errorf("the resumed run did not finish: %+v", fixture.progress(t))
	}
}

// lockedFS refuses to list one directory, as lost+found does to anyone but root.
type lockedFS struct {
	fsx.FS
	locked string
}

func (l lockedFS) ReadDir(directory string) ([]fsx.DirEntry, error) {
	if directory == l.locked {
		return nil, &fs.PathError{Op: "open", Path: directory, Err: fs.ErrPermission}
	}
	return l.FS.ReadDir(directory)
}

// One folder Solarr may not read costs that folder, not the scan of the library, and is no proof its files are gone.
func TestJob_AFolderItMayNotReadIsSkipped(t *testing.T) {
	fixture := newJobFixture(t, "a/01.flac", "locked/01.flac", "z/01.flac")
	keptID := fixture.stalePath(t, "locked/01.flac", fixture.clock.Now().Unix())
	goneID := fixture.stalePath(t, "gone/01.flac", fixture.clock.Now().Unix())
	fixture.clock.Advance(time.Hour)
	handler := scan.NewJob(scan.Config{
		FS: lockedFS{fixture.fsys, path.Join(fixture.root, "locked")}, Scans: library.NewScans(fixture.store), Roots: fixture.roots,
		Tool: fixture.tool, Sweeps: scan.Always{Consumer: fixture.recorder, Include: scan.IsAudio}, Physical: library.NewPhysical(fixture.store),
		Clock: fixture.clock, Logger: slog.New(slog.DiscardHandler),
	})
	if err := fixture.run(t, handler, scan.Payload{RootFolderID: 1, Full: true}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := fixture.recorder.paths(); !slices.Equal(got, []string{"a/01.flac", "z/01.flac"}) {
		t.Errorf("observed %v, want the files of the folders beside the locked one", got)
	}
	if fixture.missingSince(t, keptID).Valid {
		t.Error("a file in the locked folder was marked missing")
	}
	if !fixture.missingSince(t, goneID).Valid {
		t.Error("a file that is gone was not marked missing")
	}
}

// A file system mounted inside the root that is gone takes a small share of the root and most of one folder: held too.
func TestJob_AVanishedSubtreeIsHeldNotMarked(t *testing.T) {
	for _, test := range []struct {
		name          string
		gone, present int
		held          bool
	}{
		{name: "most of a large folder", gone: 60, present: 50, held: true},
		{name: "half of it is not most", gone: 55, present: 55, held: false},
		{name: "a folder of a hundred is small", gone: 60, present: 40, held: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			// The files still there were seen after the sweep started; the root is large enough that its own guard says nothing.
			fixture := newJobFixture(t, "a/01.flac")
			seen := fixture.clock.Now().Add(time.Hour).Unix()
			for index := range test.present {
				fixture.stalePath(t, fmt.Sprintf("mounted/kept/%03d.flac", index), seen)
			}
			for index := range 1300 {
				fixture.stalePath(t, fmt.Sprintf("other/%04d.flac", index), seen)
			}
			var stale []int64
			for index := range test.gone {
				stale = append(stale, fixture.stalePath(t, fmt.Sprintf("mounted/disc/%03d.flac", index), fixture.clock.Now().Unix()))
			}
			if err := fixture.run(t, fixture.job(t, scan.IsAudio), scan.Payload{RootFolderID: 1, Full: true}); err != nil {
				t.Fatalf("Run: %v", err)
			}
			for _, id := range stale {
				if fixture.missingSince(t, id).Valid == test.held {
					t.Fatalf("path %d was marked missing = %v, want the reverse of held = %v", id, !test.held, test.held)
				}
			}
		})
	}
}

// A payload without directories scans the whole root, so a rescan of nothing but the bin has to submit no job at all.
func TestEnqueueDirectories_NothingButTheRecycleBinSubmitsNoJob(t *testing.T) {
	result, err := scan.EnqueueDirectories(t.Context(), nil, 1, 3, []string{"recycle-bin", "recycle-bin/.transcode"})
	if err != nil || result.Job.ID != 0 || result.Duplicate {
		t.Errorf("EnqueueDirectories = %+v, %v; want nothing submitted", result, err)
	}
}
