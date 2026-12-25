package library_test

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
)

// What the provider order changes, per media type, against the newest value winning: nothing while one source has
// answered; a fallback's newer answer no longer beats what a better placed provider still delivers.
func TestProviderOrderAgainstNewestPerMediaType(t *testing.T) {
	const oldRule = "(f.provider = '__manual__') DESC, f.fetched_at DESC, f.provider"
	for _, kind := range []struct{ mediaType, head, fallback string }{
		{"tv", "skyhook", "tmdb"}, {"movie", "tmdb", "radarr"}, {"music", "brainzmash", "musicbrainz"},
		{"book", "openlibrary", "hardcover"}, {"audiobook", "audible", "itunes"}, {"comic", "mangaupdates", "mangadex"},
		{"adult", "stashdb", "theporndb"},
	} {
		opened, queries := newLibrary(t)
		placeAll(t, opened, library.ProviderRank{Provider: kind.head, CategoryID: 7, Rank: 1}, library.ProviderRank{Provider: kind.fallback, CategoryID: 7, Rank: 2})
		var workID int64
		refresh := func(day int, fields ...library.SeriesFieldWrite) {
			t.Helper()
			result, err := library.NewSeries(opened).Upsert(t.Context(), time.Unix(int64(day)*86400, 0), library.SeriesWrite{
				Work:   library.WorkIdentity{MediaType: kind.mediaType, CanonicalTitle: "Example", SortTitle: "example"},
				IDs:    []library.ExternalIDWrite{{Provider: kind.head, ExternalID: "1", Confidence: 1}},
				Fields: fields, Force: true,
			})
			if err != nil {
				t.Fatalf("%s: %v", kind.mediaType, err)
			}
			workID = result.WorkID
		}
		field := func(provider, name, value string) library.SeriesFieldWrite {
			return library.SeriesFieldWrite{Field: name, Provider: provider, Value: value}
		}
		differences := func() []string {
			t.Helper()
			rows, err := queries.ListWorkFields(t.Context(), workID)
			if err != nil {
				t.Fatal(err)
			}
			var found []string
			seen := map[string]bool{}
			for _, row := range rows {
				if seen[row.Field] {
					continue
				}
				seen[row.Field] = true
				var before string
				if err := opened.Read().QueryRowContext(t.Context(), "SELECT f.value FROM work_field f WHERE f.work_id = ? AND f.field = ? ORDER BY "+oldRule+" LIMIT 1", workID, row.Field).Scan(&before); err != nil {
					t.Fatal(err)
				}
				if after := winner(t, opened, workID, row.Field); after != before {
					found = append(found, fmt.Sprintf("%s: %s, was %s", row.Field, after, before))
				}
			}
			return found
		}
		check := func(step string, want ...string) {
			t.Helper()
			if got := differences(); !reflect.DeepEqual(got, want) {
				t.Errorf("%s, %s: %q, want %q", kind.mediaType, step, got, want)
			}
		}

		refresh(1, field(kind.head, "status", "one"), field(kind.head, "network", "North"), field("merge", "sources", "a"), field("detected", "series_type", "standard"))
		execute(t, opened, fmt.Sprintf("INSERT INTO desired_item (work_id, category_id, profile_id, state) VALUES (%d, 7, 1, 'MISSING')", workID))
		check("one source")
		refresh(2, field(kind.head, "status", "two"), field(kind.head, "network", "North"), field("merge", "sources", "b"))
		check("the same source again")
		refresh(3, field(kind.fallback, "status", "fallback"), field(kind.fallback, "network", "South"), field("merge", "sources", "c"))
		check("the head was down", "network: North, was South", "status: two, was fallback")
		refresh(4, field(kind.head, "status", "three"))
		check("the head is back without a network", []string(nil)...)
		if got := winner(t, opened, workID, "network"); got != "South" {
			t.Errorf("%s: a network the head dropped still wins: %s", kind.mediaType, got)
		}
	}
}
