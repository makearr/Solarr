package library_test

import (
	"context"
	"database/sql"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
)

// What the rebuild writes is what the triggers had written row by row.
func TestRebuildDerived_MatchesWhatTheTriggersKept(t *testing.T) {
	opened, _ := newLibrary(t)
	write := func(statements ...string) {
		t.Helper()
		err := opened.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			for _, statement := range statements {
				if _, err := tx.ExecContext(ctx, statement); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	write(
		`INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (1, 'music', 'Invented Lantern', 'invented lantern', 1, 1)`,
		`INSERT INTO work_title (id, work_id, title, normalized, kind) VALUES (1, 1, 'Paper Harbour', 'paper harbour', 'alias')`,
		`INSERT INTO work_part (id, work_id, media_ref, title) VALUES (1, 1, 'r1', 'Quiet Orchard'), (2, 1, 'r2', NULL)`,
		`INSERT INTO work_part_title (id, part_id, title, normalized) VALUES (1, 1, 'Silent Grove', 'silent grove')`,
		`INSERT INTO tag (id, name, slug, source, genre_tree) VALUES (1, 'Ambient', 'ambient', 'user', 'music'), (2, 'Shelf', 'shelf', 'user', '')`,
		`INSERT INTO tag_closure (ancestor_id, descendant_id, depth) VALUES (1, 1, 0), (2, 2, 0)`,
		`INSERT INTO desired_item (id, work_id, category_id, profile_id, state) VALUES (1, 1, 3, 4, 'MISSING')`,
		`INSERT INTO tag_assignment (tag_id, subject_type, subject_id, source) VALUES (1, 'work', 1, 'user'), (2, 'work', 1, 'user')`,
		`INSERT INTO work_write_digest (work_id, digest, written_at) VALUES (1, x'01', 1)`,
	)
	derived := func() []string {
		t.Helper()
		rows, err := opened.Read().QueryContext(t.Context(), `SELECT 'title ' || rowid || ' ' || title || ' ' || work_id || ' ' || media_type FROM title_search
			UNION ALL SELECT 'key ' || work_id || key_type || status || profile || genre || tag FROM work_sort_key
			UNION ALL SELECT 'count ' || category_id || ' ' || tag_id || ' ' || works FROM category_tag_count ORDER BY 1`)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		var found []string
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				t.Fatal(err)
			}
			found = append(found, line)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return found
	}
	want := derived()
	if len(want) != 4+1+2 {
		t.Fatalf("the triggers kept %v", want)
	}
	write("DELETE FROM title_search", "UPDATE work_sort_key SET status = 'stale', genre = ''", "UPDATE category_tag_count SET works = 9",
		"INSERT INTO category_tag_count VALUES (8, 1, 1)")

	if err := library.RebuildDerived(t.Context(), opened); err != nil {
		t.Fatal(err)
	}

	if got := derived(); !slices.Equal(got, want) {
		t.Errorf("rebuilt %v, want %v", got, want)
	}
	var digests int
	if err := opened.Read().QueryRowContext(t.Context(), "SELECT COUNT(*) FROM work_write_digest").Scan(&digests); err != nil || digests != 0 {
		t.Errorf("digests = %d, %v", digests, err)
	}
}
