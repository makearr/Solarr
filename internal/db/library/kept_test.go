package library_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/platform/paginate"
)

func TestKeptWorks_AreListedNewestFirstByLibraryAndCanBeTakenBack(t *testing.T) {
	opened, _ := newLibrary(t)
	works := library.NewWorks(opened)
	// Work 3 is another library's, work 4 was never decided on.
	var statements []string
	for id, category := range []int{7, 8, 9, 7} {
		statements = append(statements,
			fmt.Sprintf(`INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (%d, 'movie', 'Invented %d', 'invented %d', 1, 1)`, id+1, id+1, id+1),
			fmt.Sprintf(`INSERT INTO desired_item (work_id, category_id, profile_id, state) VALUES (%d, %d, 1, 'MISSING')`, id+1, category))
	}
	execAll(t, opened, statements...)
	for _, kept := range []struct {
		ids []int64
		at  int64
	}{{[]int64{1}, 10}, {[]int64{2, 3}, 20}} {
		if err := works.KeepWorksInPlace(t.Context(), kept.ids, kept.at); err != nil {
			t.Fatal(err)
		}
	}
	list := func(after paginate.Cursor, limit int64) []library.KeptWork {
		t.Helper()
		got, err := works.ListKeptWorks(t.Context(), []int64{7, 8}, after, limit)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	newest := library.KeptWork{WorkID: 2, CategoryID: 8, KeptAt: 20, Title: "Invented 2", MediaType: "movie"}
	oldest := library.KeptWork{WorkID: 1, CategoryID: 7, KeptAt: 10, Title: "Invented 1", MediaType: "movie"}
	if got := list(paginate.Cursor{}, 10); !slices.Equal(got, []library.KeptWork{newest, oldest}) {
		t.Errorf("all = %+v", got)
	}
	if got := list(paginate.Cursor{Sort: 20, ID: 2}, 10); !slices.Equal(got, []library.KeptWork{oldest}) {
		t.Errorf("after the first = %+v", got)
	}
	if err := works.ForgetKeptWorks(t.Context(), []int64{2}); err != nil {
		t.Fatal(err)
	}
	if got := list(paginate.Cursor{}, 10); !slices.Equal(got, []library.KeptWork{oldest}) {
		t.Errorf("after taking one back = %+v", got)
	}
}
