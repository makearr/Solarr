package library_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
)

// wantedCorpus is 50,000 wanted albums, each with five searches, a tenth with blocks and a hundredth downloading.
func wantedCorpus(tb testing.TB) *store.Store {
	tb.Helper()
	opened, _ := newLibrary(tb)
	const numbers = "WITH RECURSIVE n(id) AS (SELECT 1 UNION ALL SELECT id + 1 FROM n WHERE id < 50000) "
	for _, statement := range []string{
		numbers + "INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) SELECT id, 'music', 'Album ' || id, 'album ' || id, 1, 1 FROM n",
		numbers + "INSERT INTO work_part (work_id, media_ref) SELECT id, 'one' FROM n",
		numbers + "INSERT INTO desired_item (id, work_id, category_id, profile_id, state) SELECT id, id, 3, 1, 'MISSING' FROM n",
		numbers + "INSERT INTO hunt_queue (desired_item_id, class, priority, last_searched_at, after_failure) SELECT id, 'missing', 0, 500, id % 17 = 0 FROM n",
		numbers + ", k(k) AS (VALUES (1), (2), (3), (4), (5)) INSERT INTO item_search (desired_item_id, at, result, refusal) " +
			"SELECT id, k * 100, CASE id % 3 WHEN 0 THEN 'refused' WHEN 1 THEN 'nothing' ELSE 'unanswered' END, CASE id % 3 WHEN 0 THEN 'quality' ELSE '' END FROM n, k",
		numbers + ", k(k) AS (VALUES (1), (2), (3)) INSERT INTO blocklisted_release (guid, title, desired_item_id, reason, detail_json, source, created_at) " +
			"SELECT id || '-' || k, 't', id, 'CORRUPT', CASE k WHEN 1 THEN '{\"code\":\"audio_gate\"}' ELSE 'refused' END, 'auto', 500 + k FROM n, k WHERE id % 10 = 0",
		numbers + "INSERT INTO acquisition (desired_item_id, downloader_id, download_client_ref, protocol, state, created_at, updated_at) " +
			"SELECT id, 1, 'r' || id, 'usenet', 'DOWNLOADING', 1, 1 FROM n WHERE id % 100 = 0",
	} {
		err := opened.Write(tb.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, statement)
			return err
		})
		if err != nil {
			tb.Fatalf("%s: %v", statement, err)
		}
	}
	return opened
}

func BenchmarkWantedCauses(b *testing.B) {
	works := library.NewWorks(wantedCorpus(b))
	b.Run("counts", func(b *testing.B) {
		for b.Loop() {
			if _, err := works.WantedCauses(b.Context(), causeFilter([]int64{3})); err != nil {
				b.Fatal(err)
			}
		}
	})
	// The rare cause makes the page walk far before it is full.
	for _, cause := range []library.Cause{library.CauseNothingFound, library.CauseDownloading} {
		b.Run("page "+string(cause), func(b *testing.B) {
			filter := causeFilter([]int64{3})
			filter.Cause = cause
			for b.Loop() {
				if rows, err := works.List(b.Context(), filter, library.WorkCursor{}, 50); err != nil || len(rows) == 0 {
					b.Fatal(len(rows), err)
				}
			}
		})
	}
}
