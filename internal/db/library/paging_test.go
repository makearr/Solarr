package library_test

import (
	"context"
	"database/sql"
	"slices"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/platform/paginate"
)

// Every paged list reads each row once, in order, where neighbours share the value it is sorted by.
func TestPagedListsReadEveryRowOnce(t *testing.T) {
	opened, _ := newLibrary(t)

	t.Run("collections", func(t *testing.T) {
		franchises := library.NewFranchises(opened)
		var want []int64
		for _, name := range []string{"Aa", "Same", "Same", "Same", "Zz"} {
			id, err := franchises.Create(t.Context(), "movie", 1, name)
			if err != nil {
				t.Fatal(err)
			}
			want = append(want, id)
		}
		var got []int64
		var after paginate.TextCursor
		for {
			rows, err := franchises.Page(t.Context(), "movie", 1, after, 2)
			if err != nil {
				t.Fatal(err)
			}
			for _, row := range rows {
				got = append(got, row.ID)
				after = paginate.TextCursor{Sort: row.Name, ID: row.ID}
			}
			if len(rows) < 2 {
				break
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("paged = %v, want %v", got, want)
		}
	})

	t.Run("crossovers", func(t *testing.T) {
		work := createWork(t, opened, "tv", "Held")
		createDesiredInCategory(t, opened, work.ID, 3)
		var want []int64
		for _, name := range []string{"Same", "Same", "Same"} {
			err := opened.Write(t.Context(), store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
				result, err := tx.ExecContext(ctx, `INSERT INTO collection (media_type, name, kind, source, added_at) VALUES ('tv', ?, ?, 'user', 1)`, name, library.CrossoverKind)
				if err != nil {
					return err
				}
				id, err := result.LastInsertId()
				if err != nil {
					return err
				}
				want = append(want, id)
				_, err = tx.ExecContext(ctx, `INSERT INTO collection_member (collection_id, work_id) VALUES (?, ?)`, id, work.ID)
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		crossovers := library.NewCrossovers(opened)
		var got []int64
		var after paginate.TextCursor
		for range 4 {
			rows, err := crossovers.PageInCategory(t.Context(), "tv", 3, after, 2)
			if err != nil {
				t.Fatal(err)
			}
			for _, row := range rows {
				got = append(got, row.ID)
				after = paginate.TextCursor{Sort: row.Name, ID: row.ID}
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("paged = %v, want %v", got, want)
		}
	})

	t.Run("removals", func(t *testing.T) {
		exclusions := library.NewExclusions(opened)
		for i, title := range []string{"Beta", "alpha", "Alpha", "Alpha"} {
			ids := []library.ExternalIDWrite{{Provider: "tmdb", ExternalID: title + string(rune('0'+i))}, {Provider: "imdb", ExternalID: title + string(rune('0'+i))}}
			if err := exclusions.Exclude(t.Context(), time.Unix(int64(100+i), 0), "movie", title, ids); err != nil {
				t.Fatal(err)
			}
		}
		var got []string
		var after paginate.TextCursor
		for range 6 {
			rows, err := exclusions.Removals(t.Context(), "movie", after, 1)
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) == 0 {
				break
			}
			got = append(got, rows[0].Title+" "+rows[0].Provider+" "+rows[0].ExternalID)
			after = paginate.TextCursor{Sort: rows[0].Title, ID: rows[0].CreatedAt}
		}
		want := []string{"Alpha imdb Alpha2", "Alpha imdb Alpha3", "alpha imdb alpha1", "Beta imdb Beta0"}
		if !slices.Equal(got, want) {
			t.Errorf("paged = %q, want %q", got, want)
		}
		if total, err := exclusions.CountRemovals(t.Context(), "movie"); err != nil || total != 4 {
			t.Errorf("CountRemovals = %d, %v; want 4", total, err)
		}
	})

	t.Run("ignores", func(t *testing.T) {
		pool := library.NewRecommendations(opened)
		// Everyone's ignore of the same id sorts after the person's own.
		for _, one := range []library.RecommendationDismissal{
			{UserID: 0, Kind: "movie", Provider: "tmdb", ExternalID: "1"},
			{UserID: 7, Kind: "any", Provider: "tmdb", ExternalID: "1"},
			{UserID: 7, Kind: "movie", Provider: "tmdb", ExternalID: "1"},
			{UserID: 7, Kind: "movie", Provider: "tmdb", ExternalID: "2"},
		} {
			one.MediaType, one.Title, one.CreatedAt = "movie", "T", 5
			if err := pool.Dismiss(t.Context(), one); err != nil {
				t.Fatal(err)
			}
		}
		var got []library.IgnoredItem
		var after paginate.TextCursor
		for range 6 {
			state, next, err := pool.IgnoredState(t.Context(), 7, "movie", after, 1)
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, state.Items...)
			if next == nil {
				break
			}
			after = *next
		}
		want := []library.IgnoredItem{
			{Kind: "any", Provider: "tmdb", ExternalID: "1"}, {Kind: "movie", Provider: "tmdb", ExternalID: "1"},
			{Kind: "movie", Provider: "tmdb", ExternalID: "2"}, {Kind: "movie", Provider: "tmdb", ExternalID: "1", Everyone: true},
		}
		if !slices.Equal(got, want) {
			t.Errorf("paged = %+v, want %+v", got, want)
		}
	})

	t.Run("arr import items", func(t *testing.T) {
		imports := library.NewArrImports(opened)
		run, err := imports.Start(t.Context(), 1, "lidarr", 100)
		if err != nil {
			t.Fatal(err)
		}
		var want []int64
		for range 3 {
			id, err := imports.AddItem(t.Context(), run, library.NewArrImportItem{Kind: "parked", SourceID: "1", Title: "T", PayloadJSON: "{}"}, 100)
			if err != nil {
				t.Fatal(err)
			}
			want = append(want, id)
		}
		var got []int64
		after := int64(0)
		for range 4 {
			rows, err := imports.PageItems(t.Context(), run, after, 2)
			if err != nil {
				t.Fatal(err)
			}
			for _, row := range rows {
				got, after = append(got, row.ID), row.ID
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("paged = %v, want %v", got, want)
		}
	})
}
