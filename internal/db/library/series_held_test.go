package library_test

import (
	"context"
	"database/sql"
	"reflect"
	"strconv"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
)

func TestSeriesReader_HeldAmongAnswersOnlyTheAskedIDsOfTheMediaType(t *testing.T) {
	opened, _ := newLibrary(t)
	tv := createWork(t, opened, "tv", "A Series")
	movie := createWork(t, opened, "movie", "A Film")
	err := opened.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		for _, row := range []struct {
			provider string
			id       int64
			work     int64
		}{{"tmdb", 11, tv.ID}, {"tmdb", 12, tv.ID}, {"tmdb:movie", 11, movie.ID}} {
			if _, err := tx.ExecContext(ctx, `INSERT INTO work_external_id (provider, external_id, work_id, first_seen_at) VALUES (?, ?, ?, 0)`, row.provider, strconv.FormatInt(row.id, 10), row.work); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	reader := library.NewSeriesReader(opened)
	asked := []int64{11, 99}
	for id := int64(1000); id < 1450; id++ {
		asked = append(asked, id)
	}
	got, err := reader.HeldAmong(t.Context(), "tv", "tmdb", asked)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[int64]int64{11: tv.ID}; !reflect.DeepEqual(got, want) {
		t.Errorf("held = %v, want %v", got, want)
	}
	if got, _ := reader.HeldAmong(t.Context(), "movie", "tmdb:movie", []int64{11}); !reflect.DeepEqual(got, map[int64]int64{11: movie.ID}) {
		t.Errorf("movie held = %v", got)
	}
	if got, err := reader.HeldAmong(t.Context(), "tv", "tmdb", nil); err != nil || len(got) != 0 {
		t.Errorf("no ids = %v, %v", got, err)
	}
}
