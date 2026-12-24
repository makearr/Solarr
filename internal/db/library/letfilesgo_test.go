package library_test

import (
	"context"
	"database/sql"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// workHolding is a work of mediaType holding one new file per path; personAdded gives it an item a person asked for.
func workHolding(t *testing.T, opened *store.Store, title string, personAdded bool, paths ...string) (librarydb.Work, []int64) {
	t.Helper()
	work := createWork(t, opened, "movie", title)
	var files []int64
	for _, relPath := range paths {
		object := createObject(t, opened, "quick-"+relPath, 10)
		addPath(t, opened, object.ID, 1, relPath)
		files = append(files, object.ID)
	}
	write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
		for _, id := range files {
			if err := q.LinkWorkFile(ctx, librarydb.LinkWorkFileParams{WorkID: work.ID, MediaObjectID: id, FirstSeenAt: 1}); err != nil {
				return err
			}
		}
		if !personAdded {
			return nil
		}
		_, err := q.CreateDesiredItem(ctx, librarydb.CreateDesiredItemParams{
			WorkID: work.ID, CategoryID: 1, ProfileID: 1, Monitored: 1, Dirty: 1, SatisfactionKind: "SINGLE",
			RequiredCount: sql.NullInt64{Int64: 1, Valid: true}, State: "MISSING", AddedBy: sql.NullInt64{Int64: 1, Valid: true},
		})
		return err
	})
	return work, files
}

func TestGiveUpFiles_TakesOnlyThoseFilesOffTheWork(t *testing.T) {
	opened, queries := newLibrary(t)
	work, files := workHolding(t, opened, "Some Film", false, "Some Film/a.mkv", "Some Film/b.mkv")
	other, otherFiles := workHolding(t, opened, "Other Film", false, "Other Film/c.mkv")

	if err := library.NewIdentity(opened).GiveUpFiles(t.Context(), work.ID, append(files[:1:1], otherFiles...)); err != nil {
		t.Fatalf("GiveUpFiles: %v", err)
	}
	if left, err := queries.ListWorkFiles(t.Context(), work.ID); err != nil || !slices.Equal(left, files[1:]) {
		t.Errorf("work keeps %v, %v; want %v", left, err, files[1:])
	}
	if left, err := queries.ListWorkFiles(t.Context(), other.ID); err != nil || !slices.Equal(left, otherFiles) {
		t.Errorf("another work keeps %v, %v; want its file untouched %v", left, err, otherFiles)
	}
}

func TestLetFilesGo_DeletesTheWorkLeftWithoutFilesAndKeepsOneAPersonAsked(t *testing.T) {
	opened, queries := newLibrary(t)
	scanned, scannedFiles := workHolding(t, opened, "Found Scene", false, "x/a.mkv")
	wanted, wantedFiles := workHolding(t, opened, "Wanted Scene", true, "y/b.mkv")
	untouched, untouchedFiles := workHolding(t, opened, "Untouched Scene", false, "z/c.mkv")

	deleted, err := library.NewIdentity(opened).LetFilesGo(t.Context(), append(scannedFiles, wantedFiles...))
	if err != nil {
		t.Fatalf("LetFilesGo: %v", err)
	}
	if !slices.Equal(deleted, []string{"Found Scene"}) {
		t.Errorf("deleted = %v, want [Found Scene]", deleted)
	}
	if _, err := queries.GetWork(t.Context(), scanned.ID); err == nil {
		t.Error("the scanned work is still there")
	}
	if left, err := queries.ListWorkFiles(t.Context(), wanted.ID); err != nil || len(left) != 0 {
		t.Errorf("the wanted work holds %v, %v; want no file and the work kept", left, err)
	}
	if left, err := queries.ListWorkFiles(t.Context(), untouched.ID); err != nil || !slices.Equal(left, untouchedFiles) {
		t.Errorf("a work holding none of the files keeps %v, %v; want %v", left, err, untouchedFiles)
	}
}

