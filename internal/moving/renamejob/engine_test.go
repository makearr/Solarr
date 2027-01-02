package renamejob_test

import (
	"context"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/moving/moverjob"
	"github.com/makearr/Solarr/internal/moving/renamejob"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/migrations"
)

const rootPath = "/media/tv"

type listedFiles struct {
	files    []library.RenameFile
	askedFor []int64
}

func (l *listedFiles) RenameFilesOnRoot(_ context.Context, _, _, workID int64) ([]library.RenameFile, error) {
	l.askedFor = append(l.askedFor, workID)
	return l.files, nil
}

// namesByID is a media type that names each file as the test says, and says which works it was asked about.
type namesByID struct {
	names map[int64]string
	works []int64
}

func (n *namesByID) NameFiles(_ context.Context, _ settings.Category, workID int64, files []renamejob.File) ([]renamejob.Named, error) {
	n.works = append(n.works, workID)
	var named []renamejob.Named
	for _, file := range files {
		if name, ok := n.names[file.MediaObjectID]; ok {
			named = append(named, renamejob.Named{MediaObjectID: file.MediaObjectID, RelPath: name})
		}
	}
	return named, nil
}

type recordedJobs struct {
	created int
	job     library.NewMoveJob
	items   []library.NewMoveItem
}

func (r *recordedJobs) Create(_ context.Context, job library.NewMoveJob) (int64, error) {
	r.created++
	r.job = job
	return 7, nil
}

func (r *recordedJobs) AddItems(_ context.Context, _ int64, items []library.NewMoveItem) error {
	r.items = append(r.items, items...)
	return nil
}

