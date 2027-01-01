package journal_test

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"maps"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/importing/journal"
	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

const (
	source = "/downloads/Quiet Meridian/01.flac"
	dest   = "/library/Mirela Tovan/01.flac"
	rel    = "Mirela Tovan/01.flac"
	bytes  = "the track"
)

// refusingFS fails to remove one path.
type refusingFS struct {
	*fsx.Mem
	kept string
}

func (f *refusingFS) Remove(name string) error {
	if name == f.kept {
		return errors.New("refused")
	}
	return f.Mem.Remove(name)
}

type fixture struct {
	t       *testing.T
	store   *store.Store
	fs      *refusingFS
	clock   *clock.Fake
	offline map[int64]bool
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	fake := clock.NewFakeAtEpoch()
	opened, err := storetest.Open(t, fake, store.Config{
		Name: "library", Path: filepath.Join(t.TempDir(), "library.db"), Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	f := &fixture{t: t, store: opened, fs: &refusingFS{Mem: fsx.NewMem(fake)}, clock: fake, offline: map[int64]bool{}}
	f.write(source, bytes)
	if err := f.fs.MkdirAll("/library", 0o755); err != nil {
		t.Fatal(err)
	}
	return f
}

// process is the journal of a newly started process.
func (f *fixture) process() *journal.Journal {
	return journal.New(journal.Config{
		FS: f.fs, Placings: library.NewPlacings(f.store), Clock: f.clock, Logger: slog.New(slog.DiscardHandler),
		Roots: func() []journal.Root {
			return []journal.Root{{ID: 10, Path: "/library/inner"}, {ID: 9, Path: "/library"}}
		},
		Reachable: func(_ context.Context, id int64) bool { return !f.offline[id] },
	})
}

func (f *fixture) write(name, content string) {
	f.t.Helper()
	err := f.fs.MkdirAll(path.Dir(name), 0o755)
	if err == nil {
		var file io.WriteCloser
		if file, err = f.fs.Create(name); err == nil {
			_, err = io.WriteString(file, content)
			err = errors.Join(err, file.Close())
		}
	}
	if err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) remove(name string) {
	f.t.Helper()
	if err := f.fs.Mem.Remove(name); err != nil {
		f.t.Fatal(err)
	}
}

// stopped places source by a process that ends before it records a decision.
func (f *fixture) stopped(method mover.PlaceMethod) {
	f.t.Helper()
	ctx, _, err := f.process().Begin(f.t.Context())
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := mover.PlaceOneOnDisk(ctx, f.fs, source, dest, int64(len(bytes)), []mover.PlaceMethod{method}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) register(rootID int64, relPath string) library.RegisteredFile {
	f.t.Helper()
	hash, err := library.QuickHash(f.fs, dest, int64(len(bytes)))
	if err != nil {
		f.t.Fatal(err)
	}
	registered, err := library.NewPhysical(f.store).RegisterBatch(f.t.Context(), rootID, []library.PhysicalFile{
		{RelPath: relPath, SizeBytes: int64(len(bytes)), QuickHash: hash, FirstSeenAt: f.clock.Now()},
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return registered[0]
}

func (f *fixture) recover(process *journal.Journal) {
	f.t.Helper()
	if err := process.Recover(f.t.Context()); err != nil {
		f.t.Fatal(err)
	}
}

// expect holds the disk and the number of files still journalled against what they should be.
func (f *fixture) expect(journalled int, want map[string]string) {
	f.t.Helper()
	got := map[string]string{}
	for _, name := range []string{source, dest} {
		file, err := f.fs.Open(name)
		if err != nil {
			continue
		}
		content, _ := io.ReadAll(file)
		got[name] = string(content)
	}
	if !maps.Equal(got, want) {
		f.t.Errorf("files = %q, want %q", got, want)
	}
	files, _, err := library.NewPlacings(f.store).List(f.t.Context())
	if err != nil || len(files) != journalled {
		f.t.Errorf("journal = %+v, %v; want %d files", files, err, journalled)
	}
}

func (f *fixture) count(table string) (rows int) {
	f.t.Helper()
	if err := f.store.Read().QueryRowContext(f.t.Context(), "SELECT COUNT(*) FROM "+table).Scan(&rows); err != nil {
		f.t.Fatal(err)
	}
	return rows
}

var allMethods = []mover.PlaceMethod{mover.PlaceCopy, mover.PlaceHardlink, mover.PlaceReflink, mover.PlaceSymlink, mover.PlaceMove}

func TestRecover_TakesBackAFileHoweverItWasPlaced(t *testing.T) {
	for _, method := range allMethods {
		t.Run(string(method), func(t *testing.T) {
			f := newFixture(t)
			f.stopped(method)
			f.recover(f.process())
			f.expect(0, map[string]string{source: bytes})
		})
	}
}

// What is not provably this import's own file stays, and so does the only copy of anything.
func TestRecover_LeavesWhatItCannotProveItPlaced(t *testing.T) {
	for name, test := range map[string]struct {
		method mover.PlaceMethod
		since  func(f *fixture)
		want   map[string]string
	}{
		"another file took its place":       {mover.PlaceCopy, func(f *fixture) { f.remove(dest); f.write(dest, "a person's") }, map[string]string{source: bytes, dest: "a person's"}},
		"a file as long took its place":     {mover.PlaceCopy, func(f *fixture) { f.remove(dest); f.write(dest, "THE TRACK") }, map[string]string{source: bytes, dest: "THE TRACK"}},
		"the source was replaced":           {mover.PlaceCopy, func(f *fixture) { f.write(source, "something else") }, map[string]string{source: "something else", dest: bytes}},
		"a moved file was replaced":         {mover.PlaceMove, func(f *fixture) { f.write(dest, "a better one") }, map[string]string{dest: "a better one"}},
		"a moved file was changed in place": {mover.PlaceMove, func(f *fixture) { f.write(dest, "THE TRACK") }, map[string]string{dest: "THE TRACK"}},
		"the source is now a link to it": {mover.PlaceMove, func(f *fixture) {
			if err := f.fs.Symlink(dest, source); err != nil {
				f.t.Fatal(err)
			}
		}, map[string]string{source: bytes, dest: bytes}},
		"a folder took its place": {mover.PlaceCopy, func(f *fixture) { f.remove(dest); f.write(dest+"/inside", "x") }, map[string]string{source: bytes}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.stopped(test.method)
			test.since(f)
			f.recover(f.process())
			f.expect(0, test.want)
		})
	}
}

// A file that was at the destination first is never journalled, so nothing ever takes it away.
func TestPlacing_NeverJournalsAFileThatWasThere(t *testing.T) {
	f := newFixture(t)
	f.write(dest, bytes)
	ctx, run, err := f.process().Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mover.PlaceOneOnDisk(ctx, f.fs, source, dest, int64(len(bytes)), nil); err == nil {
		t.Error("placed over a file")
	}
	f.expect(0, map[string]string{source: bytes, dest: bytes})
	run.End(t.Context())
	f.expect(0, map[string]string{source: bytes, dest: bytes})
}

func TestPlacing_AFileThatCannotBePlacedLeavesNoLine(t *testing.T) {
	f := newFixture(t)
	f.fs.SetHardlinkSupported(false)
	ctx, _, err := f.process().Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mover.PlaceOneOnDisk(ctx, f.fs, source, dest, int64(len(bytes)), []mover.PlaceMethod{mover.PlaceHardlink}); err == nil {
		t.Error("linked across filesystems")
	}
	f.expect(0, map[string]string{source: bytes})
}

// A disk that is away says nothing of its files: they wait, for their own import only, and are taken back once it is there.
func TestReady_WaitsForADiskThatIsAway(t *testing.T) {
	f := newFixture(t)
	f.stopped(mover.PlaceMove)
	f.offline[9] = true
	process := f.process()
	if err := process.Ready(t.Context(), path.Dir(source)); !errors.Is(err, journal.ErrWaiting) {
		t.Errorf("Ready = %v, want ErrWaiting", err)
	}
	if err := process.Ready(t.Context(), "/downloads/Another"); err != nil {
		t.Errorf("another download: Ready = %v, want it imported", err)
	}
	f.expect(1, map[string]string{dest: bytes})
	f.offline[9] = false
	if err := process.Ready(t.Context(), path.Dir(source)); err != nil {
		t.Errorf("Ready = %v, want the import to go on", err)
	}
	f.expect(0, map[string]string{source: bytes})
}

// A missing download folder may be an unmounted one, which nothing is written into; after a day the file stays where it is.
func TestRecover_WaitsADayForTheDownloadFolder(t *testing.T) {
	f := newFixture(t)
	f.stopped(mover.PlaceMove)
	f.remove(path.Dir(source))
	process := f.process()
	f.recover(process)
	f.clock.Advance(23 * time.Hour)
	f.recover(process)
	f.expect(1, map[string]string{dest: bytes})
	if _, err := f.fs.Stat(path.Dir(source)); err == nil {
		t.Error("the download folder was made again")
	}
	f.clock.Advance(2 * time.Hour)
	f.recover(process)
	f.expect(0, map[string]string{dest: bytes})
}

// Moved back, but the library's copy could not be removed: both are there, and the next call finishes.
func TestRecover_FinishesAMoveBackThatLeftBothCopies(t *testing.T) {
	f := newFixture(t)
	f.stopped(mover.PlaceMove)
	f.fs.SetRenameSupported(false)
	f.fs.kept = dest
	if err := f.process().Recover(t.Context()); err == nil {
		t.Error("Recover said nothing of a file it could not remove")
	}
	f.expect(1, map[string]string{source: bytes, dest: bytes})
	f.fs.kept = ""
	f.recover(f.process())
	f.expect(0, map[string]string{source: bytes})
}

func TestRecover_LeavesARunThatIsStillPlacing(t *testing.T) {
	f := newFixture(t)
	process := f.process()
	ctx, run, err := process.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mover.PlaceOneOnDisk(ctx, f.fs, source, dest, int64(len(bytes)), []mover.PlaceMethod{mover.PlaceCopy}); err != nil {
		t.Fatal(err)
	}
	f.resolve(ctx, "made")
	if err := process.Ready(t.Context(), path.Dir(source)); err != nil {
		t.Errorf("Ready = %v", err)
	}
	if f.count("work") != 1 {
		t.Error("the work of a running import was released")
	}
	f.expect(1, map[string]string{source: bytes, dest: bytes})
	// Shutting down: the files are the next process's to take back.
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	run.End(ended)
	f.expect(1, map[string]string{source: bytes, dest: bytes})
	run.End(t.Context())
	f.expect(0, map[string]string{source: bytes})
}

// The catalogue forgets the file with its object, unless it knew the path before or the object has another path.
func TestRecover_TakesTheFileOffTheCatalogue(t *testing.T) {
	for name, test := range map[string]struct {
		before, after func(f *fixture)
		want          []string
		objects       int
	}{
		"a new file":       {nil, func(f *fixture) { f.register(9, rel) }, nil, 0},
		"never registered": {nil, nil, nil, 0},
		"a path known as missing": {
			func(f *fixture) {
				f.write(dest, bytes)
				f.register(9, rel)
				f.remove(dest)
				if _, err := library.NewPhysical(f.store).MarkMissing(f.t.Context(), 9, f.clock.Now().Add(time.Hour)); err != nil {
					f.t.Fatal(err)
				}
			},
			func(f *fixture) { f.register(9, rel) }, []string{rel + " missing"}, 1,
		},
		"a file another path shares": {nil, func(f *fixture) { f.register(9, rel); f.register(10, "elsewhere.flac") }, []string{"elsewhere.flac"}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			if test.before != nil {
				test.before(f)
			}
			f.stopped(mover.PlaceCopy)
			if test.after != nil {
				test.after(f)
			}
			f.recover(f.process())
			f.expect(0, map[string]string{source: bytes})
			var paths string
			if err := f.store.Read().QueryRowContext(t.Context(),
				"SELECT COALESCE(GROUP_CONCAT(rel_path || CASE WHEN missing_since IS NULL THEN '' ELSE ' missing' END, '|'), '') FROM library_path").Scan(&paths); err != nil {
				t.Fatal(err)
			}
			got := strings.FieldsFunc(paths, func(r rune) bool { return r == '|' })
			if !slices.Equal(got, test.want) || f.count("media_object") != test.objects {
				t.Errorf("paths = %q, objects = %d; want %q, %d", got, f.count("media_object"), test.want, test.objects)
			}
		})
	}
}

// resolve has the catalogue make or find a work under ctx.
func (f *fixture) resolve(ctx context.Context, title string) int64 {
	f.t.Helper()
	ids, err := library.NewIdentity(f.store).ResolveWorks(ctx, f.clock.Now(), []library.WorkLink{{
		Provider: "catalogue", ExternalID: title, Confidence: 1, Work: library.WorkIdentity{MediaType: "music", CanonicalTitle: title, SortTitle: title},
	}})
	if err != nil {
		f.t.Fatal(err)
	}
	return ids[0]
}

// A work made for the stopped import goes with its item; one that was there stays, and so does one a person asked for since.
func TestRecover_ReleasesOnlyWhatTheImportMade(t *testing.T) {
	f := newFixture(t)
	f.resolve(t.Context(), "held before")
	ctx, _, err := f.process().Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	f.resolve(ctx, "held before")
	f.resolve(ctx, "made and wanted since")
	made := f.resolve(ctx, "made")
	item := func(ctx context.Context, workID int64, monitored bool) {
		if _, err := library.NewDesired(f.store).EnsureAlbumItem(ctx, library.AlbumRequest{
			WorkID: workID, CategoryID: 3, ProfileID: 1, Monitored: monitored, RequiredWithoutParts: 1,
		}); err != nil {
			t.Fatal(err)
		}
	}
	item(ctx, made, true)
	item(t.Context(), f.resolve(t.Context(), "made and wanted since"), true)
	f.recover(f.process())
	var titles string
	if err := f.store.Read().QueryRowContext(t.Context(), "SELECT GROUP_CONCAT(canonical_title, '|') FROM (SELECT canonical_title FROM work ORDER BY id)").Scan(&titles); err != nil {
		t.Fatal(err)
	}
	if titles != "held before|made and wanted since" || f.count("desired_item") != 1 || f.count("placing_made") != 0 {
		t.Errorf("works = %q, items = %d, lines = %d", titles, f.count("desired_item"), f.count("placing_made"))
	}
}

// An edition's number is given out again after a delete: the one that has it now, of another work, is not the import's.
func TestRecover_LeavesAnEditionThatTookTheNumberOfOne(t *testing.T) {
	f := newFixture(t)
	edition := func(title string) library.PlacingMade {
		workID := f.resolve(t.Context(), title)
		var id int64
		if err := f.store.Write(t.Context(), store.PrioNormal, func(ctx context.Context, tx *sql.Tx) error {
			return tx.QueryRowContext(ctx, "INSERT INTO edition (work_id, kind, label, is_default) VALUES (?, 'RELEASE', '', 0) RETURNING id", workID).Scan(&id)
		}); err != nil {
			t.Fatal(err)
		}
		return library.PlacingMade{Run: "ended", Kind: library.PlacingMadeEdition, ID: id, WorkID: workID}
	}
	own, other := edition("made on a held work"), edition("another")
	placings := library.NewPlacings(f.store)
	stale := other
	stale.WorkID = own.WorkID
	if err := errors.Join(placings.Release(t.Context(), stale), placings.Release(t.Context(), own)); err != nil {
		t.Fatal(err)
	}
	var left int64
	if err := f.store.Read().QueryRowContext(t.Context(), "SELECT SUM(id) FROM edition").Scan(&left); err != nil || left != other.ID {
		t.Errorf("editions left add up to %d, %v; want only %d", left, err, other.ID)
	}
}

// While a file waits, the work it belongs to does too.
func TestRecover_KeepsTheWorkOfAFileThatWaits(t *testing.T) {
	f := newFixture(t)
	ctx, _, err := f.process().Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	f.resolve(ctx, "made")
	if _, err := mover.PlaceOneOnDisk(ctx, f.fs, source, dest, int64(len(bytes)), []mover.PlaceMethod{mover.PlaceCopy}); err != nil {
		t.Fatal(err)
	}
	f.offline[9] = true
	f.recover(f.process())
	if f.count("work") != 1 || f.count("placing_made") != 1 {
		t.Errorf("works = %d, lines = %d; want both kept", f.count("work"), f.count("placing_made"))
	}
	f.offline[9] = false
	f.recover(f.process())
	if f.count("work") != 0 || f.count("placing_made") != 0 {
		t.Errorf("works = %d, lines = %d; want both gone", f.count("work"), f.count("placing_made"))
	}
}

// Only the write of the decisions ends a run's lines: another decision written while it is placing does not.
func TestRecording_EndsTheLinesWithTheDecision(t *testing.T) {
	f := newFixture(t)
	sessions := library.NewImportSessions(f.store)
	sessionID, err := sessions.Create(t.Context(), library.NewSession{SourcePath: "/downloads", Origin: library.ImportOriginManual})
	if err != nil {
		t.Fatal(err)
	}
	ids, err := sessions.AddUnits(t.Context(), sessionID, []library.NewUnit{{RelPath: "Quiet Meridian", Shape: "ALBUM", FileCount: 1, EvidenceJSON: "{}"}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, run, err := f.process().Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mover.PlaceOneOnDisk(ctx, f.fs, source, dest, int64(len(bytes)), []mover.PlaceMethod{mover.PlaceCopy}); err != nil {
		t.Fatal(err)
	}
	f.resolve(ctx, "made")
	decisions := []library.UnitDecision{{UnitID: ids[0], Decision: library.UnitQueue, Reason: "held"}}
	if err := sessions.SetUnitDecisions(ctx, sessionID, decisions); err != nil {
		t.Fatal(err)
	}
	f.expect(1, map[string]string{source: bytes, dest: bytes})
	if err := sessions.SetUnitDecisions(run.Recording(t.Context()), sessionID, decisions); err != nil {
		t.Fatal(err)
	}
	f.expect(0, map[string]string{source: bytes, dest: bytes})
	if f.count("placing_made") != 0 {
		t.Error("the made work is still journalled")
	}
}

// The innermost root holds a file, so a library inside another's folder is asked about its own disk.
func TestIntend_NamesTheInnermostRoot(t *testing.T) {
	f := newFixture(t)
	ctx, _, err := f.process().Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mover.PlaceOneOnDisk(ctx, f.fs, source, "/library/inner/a/01.flac", int64(len(bytes)), nil); err != nil {
		t.Fatal(err)
	}
	files, _, err := library.NewPlacings(f.store).List(t.Context())
	if err != nil || len(files) != 1 {
		t.Fatalf("journal = %+v, %v", files, err)
	}
	type place struct {
		Root int64
		Rel  string
	}
	if got, want := (place{files[0].RootFolderID, files[0].RelPath}), (place{10, "a/01.flac"}); !reflect.DeepEqual(got, want) {
		t.Errorf("journalled in %+v, want %+v", got, want)
	}
}

// A library restored from a backup took its journal from the past: nothing is done by it.
func TestForget_LeavesEveryFileWhereItIs(t *testing.T) {
	f := newFixture(t)
	f.stopped(mover.PlaceCopy)
	if err := library.NewPlacings(f.store).Forget(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.recover(f.process())
	f.expect(0, map[string]string{source: bytes, dest: bytes})
}
