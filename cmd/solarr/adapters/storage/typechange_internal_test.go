package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/migrations"
)

// videoType is a media type of the test registry; placed records what PlaceFile was asked, refusing ids not in accepts.
type videoType struct {
	key     string
	video   bool
	adopts  bool
	accepts map[string]bool
	placed  *[]media.Placement
}

func (v videoType) Descriptor() media.Descriptor {
	return media.Descriptor{Key: media.Key(v.key), VideoFiles: v.video, AdoptsVideoWorks: v.adopts}
}

func (v videoType) PlaceFile(_ context.Context, _, _ int64, placement media.Placement, _ bool) (int64, int64, error) {
	*v.placed = append(*v.placed, placement)
	if !v.accepts[placement.Provider] {
		return 0, 0, errors.New("unknown provider")
	}
	return 9, 1, nil
}

func testRegistry(t *testing.T, placed *[]media.Placement) *media.Registry {
	t.Helper()
	registry, err := media.NewRegistry(
		videoType{key: "movie", video: true, accepts: map[string]bool{"good": true}, placed: placed},
		videoType{key: "adult", video: true, adopts: true, placed: placed},
		videoType{key: "music", placed: placed},
	)
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

// libraries is a settings cache with a film and a scenes library.
func libraries(t *testing.T) (*settings.Cache, settings.Category, settings.Category) {
	t.Helper()
	directory := t.TempDir()
	if err := os.MkdirAll(filepath.Join(directory, "backups"), 0o750); err != nil {
		t.Fatal(err)
	}
	opened, err := storetest.Open(t, clock.NewFakeAtEpoch(), store.Config{
		Name: "settings", Path: filepath.Join(directory, "settings.db"), Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	owner, err := migrations.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(t.Context(), opened, filepath.Join(directory, "backups"), owner); err != nil {
		t.Fatal(err)
	}
	cache, err := settings.NewCache(t.Context(), opened)
	if err != nil {
		t.Fatal(err)
	}
	films, err := cache.CreateCategory(t.Context(), "movie", "Films", 100)
	if err != nil {
		t.Fatal(err)
	}
	scenes, err := cache.CreateCategory(t.Context(), "adult", "Scenes", 100)
	if err != nil {
		t.Fatal(err)
	}
	return cache, films, scenes
}

type fakeTypeChangeJobs struct {
	jobs       map[int64]library.Job
	items      map[int64][]library.Item
	companions map[int64][]library.MoveCompanion
	changes    map[int64]string
}

func (f *fakeTypeChangeJobs) Get(_ context.Context, id int64) (library.Job, error) {
	job, found := f.jobs[id]
	if !found {
		return library.Job{}, sql.ErrNoRows
	}
	return job, nil
}

func (f *fakeTypeChangeJobs) ListItems(_ context.Context, jobID int64) ([]library.Item, error) {
	return f.items[jobID], nil
}

func (f *fakeTypeChangeJobs) Companions(_ context.Context, _, mediaObjectID int64) ([]library.MoveCompanion, error) {
	return f.companions[mediaObjectID], nil
}

func (f *fakeTypeChangeJobs) LibraryChange(_ context.Context, jobID int64) (string, error) {
	return f.changes[jobID], nil
}

func (f *fakeTypeChangeJobs) SetLibraryChange(_ context.Context, jobID int64, changeJSON string) error {
	f.changes[jobID] = changeJSON
	return nil
}

type fakeTypeChangeWorks struct{ calls []string }

func (f *fakeTypeChangeWorks) GiveUpFiles(_ context.Context, workID int64, ids []int64) error {
	f.calls = append(f.calls, "give up "+jsonOf(workID, ids))
	return nil
}

func (f *fakeTypeChangeWorks) RemoveWork(_ context.Context, workID int64, withFiles bool) (library.RemoveWorkResult, error) {
	f.calls = append(f.calls, "remove "+jsonOf(workID, withFiles))
	return library.RemoveWorkResult{WorkDeleted: true}, nil
}

func (f *fakeTypeChangeWorks) LetFilesGo(_ context.Context, ids []int64) ([]string, error) {
	f.calls = append(f.calls, "let go "+jsonOf(ids))
	return nil, nil
}

type fakeTypeChangeFiles struct {
	paths   map[int64]library.FileLocation
	entries []library.QueueEntry
}

func (f *fakeTypeChangeFiles) LiveLocation(_ context.Context, id int64) (library.FileLocation, bool, error) {
	location, found := f.paths[id]
	return location, found, nil
}

func (f *fakeTypeChangeFiles) Record(_ context.Context, entries []library.QueueEntry) error {
	f.entries = append(f.entries, entries...)
	return nil
}

func jsonOf(values ...any) string {
	encoded, _ := json.Marshal(values)
	return string(encoded)
}

func storedChange(t *testing.T, change libraryChange) string {
	t.Helper()
	encoded, err := json.Marshal(change)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func TestAdopts_OnlyAnAdoptingTypeTakesAnotherVideoType(t *testing.T) {
	registry := testRegistry(t, &[]media.Placement{})
	for _, check := range []struct {
		target, source string
		want           bool
	}{
		{"adult", "movie", true},
		{"adult", "adult", false},
		{"adult", "music", false},
		{"movie", "adult", false},
		{"adult", "unknown", false},
	} {
		if got := adopts(registry, settings.Category{MediaType: check.target}, check.source); got != check.want {
			t.Errorf("adopts(%s <- %s) = %v, want %v", check.target, check.source, got, check.want)
		}
	}
	if adopts(nil, settings.Category{MediaType: "adult"}, "movie") {
		t.Error("without a registry nothing is adopted")
	}
}

func TestTypeChangeSource_MovesTheWholeWorkOutOfItsOneLibrary(t *testing.T) {
	cache, films, scenes := libraries(t)
	snapshot := cache.Snapshot()
	inFilms := library.WorkDetail{CategoryIDs: []int64{films.ID}}
	for _, check := range []struct {
		name    string
		detail  library.WorkDetail
		request apiserver.LibraryMoveRequest
		want    string
	}{
		{"a move", inFilms, apiserver.LibraryMoveRequest{}, ""},
		{"from its library", inFilms, apiserver.LibraryMoveRequest{FromCategoryID: films.ID}, ""},
		{"a copy", inFilms, apiserver.LibraryMoveRequest{Copy: true}, "a work that changes type is moved, not copied"},
		{"in two libraries", library.WorkDetail{CategoryIDs: []int64{films.ID, 99}}, apiserver.LibraryMoveRequest{}, "it is in more than one library; remove it from the others first"},
		{"in none", library.WorkDetail{}, apiserver.LibraryMoveRequest{}, "it is in no library to leave"},
		{"from another library", inFilms, apiserver.LibraryMoveRequest{FromCategoryID: 99}, "it is in no library to leave"},
	} {
		source, refusal := typeChangeSource(snapshot, check.detail, scenes, check.request)
		if refusal != check.want {
			t.Errorf("%s: refusal %q, want %q", check.name, refusal, check.want)
		}
		if check.want == "" && source.ID != films.ID {
			t.Errorf("%s: source %d, want the film library %d", check.name, source.ID, films.ID)
		}
	}
}

func TestSettleTypeChange_TheWorkLeavesOnceEveryFileMovedAndTheFoldersAreRead(t *testing.T) {
	jobs := &fakeTypeChangeJobs{
		items: map[int64][]library.Item{1: {
			{MediaObjectID: 11, DestRootID: 5, DestRelPath: "Some Film (2001)/Some Film.mkv", State: library.MoveItemDone},
			{MediaObjectID: 12, DestRootID: 5, DestRelPath: "Some Film (2001)/Extra/Part Two.mkv", State: library.MoveItemDone},
		}},
		changes: map[int64]string{1: storedChange(t, libraryChange{WorkID: 7, FromCategoryID: 2, ToCategoryID: 3, TypeChange: &typeChange{Title: "Some Film"}})},
	}
	works := &fakeTypeChangeWorks{}
	var rescans []string
	move := LibraryMove{TypeChangeJobs: jobs, TypeChangeWorks: works, Rescan: func(_ context.Context, root, category int64, directories []string) error {
		rescans = append(rescans, jsonOf(root, category, directories))
		return nil
	}}
	if err := move.SettleTypeChange(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	if want := []string{"give up [7,[11,12]]", "remove [7,false]"}; !reflect.DeepEqual(works.calls, want) {
		t.Errorf("works = %v, want %v", works.calls, want)
	}
	if want := []string{`[5,3,["Some Film (2001)","Some Film (2001)/Extra"]]`}; !reflect.DeepEqual(rescans, want) {
		t.Errorf("rescans = %v, want %v", rescans, want)
	}
	settled, _, _ := move.storedChange(t.Context(), 1)
	if !settled.TypeChange.Settled {
		t.Error("the change is not marked settled")
	}

	works.calls, rescans = nil, nil
	if err := move.SettleTypeChange(t.Context(), 1); err != nil || works.calls != nil || rescans != nil {
		t.Errorf("settling again: %v, works %v, rescans %v; want nothing done", err, works.calls, rescans)
	}
}

func TestSettleTypeChange_AFileThatDidNotMoveKeepsTheWork(t *testing.T) {
	jobs := &fakeTypeChangeJobs{
		items: map[int64][]library.Item{1: {
			{MediaObjectID: 11, DestRootID: 5, DestRelPath: "a/x.mkv", State: library.MoveItemDone},
			{MediaObjectID: 12, DestRootID: 5, DestRelPath: "a/y.mkv", State: library.MoveItemFailed},
		}},
		changes: map[int64]string{1: storedChange(t, libraryChange{WorkID: 7, ToCategoryID: 3, TypeChange: &typeChange{}})},
	}
	works := &fakeTypeChangeWorks{}
	move := LibraryMove{TypeChangeJobs: jobs, TypeChangeWorks: works, Rescan: func(context.Context, int64, int64, []string) error { return nil }}
	if err := move.SettleTypeChange(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	if want := []string{"give up [7,[11]]"}; !reflect.DeepEqual(works.calls, want) {
		t.Errorf("works = %v, want %v", works.calls, want)
	}
}

func TestSettleTypeChange_AMoveBackFilesTheFilesAsTheWorkAgain(t *testing.T) {
	cache, films, scenes := libraries(t)
	var placed []media.Placement
	jobs := &fakeTypeChangeJobs{
		items: map[int64][]library.Item{2: {
			{MediaObjectID: 11, DestRootID: 4, DestRelPath: "Some Film (2001)/Some Film.mkv", State: library.MoveItemDone},
			{MediaObjectID: 12, DestRootID: 4, DestRelPath: "Some Film (2001)/b.mkv", State: library.MoveItemFailed},
		}},
		changes: map[int64]string{
			1: storedChange(t, libraryChange{WorkID: 7, FromCategoryID: films.ID, ToCategoryID: scenes.ID, TypeChange: &typeChange{
				Settled: true, MovedBackBy: 2, ExternalIDs: []externalID{{Provider: "bad", ExternalID: "1"}, {Provider: "good", ExternalID: "2"}},
			}}),
			2: storedChange(t, libraryChange{FromCategoryID: scenes.ID, ToCategoryID: films.ID, MoveBackOf: 1}),
		},
	}
	works, files := &fakeTypeChangeWorks{}, &fakeTypeChangeFiles{}
	var kept []int64
	move := LibraryMove{
		Registry: testRegistry(t, &placed), Settings: cache, Clock: clock.NewFakeAtEpoch(),
		TypeChangeJobs: jobs, TypeChangeWorks: works, TypeChangeFiles: files,
		KeepWork: func(_ context.Context, workID, _ int64) error { kept = append(kept, workID); return nil },
	}
	if err := move.SettleTypeChange(t.Context(), 2); err != nil {
		t.Fatal(err)
	}
	if want := []int64{9}; !reflect.DeepEqual(kept, want) {
		t.Errorf("kept works = %v, want the work the files were filed as (%v)", kept, want)
	}
	if want := []string{"let go [[11]]"}; !reflect.DeepEqual(works.calls, want) {
		t.Errorf("works = %v, want %v", works.calls, want)
	}
	if want := []library.QueueEntry{{MediaObjectID: 11, RootFolderID: 4, RelPath: "Some Film (2001)/Some Film.mkv", At: clock.NewFakeAtEpoch().Now().Unix()}}; !reflect.DeepEqual(files.entries, want) {
		t.Errorf("queued %+v, want %+v", files.entries, want)
	}
	if want := []media.Placement{{Provider: "bad", ExternalID: "1"}, {Provider: "good", ExternalID: "2"}}; !reflect.DeepEqual(placed, want) {
		t.Errorf("placed by %+v, want %+v", placed, want)
	}
}

func TestMoveBackRefusal(t *testing.T) {
	cache, films, scenes := libraries(t)
	jobs := &fakeTypeChangeJobs{jobs: map[int64]library.Job{
		20: {ID: 20, State: library.MoveJobDone}, 21: {ID: 21, State: library.MoveJobFailed},
	}}
	move := LibraryMove{Settings: cache, TypeChangeJobs: jobs}
	change := func(settled bool, by, from int64) libraryChange {
		return libraryChange{FromCategoryID: from, ToCategoryID: scenes.ID, TypeChange: &typeChange{Settled: settled, MovedBackBy: by}}
	}
	for _, check := range []struct {
		name   string
		change libraryChange
		found  bool
		want   string
	}{
		{"settled", change(true, 0, films.ID), true, ""},
		{"its move back failed", change(true, 21, films.ID), true, ""},
		{"no change", libraryChange{}, false, "it did not move a work into a library of another type"},
		{"a plain library move", libraryChange{FromCategoryID: films.ID}, true, "it did not move a work into a library of another type"},
		{"not finished", change(false, 0, films.ID), true, "it has not finished"},
		{"moved back", change(true, 20, films.ID), true, "it was moved back already"},
		{"library gone", change(true, 0, 999), true, "the library it came from is gone"},
	} {
		if got := move.moveBackRefusal(t.Context(), check.change, check.found); got != check.want {
			t.Errorf("%s: %q, want %q", check.name, got, check.want)
		}
	}
}

func TestReturnFiles_EachGoesBackWhereItWasWithTheCompanionsStillBesideIt(t *testing.T) {
	jobs := &fakeTypeChangeJobs{companions: map[int64][]library.MoveCompanion{
		11: {{SourceRelPath: "Film/a.srt", DestRelPath: "Film/a.srt"}, {SourceRelPath: "Film/old.nfo", DestRelPath: "Film/new.nfo"}},
		12: {{SourceRelPath: "Film/b.srt", DestRelPath: "Film/b.srt"}},
	}}
	files := &fakeTypeChangeFiles{paths: map[int64]library.FileLocation{
		11: {RootFolderID: 5, RelPath: "Film/a.mkv"},
		12: {RootFolderID: 5, RelPath: "Renamed/b.mkv"},
	}}
	item := func(id int64, rel string) library.Item {
		return library.Item{MediaObjectID: id, DestRootID: 5, DestRelPath: "Film/" + rel, Bytes: 3, SourceRootID: 1, SourceRelPath: "Films/" + rel}
	}
	moved := []library.Item{item(11, "a.mkv"), item(12, "b.mkv"), item(13, "c.mkv"), item(14, "d.mkv")}
	got, err := LibraryMove{TypeChangeJobs: jobs, TypeChangeFiles: files}.returnFiles(t.Context(), 1, 7, moved)
	if err != nil {
		t.Fatal(err)
	}
	want := []mover.FileToMove{
		{
			MediaObjectID: 11, SourceRootFolderID: 5, SourceRelPath: "Film/a.mkv", SizeBytes: 3, AffinityKey: "work:7",
			DestRootFolderID: 1, DestRelPath: "Films/a.mkv",
			Companions: []mover.Companion{{SourceRelPath: "Film/a.srt", DestRelPath: "Film/a.srt"}, {SourceRelPath: "Film/new.nfo", DestRelPath: "Film/old.nfo"}},
		},
		{MediaObjectID: 12, SourceRootFolderID: 5, SourceRelPath: "Renamed/b.mkv", SizeBytes: 3, AffinityKey: "work:7", DestRootFolderID: 1, DestRelPath: "Films/b.mkv"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("returnFiles =\n%+v\nwant\n%+v", got, want)
	}
}

func TestTypeChangeRow_OffersMoveBackOnceSettledAndNotMovedBack(t *testing.T) {
	failed := func(id int64) bool { return id == 21 }
	row := func(settled bool, by int64) string {
		return storedChange(t, libraryChange{FromCategoryID: 2, ToCategoryID: 3, TypeChange: &typeChange{Title: "Some Film", Settled: settled, MovedBackBy: by}})
	}
	for _, check := range []struct {
		stored string
		want   *apiserver.MoveJobTypeChange
		backOf int64
	}{
		{row(true, 0), &apiserver.MoveJobTypeChange{Title: "Some Film", FromCategoryID: 2, ToCategoryID: 3, Settled: true, CanMoveBack: true}, 0},
		{row(false, 0), &apiserver.MoveJobTypeChange{Title: "Some Film", FromCategoryID: 2, ToCategoryID: 3}, 0},
		{row(true, 20), &apiserver.MoveJobTypeChange{Title: "Some Film", FromCategoryID: 2, ToCategoryID: 3, Settled: true, MovedBackBy: 20}, 0},
		{row(true, 21), &apiserver.MoveJobTypeChange{Title: "Some Film", FromCategoryID: 2, ToCategoryID: 3, Settled: true, MovedBackBy: 21, CanMoveBack: true}, 0},
		{storedChange(t, libraryChange{MoveBackOf: 9}), nil, 9},
		{storedChange(t, libraryChange{WorkID: 4}), nil, 0},
		{"", nil, 0},
	} {
		got, backOf := typeChangeRow(check.stored, failed)
		if !reflect.DeepEqual(got, check.want) || backOf != check.backOf {
			t.Errorf("%s: %+v, %d; want %+v, %d", check.stored, got, backOf, check.want, check.backOf)
		}
	}
}

// A failed type change moved no file and changed no library yet: undoing it must not move the work's items back.
func TestUndoLibraryChange_LeavesATypeChangeAlone(t *testing.T) {
	directory := t.TempDir()
	if err := os.MkdirAll(filepath.Join(directory, "backups"), 0o750); err != nil {
		t.Fatal(err)
	}
	opened, err := storetest.Open(t, clock.NewFakeAtEpoch(), store.Config{Name: "library", Path: filepath.Join(directory, "library.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	owner, err := migrations.Library()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(t.Context(), opened, filepath.Join(directory, "backups"), owner); err != nil {
		t.Fatal(err)
	}
	jobs := library.NewMoveJobs(opened)
	for _, change := range []libraryChange{
		{WorkID: 7, FromCategoryID: 1, ToCategoryID: 2, TypeChange: &typeChange{}},
		{FromCategoryID: 2, ToCategoryID: 1, MoveBackOf: 3},
	} {
		id, err := jobs.Create(t.Context(), library.NewMoveJob{Reason: "CATEGORY", CreatedAt: 1, LibraryChange: storedChange(t, change)})
		if err != nil {
			t.Fatal(err)
		}
		cache, _, _ := libraries(t)
		// Desired is the zero value: any attempt to move the work's items would fail.
		if err := (LibraryMove{MoveJobs: jobs, Settings: cache}).UndoLibraryChange(t.Context(), id); err != nil {
			t.Errorf("%+v: %v; want nothing undone", change, err)
		}
		if stored, _ := jobs.LibraryChange(t.Context(), id); stored == "" {
			t.Errorf("%+v: the change was forgotten; a move back still needs it", change)
		}
	}
}