func onDisk(t *testing.T, fsys *fsx.Mem, rels ...string) {
	t.Helper()
	for _, rel := range rels {
		abs := path.Join(rootPath, rel)
		if err := fsys.MkdirAll(path.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		writer, err := fsys.Create(abs)
		if err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func listed(id, workID int64, rel string) library.RenameFile {
	return library.RenameFile{
		FileOnRoot: library.FileOnRoot{MediaObjectID: id, RelPath: rel, SizeBytes: 10},
		Works:      []library.RenameWork{{WorkID: workID, MediaRefs: []string{"s01:e01"}}},
	}
}

func newQueue(t *testing.T) *jobs.Queue {
	t.Helper()
	directory := t.TempDir()
	backups := filepath.Join(directory, "backups")
	if err := os.MkdirAll(backups, 0o755); err != nil {
		t.Fatal(err)
	}
	fake := clock.NewFakeAtEpoch()
	opened, err := storetest.Open(t, fake, store.Config{Name: "jobs", Path: filepath.Join(directory, "jobs.db"), Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	owner, err := migrations.Jobs()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(t.Context(), opened, backups, owner); err != nil {
		t.Fatal(err)
	}
	registry := jobs.NewRegistry()
	registry.MustRegister(moverjob.Definition)
	return jobs.NewQueue(opened, fake, registry, jobs.NoJitter)
}

func engine(t *testing.T, fsys *fsx.Mem, files *listedFiles, recorded *recordedJobs) renamejob.Engine {
	return renamejob.Engine{
		Config: renamejob.Config{
			Roots:    roots{1: {ID: 1, Path: rootPath, Online: true, Writable: true, FSID: "fs"}},
			MoveJobs: recorded, Queue: newQueue(t), Clock: clock.NewFakeAtEpoch(),
		},
		Files: files, FS: fsys,
	}
}

// One series' episode, its subtitle, nfo and thumbnail beside it, and the season and series folders' own files:
// renaming the series folder moves all of them, and only the episode is a move of its own (user, 2026-10-23).
func TestEngine_MovesWhatIsBesideAFileAndItsFoldersFiles(t *testing.T) {
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	onDisk(t, fsys,
		"Show/Season 1/Show - S01E01.mkv", "Show/Season 1/Show - S01E01.en.srt", "Show/Season 1/Show - S01E01.nfo",
		"Show/Season 1/Show - S01E01-thumb.jpg", "Show/Season 1/folder.jpg", "Show/tvshow.nfo", "Show/poster.jpg",
	)
	files := &listedFiles{files: []library.RenameFile{listed(1, 5, "Show/Season 1/Show - S01E01.mkv")}}
	namer := &namesByID{names: map[int64]string{1: "Show (2005)/Season 01/Show (2005) - S01E01 - Pilot.mkv"}}
	recorded := &recordedJobs{}

	plan, jobID, _, err := engine(t, fsys, files, recorded).Start(t.Context(), namer, settings.Category{ID: 3}, 1, 0, false)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if jobID != 7 || len(plan.Moves) != 1 || len(recorded.items) != 1 {
		t.Fatalf("job %d, %d moves, %d items; want one item in job 7", jobID, len(plan.Moves), len(recorded.items))
	}
	want := []library.MoveCompanion{
		{SourceRelPath: "Show/Season 1/Show - S01E01-thumb.jpg", DestRelPath: "Show (2005)/Season 01/Show (2005) - S01E01 - Pilot-thumb.jpg"},
		{SourceRelPath: "Show/Season 1/Show - S01E01.en.srt", DestRelPath: "Show (2005)/Season 01/Show (2005) - S01E01 - Pilot.en.srt"},
		{SourceRelPath: "Show/Season 1/Show - S01E01.nfo", DestRelPath: "Show (2005)/Season 01/Show (2005) - S01E01 - Pilot.nfo"},
		{SourceRelPath: "Show/Season 1/folder.jpg", DestRelPath: "Show (2005)/Season 01/folder.jpg"},
		{SourceRelPath: "Show/poster.jpg", DestRelPath: "Show (2005)/poster.jpg"},
		{SourceRelPath: "Show/tvshow.nfo", DestRelPath: "Show (2005)/tvshow.nfo"},
	}
	got := recorded.items[0].Companions
	slices.SortFunc(got, func(a, b library.MoveCompanion) int { return compare(a.SourceRelPath, b.SourceRelPath) })
	if !reflect.DeepEqual(got, want) {
		t.Errorf("companions = %+v\nwant %+v", got, want)
	}
	if !reflect.DeepEqual(namer.works, []int64{5}) || !reflect.DeepEqual(files.askedFor, []int64{0}) {
		t.Errorf("namer asked about %v, files listed for %v; want work 5, the whole root", namer.works, files.askedFor)
	}
}

// A folder that keeps a media file the rename does not move keeps its own files too; another media file is never a
// companion, and a companion named like a longer name belongs to that file.
func TestEngine_LeavesAFoldersFilesWhereMediaStays(t *testing.T) {
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	onDisk(t, fsys,
		"Album/Song.flac", "Album/Song.lrc", "Album/Song-remix.flac", "Album/Song-remix.lrc", "Album/cover.jpg",
	)
	files := &listedFiles{files: []library.RenameFile{listed(1, 5, "Album/Song.flac")}}
	namer := &namesByID{names: map[int64]string{1: "Artist/Album (2001)/01 - Song.flac"}}

	plan, _, _, err := engine(t, fsys, files, &recordedJobs{}).Start(t.Context(), namer, settings.Category{ID: 3}, 1, 0, true)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	want := []mover.Companion{{SourceRelPath: "Album/Song.lrc", DestRelPath: "Artist/Album (2001)/01 - Song.lrc"}}
	if len(plan.Moves) != 1 || !reflect.DeepEqual(plan.Moves[0].Companions, want) {
		t.Errorf("moves = %+v, want the song with its lyrics only", plan.Moves)
	}
}

// A file two works hold is named by neither, and the plan says why; nothing else changing means no job.
func TestEngine_RefusesAFileTwoWorksHold(t *testing.T) {
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	shared := listed(1, 5, "Show/Season 1/Crossover.mkv")
	shared.Works = append(shared.Works, library.RenameWork{WorkID: 6, MediaRefs: []string{"s02:e03"}})
	files := &listedFiles{files: []library.RenameFile{shared}}
	namer := &namesByID{names: map[int64]string{1: "Elsewhere.mkv"}}
	recorded := &recordedJobs{}

	plan, jobID, _, err := engine(t, fsys, files, recorded).Start(t.Context(), namer, settings.Category{ID: 3}, 1, 0, false)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	want := []mover.RefusedFile{{MediaObjectID: 1, SourceRelPath: "Show/Season 1/Crossover.mkv", Reason: "held by two works; left where it is"}}
	if jobID != 0 || recorded.created != 0 || len(namer.works) != 0 || !reflect.DeepEqual(plan.Refused, want) {
		t.Errorf("job %d, %d created, namer asked %v, refused %+v; want nothing started and the shared file named", jobID, recorded.created, namer.works, plan.Refused)
	}
}

func compare(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// A work going to another library moves to the target's root under the target's names, everything beside it and its
// folders' own files along, even where the name stays the same; a copy keeps its sources (plan 10-libraries L3).
func TestEngine_MovesAWorkToAnotherLibrarysRoot(t *testing.T) {
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	onDisk(t, fsys, "Show/Season 1/Show - S01E01.mkv", "Show/Season 1/Show - S01E01.en.srt", "Show/Season 1/Show - S01E02.mkv", "Show/tvshow.nfo")
	files := &listedFiles{files: []library.RenameFile{listed(1, 5, "Show/Season 1/Show - S01E01.mkv"), listed(2, 5, "Show/Season 1/Show - S01E02.mkv")}}
	namer := &namesByID{names: map[int64]string{1: "Show/Season 1/Show - S01E01 - Pilot.mkv"}}
	recorded := &recordedJobs{}
	free := int64(1 << 40)
	moving := engine(t, fsys, files, recorded)
	moving.Roots = roots{
		1: {ID: 1, Path: rootPath, Online: true, Writable: true, FSID: "fs"},
		2: {ID: 2, Path: "/media/anime", Online: true, Writable: true, FSID: "fs", FreeBytes: &free},
	}

	plan, jobID, _, err := moving.StartLibraryMove(t.Context(), namer, renamejob.LibraryMove{
		WorkID: 5, Source: settings.Category{ID: 3}, Target: settings.Category{ID: 4}, SourceRoots: []int64{1}, DestRoot: 2, Copy: true,
	}, false)
	if err != nil {
		t.Fatalf("StartLibraryMove: %v", err)
	}
	if jobID != 7 || len(plan.Refused) != 0 || plan.Reason != mover.ReasonCategory {
		t.Fatalf("job %d, refused %+v, reason %s; want job 7 of reason CATEGORY", jobID, plan.Refused, plan.Reason)
	}
	got := map[string]library.NewMoveItem{}
	for _, item := range recorded.items {
		slices.SortFunc(item.Companions, func(a, b library.MoveCompanion) int { return compare(a.SourceRelPath, b.SourceRelPath) })
		got[item.DestRelPath] = item
	}
	want := map[string]library.NewMoveItem{
		"Show/Season 1/Show - S01E01 - Pilot.mkv": {MediaObjectID: 1, AffinityKey: "work:5", DestRootID: 2, DestRelPath: "Show/Season 1/Show - S01E01 - Pilot.mkv",
			Bytes: 10, KeepSource: true, SourceRootID: 1, SourceRelPath: "Show/Season 1/Show - S01E01.mkv", Companions: []library.MoveCompanion{
				{SourceRelPath: "Show/Season 1/Show - S01E01.en.srt", DestRelPath: "Show/Season 1/Show - S01E01 - Pilot.en.srt"},
				{SourceRelPath: "Show/tvshow.nfo", DestRelPath: "Show/tvshow.nfo"},
			}},
		"Show/Season 1/Show - S01E02.mkv": {MediaObjectID: 2, AffinityKey: "work:5", DestRootID: 2, DestRelPath: "Show/Season 1/Show - S01E02.mkv",
			Bytes: 10, KeepSource: true, SourceRootID: 1, SourceRelPath: "Show/Season 1/Show - S01E02.mkv"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("items = %+v\nwant %+v", got, want)
	}
}

// A move back puts each file where it was, companions with it, as one job of the library it returns to, its change kept.
func TestEngine_StartReturnPutsFilesBackAsOneJobWithItsChange(t *testing.T) {
	recorded := &recordedJobs{}
	free := int64(1 << 40)
	moving := engine(t, fsx.NewMem(clock.NewFakeAtEpoch()), &listedFiles{}, recorded)
	moving.Roots = roots{
		1: {ID: 1, Path: rootPath, Online: true, Writable: true, FSID: "fs", FreeBytes: &free},
		2: {ID: 2, Path: "/media/other", Online: true, Writable: true, FSID: "fs", FreeBytes: &free},
	}
	back := []mover.FileToMove{{
		MediaObjectID: 1, SourceRootFolderID: 2, SourceRelPath: "Film/a.mkv", SizeBytes: 10, AffinityKey: "work:5",
		DestRootFolderID: 1, DestRelPath: "Films/Film (2001)/a.mkv", Companions: []mover.Companion{{SourceRelPath: "Film/a.srt", DestRelPath: "Films/Film (2001)/a.srt"}},
	}}
	plan, jobID, err := moving.StartFiles(t.Context(), back, 3, `{"move_back_of":4}`, false)
	if err != nil || jobID != 7 || len(plan.Refused) != 0 {
		t.Fatalf("StartFiles = job %d, refused %+v, %v; want job 7", jobID, plan.Refused, err)
	}
	category := int64(3)
	wantJob := library.NewMoveJob{Reason: "CATEGORY", FilesTotal: 1, BytesTotal: 10, CreatedAt: clock.NewFakeAtEpoch().Now().Unix(), CategoryID: &category, LibraryChange: `{"move_back_of":4}`}
	if !reflect.DeepEqual(recorded.job, wantJob) {
		t.Errorf("job = %+v, want %+v", recorded.job, wantJob)
	}
	wantItems := []library.NewMoveItem{{
		MediaObjectID: 1, AffinityKey: "work:5", DestRootID: 1, DestRelPath: "Films/Film (2001)/a.mkv", Bytes: 10,
		SourceRootID: 2, SourceRelPath: "Film/a.mkv", Companions: []library.MoveCompanion{{SourceRelPath: "Film/a.srt", DestRelPath: "Films/Film (2001)/a.srt"}},
	}}
	if !reflect.DeepEqual(recorded.items, wantItems) {
		t.Errorf("items = %+v\nwant %+v", recorded.items, wantItems)
	}

	recorded.created = 0
	moving.Roots = roots{1: {ID: 1, Path: rootPath, Online: false, FSID: "fs"}, 2: {ID: 2, Path: "/media/other", Online: true, Writable: true, FSID: "fs"}}
	plan, jobID, err = moving.StartFiles(t.Context(), back, 3, "", false)
	if err != nil || jobID != 0 || len(plan.Refused) == 0 || recorded.created != 0 {
		t.Errorf("to an offline root: job %d, refused %+v, %v, %d created; want it refused and nothing started", jobID, plan.Refused, err, recorded.created)
	}
}

type listedWithLinks struct {
	listedFiles
	linked []library.RenameFile
}

func (l *listedWithLinks) RenameLinkedFilesOnRoot(context.Context, int64, int64, int64) ([]library.RenameFile, error) {
	return l.linked, nil
}

// A crossover file lives at one path per series: the primary follows the first series' naming and the further path
// the second's, each as a move of its own path (plan 05 T23).
func TestEngine_RenamesBothPathsOfASharedFileEachByItsOwnSeries(t *testing.T) {
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	onDisk(t, fsys, "Show A/Crossover.mkv", "Show B/Crossover.mkv")
	primary := listed(1, 5, "Show A/Crossover.mkv")
	further := listed(1, 6, "Show B/Crossover.mkv")
	files := &listedWithLinks{listedFiles: listedFiles{files: []library.RenameFile{primary}}, linked: []library.RenameFile{further}}
	byWork := map[int64]string{5: "Show A/Season 1/Crossover.mkv", 6: "Show B/Season 2/Crossover.mkv"}
	namer := renamerByWork(byWork)
	recorded := &recordedJobs{}
	e := engine(t, fsys, &files.listedFiles, recorded)
	e.Files = files

	plan, jobID, _, err := e.Start(t.Context(), namer, settings.Category{ID: 3}, 1, 0, false)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	var got [][2]string
	for _, item := range recorded.items {
		got = append(got, [2]string{item.SourceRelPath, item.DestRelPath})
	}
	slices.SortFunc(got, func(a, b [2]string) int { return compare(a[0], b[0]) })
	want := [][2]string{
		{"Show A/Crossover.mkv", "Show A/Season 1/Crossover.mkv"},
		{"Show B/Crossover.mkv", "Show B/Season 2/Crossover.mkv"},
	}
	if jobID == 0 || recorded.created != 2 || len(plan.Moves) != 2 || !reflect.DeepEqual(got, want) {
		t.Errorf("job %d, %d created, %d moves, items %v; want both paths moved as two jobs: %v", jobID, recorded.created, len(plan.Moves), got, want)
	}
}

// renamerByWork names every file by the work asked, as a series' own naming does.
type renamerByWork map[int64]string

func (n renamerByWork) NameFiles(_ context.Context, _ settings.Category, workID int64, files []renamejob.File) ([]renamejob.Named, error) {
	var named []renamejob.Named
	for _, file := range files {
		named = append(named, renamejob.Named{MediaObjectID: file.MediaObjectID, RelPath: n[workID]})
	}
	return named, nil
}

// A file named with a number beside the file that holds its name is named already; once that name is free it takes it.
func TestEngine_ANumberedFileIsNotRenamedWhileItsNameIsHeld(t *testing.T) {
	for name, held := range map[string]bool{"name held": true, "name free": false} {
		t.Run(name, func(t *testing.T) {
			fsys := fsx.NewMem(clock.NewFakeAtEpoch())
			onDisk(t, fsys, "Show/Show - S01E01 (1).mkv")
			if held {
				onDisk(t, fsys, "Show/Show - S01E01.mkv")
			}
			recorded := &recordedJobs{}
			files := &listedFiles{files: []library.RenameFile{listed(1, 5, "Show/Show - S01E01 (1).mkv")}}
			namer := &namesByID{names: map[int64]string{1: "Show/Show - S01E01.mkv"}}
			plan, _, _, err := engine(t, fsys, files, recorded).Start(t.Context(), namer, settings.Category{ID: 1}, 1, 5, false)
			if err != nil {
				t.Fatal(err)
			}
			want := 1
			if held {
				want = 0
			}
			if len(plan.Moves) != want {
				t.Errorf("moves = %+v, want %d", plan.Moves, want)
			}
		})
	}
}
