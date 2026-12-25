package library_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

func execute(t *testing.T, opened *store.Store, statement string) {
	t.Helper()
	err := opened.Write(t.Context(), store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, statement)
		return err
	})
	if err != nil {
		t.Fatalf("%s: %v", statement, err)
	}
}

// Every write a paired instance has to see moves the work on, and writing the same again does not.
func TestChangeLogFollowsWhatAPeerSees(t *testing.T) {
	opened, queries := newLibrary(t)
	execute(t, opened, `INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (1, 'movie', 'Example', 'example', 1, 1)`)
	execute(t, opened, `INSERT INTO media_object (id, size_bytes, quick_hash, first_seen_at) VALUES (1, 10, 'h', 1)`)
	execute(t, opened, `INSERT INTO tag (id, name, slug, source) VALUES (1, 'Mine', 'mine', 'user')`)
	last := int64(0)
	step := func(statement string, moves bool) {
		t.Helper()
		execute(t, opened, statement)
		if _, err := library.NewChangeLog(opened).Number(t.Context()); err != nil {
			t.Fatal(err)
		}
		seq, err := queries.ChangeSeqOfWork(t.Context(), 1)
		if err != nil {
			t.Fatal(err)
		}
		if moved := seq > last; moved != moves {
			t.Errorf("%s: seq %d after %d, want moved %v", statement, seq, last, moves)
		}
		last = seq
	}
	step(`UPDATE work SET updated_at = 2, description = 'x' WHERE id = 1`, true)
	step(`UPDATE work SET updated_at = 3 WHERE id = 1`, false)
	step(`UPDATE work SET canonical_title = 'Example' WHERE id = 1`, false)
	step(`UPDATE work SET canonical_title = 'Another' WHERE id = 1`, true)
	step(`INSERT INTO work_external_id (provider, external_id, work_id, first_seen_at) VALUES ('tmdb', '1', 1, 1)`, true)
	step(`UPDATE work_external_id SET confidence = 0.5`, false)
	step(`INSERT INTO work_part (id, work_id, media_ref, title) VALUES (1, 1, 's01e01', 'One')`, true)
	step(`UPDATE work_part SET title = 'One', runtime_ms = 5`, false)
	step(`UPDATE work_part SET monitored = 0`, true)
	step(`INSERT INTO work_part_external_id (provider, external_id, part_id) VALUES ('tvdb', '9', 1)`, true)
	step(`DELETE FROM work_part_external_id`, true)
	step(`INSERT INTO work_field (work_id, field, provider, value, fetched_at) VALUES (1, 'title', 'tmdb', 'A', 1)`, true)
	step(`UPDATE work_field SET fetched_at = 9, value = 'A'`, false)
	step(`UPDATE work_field SET value = 'B'`, true)
	step(`DELETE FROM work_field`, true)
	step(`INSERT INTO desired_item (id, work_id, category_id, profile_id, state) VALUES (1, 1, 7, 1, 'MISSING')`, true)
	step(`UPDATE desired_item SET state = 'COMPLETE', dirty = 0, monitored = 1`, false)
	step(`UPDATE desired_item SET monitored = 0`, true)
	step(`INSERT INTO tag_assignment (tag_id, subject_type, subject_id, source) VALUES (1, 'work', 1, 'user')`, true)
	step(`INSERT INTO tag_assignment (tag_id, subject_type, subject_id, source) VALUES (1, 'work', 1, 'tmdb')`, false)
	step(`DELETE FROM tag_assignment WHERE source = 'user'`, true)
	step(`INSERT INTO work_file (work_id, media_object_id, first_seen_at) VALUES (1, 1, 1)`, true)
	step(`INSERT INTO work_file (work_id, media_object_id, first_seen_at) VALUES (1, 1, 2) ON CONFLICT DO NOTHING`, false)
	step(`DELETE FROM work_file`, true)
	step(`DELETE FROM work_part`, true)
}

// A deleted work is logged, never as a person's removal; a person's removal is logged once per library it was in.
func TestChangeLogRemovals(t *testing.T) {
	opened, queries := newLibrary(t)
	for _, statement := range []string{
		`INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (1, 'movie', 'Cleaned', 'c', 1, 1), (2, 'movie', 'Removed', 'r', 1, 1)`,
		`INSERT INTO work_external_id (provider, external_id, work_id, first_seen_at) VALUES ('tmdb', '1', 1, 1), ('tmdb', '2', 2, 1)`,
		`INSERT INTO desired_item (work_id, category_id, profile_id, state) VALUES (2, 7, 1, 'MISSING'), (2, 8, 1, 'MISSING')`,
		`DELETE FROM work WHERE id = 1`,
	} {
		execute(t, opened, statement)
	}
	gone := func(category int64) []librarydb.WorkGone {
		rows, err := queries.ListWorkGone(t.Context(), librarydb.ListWorkGoneParams{CategoryID: category, Page: 10})
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	if rows := gone(0); len(rows) != 0 {
		t.Errorf("a clean-up counted as a removal: %+v", rows)
	}
	identity := library.NewIdentity(opened)
	if _, err := identity.RemoveWork(t.Context(), 2, false); err != nil {
		t.Fatal(err)
	}
	for _, category := range []int64{7, 8} {
		rows := gone(category)
		if len(rows) != 1 || rows[0].ByPerson != 1 || rows[0].ExternalIdsJson != `[{"provider":"tmdb","id":"2"}]` {
			t.Errorf("library %d: %+v", category, rows)
		}
	}
	peers := library.NewPeers(opened)
	for name, one := range map[string]struct {
		category int64
		ids      map[string]string
		want     bool
	}{
		"removed":         {7, map[string]string{"imdb": "x", "tmdb": "2"}, true},
		"cleaned up":      {7, map[string]string{"tmdb": "1"}, false},
		"another library": {9, map[string]string{"tmdb": "2"}, false},
	} {
		if got, err := peers.RemovedByPerson(t.Context(), one.category, one.ids); err != nil || got != one.want {
			t.Errorf("%s: %v, %v", name, got, err)
		}
	}
}
