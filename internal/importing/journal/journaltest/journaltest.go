// Package journaltest stops an import at every step between its first intent and its recorded decision, in every way of
// placing, and checks that the next process ends up where one never interrupted does.
package journaltest

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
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
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/importjob"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/importing/journal"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// What every pipeline under test imports from and into.
const (
	SourceRoot  = "/downloads"
	LibraryRoot = "/library"
	RootID      = int64(9)
	CategoryID  = int64(3)
)

// everyStop also stops the taking back of every stop, not only of the last: go test ./internal/media/... -args -every-stop.
var everyStop = flag.Bool("every-stop", false, "stop the taking back of every interrupted import at each of its steps")

var now = time.Date(2026, time.October, 2, 12, 0, 0, 0, time.UTC)

// World is one process's disk, database and settings, for a pipeline to build its importer over.
type World struct {
	Store  *store.Store
	FS     fsx.FS
	Clock  clock.Clock
	Ladder func() []mover.PlaceMethod
}

// Pipeline is one media type's import under test.
type Pipeline struct {
	MediaType string
	// Folder is the download's folder below SourceRoot, Files its files by their path in it.
	Folder string
	Files  map[string]string
	// FloorBytes is the least a media file weighs where the type asks for more than inspect's own floor.
	FloorBytes int
	// Prepare catalogues what the library holds before the import; nil leaves it empty.
	Prepare func(t testing.TB, world World)
	// Importer builds the importer a process would, over its world.
	Importer func(t testing.TB, world World) batch.Importer
	// Named is what a person names the unit as, for a type that offers no guess to commit.
	Named batch.Named
	// Placed is how many files the import brings into the library, PlacedByHand how many a commit by hand does; 0 is as many.
	Placed, PlacedByHand int
}

// Roots are the one library's settings, as every placer asks for them.
type Roots struct{}

// RootFolder is the one root folder.
func (Roots) RootFolder(id int64) (settings.RootFolder, bool) {
	room := int64(1 << 40)
	return settings.RootFolder{ID: RootID, Path: LibraryRoot, Online: true, Writable: true, FreeBytes: &room, TotalBytes: &room}, id == RootID
}

// RootStrategy is the shipped one.
func (Roots) RootStrategy(int64) string { return settings.RootStrategyMostFreeSpace }

// CategoryRoots has the library take new items.
func (Roots) CategoryRoots() []settings.CategoryRoot {
	return []settings.CategoryRoot{{CategoryID: CategoryID, RootFolderID: RootID, AcceptsNew: true}}
}

// Affinity remembers no placement.
type Affinity struct{}

// PlacementAffinity knows none.
func (Affinity) PlacementAffinity(context.Context, int64, string) (int64, bool, error) {
	return 0, false, nil
}

// PlacementCounts has none.
func (Affinity) PlacementCounts(context.Context, int64) (map[int64]int64, error) { return nil, nil }

// SetPlacementAffinity drops it.
func (Affinity) SetPlacementAffinity(context.Context, int64, string, int64, int64) error { return nil }

// Policy commits what is confident and adds what no library has.
type policy struct{}

func (policy) ImportAddUnknown() bool              { return true }
func (policy) ImportAutoCommitConfidence() float64 { return 0.9 }
func (policy) RefusedByExclusion(string, string, *int64) (string, bool) {
	return "", false
}

// way is one way of placing a file.
type way struct {
	name   string
	ladder mover.PlaceMethod
	// apart puts the download on another filesystem than the library.
	apart bool
}

var ways = []way{
	{name: "copy", ladder: mover.PlaceCopy},
	{name: "hardlink", ladder: mover.PlaceHardlink},
	{name: "reflink", ladder: mover.PlaceReflink},
	{name: "move", ladder: mover.PlaceMove},
	{name: "move to another disk", ladder: mover.PlaceMove, apart: true},
}

// Run stops the pipeline's import everywhere, in every way of placing, started by a job and by hand.
func Run(t *testing.T, pipeline Pipeline) {
	RunByJob(t, pipeline)
	RunByHand(t, pipeline)
}

// RunByJob is Run for the import a job places on its own.
func RunByJob(t *testing.T, pipeline Pipeline) { runWays(t, pipeline, false) }

