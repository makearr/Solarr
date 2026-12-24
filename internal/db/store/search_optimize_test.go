package store_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/makearr/Solarr/internal/db/store"
)

func TestMaintain_MergesTheSearchIndexIntoOneSegment(t *testing.T) {
	opened := openTestStore(t, nil)
	ctx := context.Background()
	write := func(statement string) {
		t.Helper()
		if err := opened.Write(ctx, store.PrioNormal, func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, statement)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	segments := func() (count int) {
		t.Helper()
		if err := opened.Read().QueryRowContext(ctx, "SELECT COUNT(DISTINCT segid) FROM words_idx").Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	write("CREATE VIRTUAL TABLE words USING fts5(word)")
	for _, word := range []string{"one", "two", "three"} {
		write("INSERT INTO words (word) VALUES ('" + word + "')")
	}
	if before := segments(); before < 2 {
		t.Fatalf("segments before = %d, the test needs several", before)
	}
	if _, err := opened.Maintain(ctx); err != nil {
		t.Fatal(err)
	}
	if after := segments(); after != 1 {
		t.Errorf("segments after = %d, want 1", after)
	}
}
