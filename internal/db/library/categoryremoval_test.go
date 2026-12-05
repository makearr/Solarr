package library_test

import (
	"fmt"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/platform/clock"
)

func rowCount(t *testing.T, opened *store.Store, query string) int {
	t.Helper()
	var count int
	if err := opened.Read().QueryRowContext(t.Context(), query).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func execAll(t *testing.T, opened *store.Store, statements ...string) {
	t.Helper()
	for _, statement := range statements {
		if _, err := opened.WriteDB().ExecContext(t.Context(), statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
}

// Removing a library ends its wanted items, the works only it held and the file records on its own roots, and keeps what another
// library or a shared root still holds.
func TestCategoryRemoval_EndsTheLibraryAndKeepsWhatIsShared(t *testing.T) {
	opened, _ := newLibrary(t)
	own := createWork(t, opened, "film", "Only Here")
	shared := createWork(t, opened, "film", "Also Elsewhere")
	onSharedRoot := createWork(t, opened, "film", "On A Shared Root")
	createDesiredInCategory(t, opened, own.ID, 7)
	createDesiredInCategory(t, opened, shared.ID, 7)
	createDesiredInCategory(t, opened, shared.ID, 6)
	createDesiredInCategory(t, opened, onSharedRoot.ID, 7)
	execAll(t, opened,
		`INSERT INTO media_object (id, size_bytes, quick_hash, first_seen_at) VALUES (1, 1, 'a', 1), (2, 1, 'b', 1), (3, 1, 'c', 1)`,
		`INSERT INTO library_path (media_object_id, root_folder_id, rel_path, link_kind, created_at) VALUES (1, 70, 'a.mkv', 'copy', 1), (2, 71, 'b.mkv', 'copy', 1), (3, 70, 'loose.mkv', 'copy', 1)`,
		fmt.Sprintf(`INSERT INTO work_file (work_id, media_object_id, first_seen_at) VALUES (%d, 1, 1), (%d, 2, 1)`, own.ID, onSharedRoot.ID),
		fmt.Sprintf(`INSERT INTO work_root_folder (work_id, root_folder_id, first_seen_at) VALUES (%d, 70, 1), (%d, 71, 1)`, own.ID, onSharedRoot.ID),
		`INSERT INTO transcode_item (media_object_id, category_id, kind, state, target_id, setup_revision, found_at, updated_at) VALUES (1, 7, 'video', 'needed', 1, 1, 1, 1)`,
	)

	if _, err := library.NewCategoryCounters(opened, clock.NewFakeAtEpoch()).Record(t.Context(), 7, map[string]int64{"works": 3}); err != nil {
		t.Fatal(err)
	}
	removed, err := library.NewCategoryRemovals(opened).Remove(t.Context(), 7, []int64{70})
	if err != nil {
		t.Fatal(err)
	}
	if removed.Works != 1 || removed.Files != 2 {
		t.Errorf("removed = %+v, want the one work only the library held and the two file records on its own root", removed)
	}
	for query, want := range map[string]int{
		`SELECT COUNT(*) FROM work`:                                     2,
		`SELECT COUNT(*) FROM work WHERE id = ` + fmt.Sprint(own.ID):    0,
		`SELECT COUNT(*) FROM desired_item WHERE category_id = 7`:       0,
		`SELECT COUNT(*) FROM desired_item WHERE category_id = 6`:       1,
		`SELECT COUNT(*) FROM library_path WHERE root_folder_id = 70`:   0,
		`SELECT COUNT(*) FROM library_path WHERE root_folder_id = 71`:   1,
		`SELECT COUNT(*) FROM media_object`:                             1,
		`SELECT COUNT(*) FROM transcode_item`:                           0,
		`SELECT COUNT(*) FROM work_root_folder WHERE root_folder_id=70`: 0,
	} {
		if got := rowCount(t, opened, query); got != want {
			t.Errorf("%s = %d, want %d", query, got, want)
		}
	}
	if left, err := library.NewCounters(opened).Counters(t.Context(), "category:7"); err != nil || len(left) != 0 {
		t.Errorf("counters of the removed library = %v, %v; want none", left, err)
	}
	if _, err := library.NewCategoryRemovals(opened).Remove(t.Context(), 7, []int64{70}); err != nil {
		t.Errorf("a second removal of the same library: %v", err)
	}
}

// Records naming a library that no longer exists end at startup, with the files on the roots no library uses.
func TestCategoryRemoval_EndsTheRecordsOfALibraryThatIsGone(t *testing.T) {
	opened, _ := newLibrary(t)
	gone := createWork(t, opened, "film", "Left Behind")
	kept := createWork(t, opened, "film", "Still Wanted")
	createDesiredInCategory(t, opened, gone.ID, 14)
	createDesiredInCategory(t, opened, kept.ID, 6)
	execAll(t, opened,
		`INSERT INTO media_object (id, size_bytes, quick_hash, first_seen_at) VALUES (1, 1, 'a', 1)`,
		`INSERT INTO library_path (media_object_id, root_folder_id, rel_path, link_kind, created_at) VALUES (1, 15, 'a.mkv', 'copy', 1)`,
	)
	removals := library.NewCategoryRemovals(opened)

	if removed, err := removals.RemoveOrphans(t.Context(), nil, []int64{15}); err != nil || removed.Works != 0 {
		t.Fatalf("with no library known: %+v, %v; nothing is an orphan then", removed, err)
	}
	removed, err := removals.RemoveOrphans(t.Context(), []int64{6}, []int64{15})
	if err != nil {
		t.Fatal(err)
	}
	if removed.Works != 1 || removed.Files != 1 {
		t.Errorf("removed = %+v, want the work and the file record of the deleted library", removed)
	}
	if got := rowCount(t, opened, `SELECT COUNT(*) FROM desired_item`); got != 1 {
		t.Errorf("wanted items left = %d, want the live library's one", got)
	}
	if got := rowCount(t, opened, `SELECT COUNT(*) FROM library_path`); got != 0 {
		t.Errorf("file records left = %d, want 0", got)
	}
}
