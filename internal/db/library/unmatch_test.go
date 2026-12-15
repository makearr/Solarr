package library_test

import (
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

func TestTakeBackMatch_DetachesTheFolderQueuesAndHoldsItsFilesAndLeavesTheRest(t *testing.T) {
	opened, queries := newLibrary(t)
	wrong, wrongFiles := workHolding(t, opened, "Wrong Film", false, "Films/Wrong Film/a.mkv", "Films/Wrong Film/Extras/b.mkv")
	other, otherFiles := workHolding(t, opened, "Other Film", false, "Films/Other Film/c.mkv")

	flat, err := library.NewIdentity(opened).TakeBackMatch(t.Context(), 1, "Films/Wrong Film", false, 50)
	if err != nil {
		t.Fatalf("TakeBackMatch: %v", err)
	}
	if flat.Files != 1 {
		t.Fatalf("flat unmatch took %d files, want only the folder's own", flat.Files)
	}
	deep, err := library.NewIdentity(opened).TakeBackMatch(t.Context(), 1, "Films/Wrong Film", true, 51)
	if err != nil {
		t.Fatalf("TakeBackMatch recursive: %v", err)
	}
	// The first file is no longer attached but still lies in the folder, so the recursive pass takes both again.
	if deep.Files != 2 {
		t.Fatalf("recursive unmatch = %+v", deep)
	}
	if left, err := queries.ListWorkFiles(t.Context(), wrong.ID); err == nil && len(left) != 0 {
		t.Errorf("the wrong work still holds %v", left)
	}
	if left, err := queries.ListWorkFiles(t.Context(), other.ID); err != nil || !slices.Equal(left, otherFiles) {
		t.Errorf("another folder's work holds %v, %v; want it untouched %v", left, err, otherFiles)
	}
	var held, queued int
	if err := opened.Read().QueryRowContext(t.Context(), "SELECT (SELECT COUNT(*) FROM identification_hold), (SELECT COUNT(*) FROM identification_queue)").Scan(&held, &queued); err != nil {
		t.Fatalf("count: %v", err)
	}
	if held != len(wrongFiles) || queued != len(wrongFiles) {
		t.Errorf("held %d and queued %d files, want %d each", held, queued, len(wrongFiles))
	}
	if err := library.NewUnidentified(opened).Clear(t.Context(), wrongFiles[:1]); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	if err := opened.Read().QueryRowContext(t.Context(), "SELECT COUNT(*) FROM identification_hold").Scan(&held); err != nil || held != 1 {
		t.Errorf("%d holds after one file was placed again (%v), want 1", held, err)
	}
}