// RunByHand is Run for a unit a person commits.
func RunByHand(t *testing.T, pipeline Pipeline) { runWays(t, pipeline, true) }

func runWays(t *testing.T, pipeline Pipeline, byHand bool) {
	started := " by the job"
	if byHand {
		started = " by hand"
	}
	for _, one := range ways {
		t.Run(one.name+started, func(t *testing.T) {
			t.Parallel()
			(&scenario{pipeline: pipeline, way: one, byHand: byHand}).run(t)
		})
	}
}

type scenario struct {
	pipeline Pipeline
	way      way
	byHand   bool
}

func (s *scenario) run(t *testing.T) {
	first := s.open(t, s.emptyStop(t))
	if s.pipeline.Prepare != nil {
		s.pipeline.Prepare(t, first.World)
	}
	if s.byHand {
		if err := first.importAll(t.Context(), t, true); err != nil {
			t.Fatal(err)
		}
	}
	before := first.state(t)
	stops := first.recorder.during(func() { first.place(t) })
	placed := first.state(t)
	inLibrary := 0
	for file := range placed.Files {
		if strings.HasPrefix(file, LibraryRoot+"/") {
			inLibrary++
		}
	}
	want := s.pipeline.Placed
	if s.byHand {
		want = cmp.Or(s.pipeline.PlacedByHand, want)
	}
	if inLibrary != want || t.Failed() {
		t.Fatalf("an import without a stop: files %q, units %q; want %d files placed", slices.Sorted(maps.Keys(placed.Files)), placed.Units, want)
	}
	first.revert(t)
	reverted := first.state(t)
	first.close()

	halfway := 0
	var lastRecovery []stop
	var placing []int
	library := func(one state) state { return one.library(before, reverted) }
	for index, stopped := range stops {
		name := fmt.Sprintf("stop %d of %d", index+1, len(stops))
		process := s.open(t, stopped)
		left := process.journalled(t)
		recovery := process.recorder.during(func() { process.recover(t) })
		if left > 0 {
			halfway++
			placing = append(placing, index)
			if *everyStop {
				s.stopAgain(t, name, recovery, library, before)
			}
			lastRecovery = recovery
		}
		if got := library(process.state(t)); !reflect.DeepEqual(got, library(before)) && !reflect.DeepEqual(got, library(placed)) {
			t.Errorf("%s, taken back: %s", name, differing(got, library(before)))
		}
		if open := process.journalled(t); open != 0 {
			t.Errorf("%s: %d journal lines left after taking back", name, open)
		}
		if !process.finished(t) {
			process.place(t)
		}
		if got := process.state(t); !reflect.DeepEqual(got, placed) {
			t.Errorf("%s, imported again: %s", name, differing(got, placed))
		}
		process.revert(t)
		if got := process.state(t); !reflect.DeepEqual(got, reverted) {
			t.Errorf("%s, imported again and reverted: %s", name, differing(got, reverted))
		}
		process.close()
		if t.Failed() {
			break
		}
	}
	// The last stop before the decision leaves the most to take back.
	s.stopAgain(t, "the last stop", lastRecovery, library, before)
	if !*everyStop && len(placing) > 3 {
		placing = []int{placing[0], placing[len(placing)/2], placing[len(placing)-1]}
	}
	for _, position := range placing {
		s.cancelAt(t, stops[0], position, placed)
	}
	if halfway < want {
		t.Errorf("only %d of %d stops met files being placed", halfway, len(stops))
	}
	t.Logf("%d stops, %d while placing, %d in the last taking back", len(stops), halfway, len(lastRecovery))
}

// cancelAt shuts the process down in order at one step of the import, which then ends on its own, and starts the next one.
func (s *scenario) cancelAt(t *testing.T, start stop, position int, placed state) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	process := s.open(t, start)
	process.recorder.reached = func(reached int) {
		if reached == position {
			cancel()
		}
	}
	ended := process.recorder.during(func() { _ = process.placeUnder(ctx, t) })
	process.close()
	process = s.open(t, ended[len(ended)-1])
	defer process.close()
	// Nothing takes back ahead of the import here: it does so itself.
	if !process.finished(t) {
		process.place(t)
	}
	if got := process.state(t); !reflect.DeepEqual(got, placed) {
		t.Errorf("shut down at step %d, imported again: %s", position+1, differing(got, placed))
	}
}