// Only the pairs named come apart: a file two works share stays with the work that did not give it up.
func TestGiveUpFiles_KeepsASharedFileOnTheOtherWork(t *testing.T) {
	opened, queries := newLibrary(t)
	giving, files := workHolding(t, opened, "First Film", true, "double.mkv")
	keeping, _ := workHolding(t, opened, "Second Film", true)
	write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
		return q.LinkWorkFile(ctx, librarydb.LinkWorkFileParams{WorkID: keeping.ID, MediaObjectID: files[0], FirstSeenAt: 1})
	})
	if err := library.NewIdentity(opened).GiveUpFiles(t.Context(), giving.ID, files); err != nil {
		t.Fatalf("GiveUpFiles: %v", err)
	}
	if left, err := queries.ListWorkFiles(t.Context(), giving.ID); err != nil || len(left) != 0 {
		t.Errorf("the giving work keeps %v, %v", left, err)
	}
	if left, err := queries.ListWorkFiles(t.Context(), keeping.ID); err != nil || !slices.Equal(left, files) {
		t.Errorf("the other work keeps %v, %v; want %v", left, err, files)
	}
}

func TestMoveJobs_CreateStoresTheLibraryChangeWithTheJob(t *testing.T) {
	opened, _ := newLibrary(t)
	jobs := library.NewMoveJobs(opened)
	withChange, err := jobs.Create(t.Context(), library.NewMoveJob{Reason: "CATEGORY", CreatedAt: 1, LibraryChange: `{"work_id":7}`})
	if err != nil {
		t.Fatal(err)
	}
	without, err := jobs.Create(t.Context(), library.NewMoveJob{Reason: "CATEGORY", CreatedAt: 1})
	if err != nil {
		t.Fatal(err)
	}
	changes, err := jobs.LibraryChanges(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if want := map[int64]string{withChange: `{"work_id":7}`}; len(changes) != 1 || changes[withChange] != want[withChange] {
		t.Errorf("changes = %v, want %v (job %d none)", changes, want, without)
	}
}

func TestLiveLocation_IsThePresentPrimaryPathOutsideTheBin(t *testing.T) {
	opened, _ := newLibrary(t)
	// object is a file with one path; missing marks that path missing.
	object := func(rel string, primary int64, missing bool) int64 {
		created := createObject(t, opened, "quick-"+rel, 10)
		write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
			id, err := q.AddLibraryPath(ctx, librarydb.AddLibraryPathParams{
				MediaObjectID: created.ID, RootFolderID: 2, RelPath: rel, LinkKind: "primary", IsPrimary: primary, CreatedAt: 1, LastSeenAt: 1,
			})
			if err != nil || !missing {
				return err
			}
			_, err = q.MarkLibraryPathsMissingByID(ctx, librarydb.MarkLibraryPathsMissingByIDParams{MissingSince: sql.NullInt64{Int64: 5, Valid: true}, Ids: []int64{id}})
			return err
		})
		return created.ID
	}
	physical := library.NewPhysical(opened)
	for _, check := range []struct {
		id    int64
		found bool
	}{
		{object("Film/a.mkv", 1, false), true},
		{object("recycle-bin/b.mkv", 1, false), false},
		{object("quarantine/c.mkv", 1, false), false},
		{object("Film/d.mkv", 1, true), false},
		{object("Film/e.mkv", 0, false), false},
	} {
		location, found, err := physical.LiveLocation(t.Context(), check.id)
		if err != nil || found != check.found {
			t.Errorf("file %d: %+v, %v, %v; want found %v", check.id, location, found, err, check.found)
		}
		if found && location != (library.FileLocation{RootFolderID: 2, RelPath: "Film/a.mkv"}) {
			t.Errorf("file %d at %+v, want root 2 Film/a.mkv", check.id, location)
		}
	}
}
