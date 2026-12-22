package library_test

import (
	"context"
	"database/sql"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
)

// staleSortKeys counts the works whose stored keys differ from what the rows they come from say now.
const staleSortKeys = `SELECT COUNT(*) FROM work w LEFT JOIN work_sort_key s ON s.work_id = w.id WHERE
  s.work_id IS NULL OR s.key_type <> w.media_type
  OR s.status <> COALESCE((SELECT di.state FROM desired_item di WHERE di.work_id = w.id AND di.monitored = 1
       ORDER BY di.satisfaction_kind = 'SET' DESC, di.id LIMIT 1), '')
  OR s.profile <> COALESCE((SELECT MIN(pd.profile_id) FROM desired_item pd WHERE pd.work_id = w.id), 0)
  OR s.genre <> COALESCE((SELECT MIN(st.name) FROM tag_assignment sa JOIN tag st ON st.id = sa.tag_id
       WHERE sa.subject_type = 'work' AND sa.subject_id = w.id AND st.genre_tree <> ''), '')
  OR s.tag <> COALESCE((SELECT MIN(st.name) FROM tag_assignment sa JOIN tag st ON st.id = sa.tag_id
       WHERE sa.subject_type = 'work' AND sa.subject_id = w.id AND st.genre_tree = ''), '')`

func TestWorkSortKeys_FollowEveryWriteTheyComeFrom(t *testing.T) {
	opened, _ := newLibrary(t)
	first, second := createWork(t, opened, "music", "First"), createWork(t, opened, "music", "Second")
	step := func(what, statement string, args ...any) {
		t.Helper()
		err := opened.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, statement, args...)
			return err
		})
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		var stale int
		if err := opened.Read().QueryRowContext(t.Context(), staleSortKeys).Scan(&stale); err != nil {
			t.Fatal(err)
		}
		if stale != 0 {
			t.Errorf("after %s: %d works with stale sort keys", what, stale)
		}
	}
	step("new works", "SELECT 1")
	step("genres and tags", "INSERT INTO tag (id, name, slug, source, genre_tree) VALUES (1,'rock','rock','x','music'), (2,'ambient','ambient','x','music'), (3,'mine','mine','user',''), (4,'best','best','user','')")
	item := "INSERT INTO desired_item (id, work_id, media_ref, media_sort_key, category_id, profile_id, monitored, satisfaction_kind, present_count, state, dirty) VALUES (?, ?, ?, '', 1, ?, ?, ?, 0, ?, 0)"
	step("an item", item, 1, first.ID, "", 7, 1, "SET", "MISSING")
	step("a second item of the work", item, 2, first.ID, "x", 3, 1, "SINGLE", "COMPLETE")
	step("a state change", "UPDATE desired_item SET state = 'PARTIAL' WHERE id = 1")
	step("unmonitoring", "UPDATE desired_item SET monitored = 0 WHERE id = 1")
	step("a kind change", "UPDATE desired_item SET monitored = 1, satisfaction_kind = 'SINGLE' WHERE id = 1")
	step("a profile change", "UPDATE desired_item SET profile_id = 1 WHERE id = 1")
	step("an item moving to another work", "UPDATE desired_item SET work_id = ? WHERE id = 2", second.ID)
	step("a deleted item", "DELETE FROM desired_item WHERE id = 1")
	assign := "INSERT INTO tag_assignment (tag_id, subject_type, subject_id, source) VALUES (?, 'work', ?, 'x')"
	step("a genre", assign, 1, first.ID)
	step("an earlier genre", assign, 2, first.ID)
	step("a label", assign, 3, first.ID)
	step("an earlier label", assign, 4, second.ID)
	step("an assignment moving", "UPDATE tag_assignment SET subject_id = ? WHERE tag_id = 3", second.ID)
	step("a renamed tag", "UPDATE tag SET name = 'zydeco' WHERE id = 2")
	step("a label becoming a genre", "UPDATE tag SET genre_tree = 'music' WHERE id = 4")
	step("a removed assignment", "DELETE FROM tag_assignment WHERE tag_id = 1")
	step("a deleted tag", "DELETE FROM tag WHERE id = 4")
	step("a deleted work", "DELETE FROM work WHERE id = ?", first.ID)
}

// Each stored sort pages through every work once, in its order.
func TestWorkList_PagesTheStoredSorts(t *testing.T) {
	opened, _ := newLibrary(t)
	works := library.NewWorks(opened)
	var ids []int64
	for _, title := range []string{"A", "B", "C", "D", "E"} {
		ids = append(ids, createWork(t, opened, "music", title).ID)
	}
	err := opened.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT INTO tag (id, name, slug, source, genre_tree) VALUES (1,'pop','pop','x','music'), (2,'Jazz','jazz','x','music'), (3,'b','b','user',''), (4,'A','a','user','')"); err != nil {
			return err
		}
		for index, id := range ids[:4] {
			state := []string{"MISSING", "COMPLETE", "PARTIAL", "COMPLETE"}[index]
			if _, err := tx.ExecContext(ctx, "INSERT INTO desired_item (work_id, media_ref, media_sort_key, category_id, profile_id, monitored, satisfaction_kind, present_count, state, dirty) VALUES (?, '', '', 1, ?, 1, 'SET', 0, ?, 0)", id, 9-index, state); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO tag_assignment (tag_id, subject_type, subject_id, source) VALUES (?, 'work', ?, 'x'), (?, 'work', ?, 'x')", 1+index%2, id, 3+index%2, id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	a, b, c, d, e := ids[0], ids[1], ids[2], ids[3], ids[4]
	for sort, want := range map[library.WorkSort][]int64{
		library.WorkSortStatus:  {e, b, d, a, c},
		library.WorkSortProfile: {e, d, c, b, a},
		library.WorkSortGenre:   {e, b, d, a, c},
		library.WorkSortTag:     {e, b, d, a, c},
	} {
		var got []int64
		var cursor library.WorkCursor
		for range 10 {
			page, err := works.List(t.Context(), library.WorkFilter{MediaType: "music", Sort: sort}, cursor, 2)
			if err != nil {
				t.Fatalf("%s: %v", sort, err)
			}
			if len(page) == 0 {
				break
			}
			for _, entry := range page {
				got = append(got, entry.ID)
			}
			last := page[len(page)-1]
			cursor = library.WorkCursor{SortText: last.SortText, SortNumber: last.SortNumber, ID: last.ID}
		}
		if !slices.Equal(got, want) {
			t.Errorf("sorted by %s = %v, want %v", sort, got, want)
		}
	}
}