// stopAgain stops the taking back itself at each of its steps.
func (s *scenario) stopAgain(t *testing.T, name string, recovery []stop, library func(state) state, before state) {
	t.Helper()
	for index, stopped := range recovery {
		process := s.open(t, stopped)
		process.recover(t)
		if got := library(process.state(t)); !reflect.DeepEqual(got, library(before)) {
			t.Errorf("%s, stopped again at step %d of taking back: %s", name, index+1, differing(got, library(before)))
		}
		if open := process.journalled(t); open != 0 {
			t.Errorf("%s, stopped again at step %d of taking back: %d journal lines left", name, index+1, open)
		}
		process.close()
	}
}

// finished says nothing is left to import: the session closed with its units decided.
func (p *process) finished(t testing.TB) bool {
	t.Helper()
	done, err := p.sessions.List(t.Context(), library.ImportDone, true)
	if err != nil {
		t.Fatal(err)
	}
	units := p.units(t)
	return len(done) > 0 && !slices.ContainsFunc(units, func(unit library.Unit) bool { return unit.Decision == library.UnitQueue })
}

// emptyStop is the download on disk beside an empty library.
func (s *scenario) emptyStop(t testing.TB) stop {
	disk := fsx.NewMem(clock.NewFake(now))
	disk.SetRenameSupported(!s.way.apart)
	disk.SetHardlinkSupported(!s.way.apart)
	disk.SetReflinkSupported(!s.way.apart)
	if err := disk.MkdirAll(LibraryRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range s.pipeline.Files {
		absolute := path.Join(SourceRoot, s.pipeline.Folder, name)
		if err := disk.MkdirAll(path.Dir(absolute), 0o755); err != nil {
			t.Fatal(err)
		}
		// A file below the floor is no media.
		writeFile(t, disk, absolute, []byte(content+strings.Repeat(".", max(0, cmp.Or(s.pipeline.FloorBytes, inspect.DefaultMediaSizeFloorBytes)-len(content)))))
	}
	seeded := filepath.Join(t.TempDir(), "library.db")
	storetest.Seed(t, "library", seeded)
	return stop{disk: disk, database: readFile(t, seeded)}
}

// process is one start over what a stop left.
type process struct {
	World
	scenario *scenario
	recorder *recorder
	disk     *fsx.Mem
	journal  *journal.Journal
	sessions library.ImportSessions
	importer batch.Importer
}

func (s *scenario) open(t testing.TB, from stop) *process {
	t.Helper()
	file := filepath.Join(t.TempDir(), "library.db")
	writeFile(t, fsx.NewOS(), file, from.database)
	if len(from.log) > 0 {
		writeFile(t, fsx.NewOS(), file+"-wal", from.log)
	}
	disk := from.disk.Clone(clock.NewFake(now))
	recording := newRecorder(t, disk, file)
	ticking := markedClock{Fake: clock.NewFake(now), recorder: recording}
	opened, err := store.Open(t.Context(), ticking, store.Config{Name: "library", Path: file, Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatalf("open the library: %v", err)
	}
	world := World{
		Store: opened, FS: recordedFS{Mem: disk, recorder: recording}, Clock: ticking,
		Ladder: func() []mover.PlaceMethod { return []mover.PlaceMethod{s.way.ladder} },
	}
	return &process{
		World: world, scenario: s, recorder: recording, disk: disk, sessions: library.NewImportSessions(opened),
		importer: s.pipeline.Importer(t, world),
		journal: journal.New(journal.Config{
			FS: world.FS, Placings: library.NewPlacings(opened), Clock: ticking, Logger: slog.New(slog.DiscardHandler),
			Roots:     func() []journal.Root { return []journal.Root{{ID: RootID, Path: LibraryRoot}} },
			Reachable: func(context.Context, int64) bool { return true },
		}),
	}
}

func (p *process) close() { _ = p.Store.Close() }

func (p *process) recover(t testing.TB) {
	t.Helper()
	if err := p.journal.Recover(t.Context()); err != nil {
		t.Errorf("take back: %v", err)
	}
}

// place imports the download the scenario's way.
func (p *process) place(t testing.TB) {
	t.Helper()
	if err := p.placeUnder(t.Context(), t); err != nil {
		t.Errorf("import: %v", err)
	}
}

func (p *process) placeUnder(ctx context.Context, t testing.TB) error {
	t.Helper()
	if !p.scenario.byHand {
		return p.importAll(ctx, t, false)
	}
	queued := 0
	for _, unit := range p.units(t) {
		if unit.Decision != library.UnitQueue {
			continue
		}
		queued++
		committer := importjob.NewManualCommitter(p.FS, p.sessions, library.NewPacks(p.Store), func(int64) batch.Importer { return p.importer }).
			WithJournal(p.journal)
		var err error
		if named := p.scenario.pipeline.Named; named != (batch.Named{}) {
			_, err = committer.CommitHeldAs(ctx, unit.ID, named.Provider, named.ExternalID)
		} else {
			_, err = committer.CommitHeld(ctx, unit.ID)
		}
		if err != nil {
			return err
		}
	}
	if queued == 0 {
		return errors.New("no unit is held")
	}
	return nil
}

func (p *process) importAll(ctx context.Context, t testing.TB, preview bool) error {
	t.Helper()
	category := CategoryID
	payload, err := json.Marshal(importjob.Payload{
		SourcePath: SourceRoot, Origin: library.ImportOriginManual, CategoryID: &category, Preview: preview,
	})
	if err != nil {
		t.Fatal(err)
	}
	mediaType := p.scenario.pipeline.MediaType
	job := importjob.NewJob(importjob.Config{
		FS: p.FS, Sessions: p.sessions, Policy: policy{}, Packs: library.NewPacks(p.Store), Journal: p.journal,
		Importers: map[string]batch.Importer{mediaType: p.importer}, MediaTypeOf: func(int64) string { return mediaType }, Unassigned: mediaType,
		Clock: p.Clock, Logger: slog.New(slog.DiscardHandler),
	})
	return job.Run(ctx, jobs.Job{ID: 1, Type: importjob.JobType, Payload: payload, MaxAttempts: 3})
}

func (p *process) units(t testing.TB) []library.Unit {
	t.Helper()
	sessions, err := p.sessions.List(t.Context(), "", true)
	if err != nil {
		t.Fatal(err)
	}
	var units []library.Unit
	for _, session := range sessions {
		held, err := p.sessions.ListUnits(t.Context(), session.ID)
		if err != nil {
			t.Fatal(err)
		}
		units = append(units, held...)
	}
	return units
}

func (p *process) revert(t testing.TB) {
	t.Helper()
	sessions, err := p.sessions.List(t.Context(), "", true)
	if err != nil {
		t.Fatal(err)
	}
	reverting := library.NewImportRevert(p.sessions, library.NewPhysical(p.Store), library.NewIdentity(p.Store),
		library.NewRecycleBin(p.Store, p.FS, p.Clock), func(int64) (string, bool) { return LibraryRoot, true })
	for _, session := range sessions {
		if _, err := reverting.Revert(t.Context(), session.ID, library.Recycling{Retain: time.Hour}, 200); err != nil {
			t.Errorf("revert: %v", err)
		}
	}
}

func (p *process) journalled(t testing.TB) int {
	t.Helper()
	files, made, err := library.NewPlacings(p.Store).List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return len(files) + len(made)
}

// state is what a person finds: the files with their bytes, the catalogue's paths and how much of everything it holds.
type state struct {
	Files map[string]string
	Paths []string
	Rows  map[string]int
	// Items is what the library says it has and wants.
	Items []string
	Units []string
}

// bookkeeping are the tables that only grow or are laid out by chance: nothing a person sees hangs on their row count.
var bookkeeping = map[string]bool{"change_seq": true, "id_high_water": true, "work_change": true, "work_gone": true, "schema_migration": true}

func skipped(table string) bool {
	return bookkeeping[table] || strings.HasPrefix(table, "title_search_") && table != "title_search_content"
}

// takenBack are the tables that must be as they were before the import, whatever a revert keeps.
var takenBack = map[string]bool{
	"work": true, "edition": true, "media_object": true, "library_path": true, "work_file": true, "desired_item": true, "desired_item_file": true,
}

// library is the state without the session's own record, which a stop leaves begun, and without the providers' facts a
// revert keeps too (a studio, an author).
func (s state) library(before, reverted state) state {
	s.Units, s.Rows = nil, maps.Clone(s.Rows)
	maps.DeleteFunc(s.Rows, func(table string, _ int) bool {
		return strings.HasPrefix(table, "import_") || !takenBack[table] && reverted.Rows[table] != before.Rows[table]
	})
	return s
}

func (p *process) state(t testing.TB) state {
	t.Helper()
	found := state{Files: map[string]string{}, Rows: map[string]int{}}
	for _, root := range []string{SourceRoot, LibraryRoot} {
		p.walk(t, root, found.Files)
	}
	query := func(statement string, each func(scan func(...any) error) error) {
		rows, err := p.Store.Read().QueryContext(t.Context(), statement)
		if err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			if err := each(rows.Scan); err != nil {
				t.Fatalf("%s: %v", statement, err)
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	lines := func(statement string) (all []string) {
		query(statement, func(scan func(...any) error) error {
			var one string
			err := scan(&one)
			all = append(all, one)
			return err
		})
		return all
	}
	found.Paths = lines("SELECT rel_path || CASE WHEN missing_since IS NULL THEN '' ELSE ' (missing)' END FROM library_path ORDER BY rel_path")
	found.Items = lines("SELECT state || ' ' || present_count || ' ' || monitored FROM desired_item ORDER BY 1")
	found.Units = lines("SELECT decision || ' ' || (work_id IS NOT NULL) || ' ' || COALESCE(reason, '') FROM import_unit ORDER BY id")
	tables := lines("SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' AND sql NOT LIKE 'CREATE VIRTUAL%' ORDER BY name")
	for _, table := range tables {
		if skipped(table) {
			continue
		}
		query(`SELECT COUNT(*) FROM "`+table+`"`, func(scan func(...any) error) error {
			var count int
			err := scan(&count)
			if count > 0 {
				found.Rows[table] = count
			}
			return err
		})
	}
	return found
}

func (p *process) walk(t testing.TB, directory string, files map[string]string) {
	entries, err := p.disk.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		absolute := path.Join(directory, entry.Name)
		if entry.IsDir {
			p.walk(t, absolute, files)
			continue
		}
		// A copy cut off half-way is the library scan's to sweep, once it is old enough to be nobody's.
		if strings.HasPrefix(entry.Name, fsx.MoveTempPrefix) {
			continue
		}
		file, err := p.disk.Open(absolute)
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(file)
		if err != nil {
			t.Fatal(err)
		}
		files[absolute] = string(content)
	}
}

// differing names only what two states disagree on.
func differing(got, want state) string {
	var lines []string
	for _, name := range slices.Sorted(maps.Keys(merged(got.Files, want.Files))) {
		if got.Files[name] != want.Files[name] {
			lines = append(lines, fmt.Sprintf("file %s holds %d bytes, want %d", name, len(got.Files[name]), len(want.Files[name])))
		}
	}
	for _, table := range slices.Sorted(maps.Keys(merged(got.Rows, want.Rows))) {
		if got.Rows[table] != want.Rows[table] {
			lines = append(lines, fmt.Sprintf("%s has %d rows, want %d", table, got.Rows[table], want.Rows[table]))
		}
	}
	if !slices.Equal(got.Paths, want.Paths) {
		lines = append(lines, fmt.Sprintf("paths %q, want %q", got.Paths, want.Paths))
	}
	if !slices.Equal(got.Items, want.Items) {
		lines = append(lines, fmt.Sprintf("items %q, want %q", got.Items, want.Items))
	}
	if !slices.Equal(got.Units, want.Units) {
		lines = append(lines, fmt.Sprintf("units %q, want %q", got.Units, want.Units))
	}
	return strings.Join(lines, "; ")
}

func merged[V any](a, b map[string]V) map[string]V {
	all := maps.Clone(a)
	maps.Copy(all, b)
	return all
}
