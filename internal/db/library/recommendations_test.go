package library_test

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/platform/paginate"
)

func poolItem(id string, popularity float64) library.PoolItem {
	return library.PoolItem{Kind: "movie", Provider: "tmdb", ExternalID: id, Title: "Film " + id, Popularity: popularity, Genres: []string{"Drama"}}
}

func ids(rows []library.PoolRecommendation) []string {
	out := []string{}
	for _, row := range rows {
		out = append(out, row.ExternalID)
	}
	return out
}

func TestRecommendations_PagingByPopularityHasNoGapsOrRepeatsOnTies(t *testing.T) {
	opened, _ := newLibrary(t)
	pool := library.NewRecommendations(opened)
	ref := library.FeedRef{CategoryID: 1, Kind: "movie", Type: "trending"}
	items := []library.PoolItem{poolItem("a", 5), poolItem("b", 5), poolItem("c", 5), poolItem("d", 9), poolItem("e", 1)}
	if err := pool.ReplaceFeed(t.Context(), ref, items, library.FeedState{FeedRef: ref, PagesRead: 1}, 100); err != nil {
		t.Fatal(err)
	}
	query := library.RecommendationQuery{CategoryIDs: []int64{1}, UserID: 7, Limit: 2}
	var seen []string
	for range 10 {
		page, err := pool.List(t.Context(), query)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		seen = append(seen, ids(page)...)
		last := page[len(page)-1]
		query.After = &library.RecommendationCursor{Rank: last.Rank, ID: last.ID}
	}
	if want := []string{"d", "c", "b", "a", "e"}; !reflect.DeepEqual(seen, want) {
		t.Errorf("order = %v, want %v", seen, want)
	}
}

func TestRecommendations_DismissalHidesForOnePersonOnlyAndRestoreShowsItAgain(t *testing.T) {
	opened, _ := newLibrary(t)
	pool := library.NewRecommendations(opened)
	ref := library.FeedRef{CategoryID: 1, Kind: "movie", Type: "trending"}
	if err := pool.ReplaceFeed(t.Context(), ref, []library.PoolItem{poolItem("a", 2), poolItem("b", 1)}, library.FeedState{FeedRef: ref}, 100); err != nil {
		t.Fatal(err)
	}
	if err := pool.Dismiss(t.Context(), library.RecommendationDismissal{UserID: 7, MediaType: "movie", Kind: "movie", Provider: "tmdb", ExternalID: "a", Title: "Film a", CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	listed := func(user int64) []string {
		rows, err := pool.List(t.Context(), library.RecommendationQuery{CategoryIDs: []int64{1}, UserID: user, Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		return ids(rows)
	}
	if got := listed(7); !reflect.DeepEqual(got, []string{"b"}) {
		t.Errorf("dismisser sees %v", got)
	}
	if got := listed(8); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("another person sees %v", got)
	}
	if err := pool.Restore(t.Context(), 7, "movie", "tmdb", "a"); err != nil {
		t.Fatal(err)
	}
	if got := listed(7); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("after restore sees %v", got)
	}
}

func TestRecommendations_ReplacingAFeedDropsWhatItLostButKeepsWhatAnotherFeedNames(t *testing.T) {
	opened, _ := newLibrary(t)
	pool := library.NewRecommendations(opened)
	trending := library.FeedRef{CategoryID: 1, Kind: "movie", Type: "trending"}
	rated := library.FeedRef{CategoryID: 1, Kind: "movie", Type: "highest_rated"}
	if err := pool.ReplaceFeed(t.Context(), trending, []library.PoolItem{poolItem("a", 3), poolItem("b", 2)}, library.FeedState{FeedRef: trending}, 100); err != nil {
		t.Fatal(err)
	}
	if err := pool.ReplaceFeed(t.Context(), rated, []library.PoolItem{poolItem("b", 2)}, library.FeedState{FeedRef: rated}, 100); err != nil {
		t.Fatal(err)
	}
	if err := pool.ReplaceFeed(t.Context(), trending, []library.PoolItem{poolItem("c", 1)}, library.FeedState{FeedRef: trending}, 200); err != nil {
		t.Fatal(err)
	}
	rows, err := pool.List(t.Context(), library.RecommendationQuery{CategoryIDs: []int64{1}, UserID: 1, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"b", "c"}; !reflect.DeepEqual(ids(rows), want) {
		t.Fatalf("pool = %v, want %v", ids(rows), want)
	}
	if want := []string{"highest_rated"}; !reflect.DeepEqual(rows[0].Types, want) {
		t.Errorf("b is named by %v, want %v", rows[0].Types, want)
	}
	only, err := pool.List(t.Context(), library.RecommendationQuery{CategoryIDs: []int64{1}, Type: "trending", UserID: 1, Limit: 10})
	if err != nil || !reflect.DeepEqual(ids(only), []string{"c"}) {
		t.Errorf("trending = %v, %v", ids(only), err)
	}
}

func TestRecommendations_TwoSourcesOfOneListKeepTheirOwnItemsAndStates(t *testing.T) {
	opened, _ := newLibrary(t)
	pool := library.NewRecommendations(opened)
	first := library.FeedRef{CategoryID: 1, Kind: "movie", Type: "trending", Source: "first"}
	second := library.FeedRef{CategoryID: 1, Kind: "movie", Type: "trending", Source: "second"}
	if err := pool.ReplaceFeed(t.Context(), first, []library.PoolItem{poolItem("a", 3), poolItem("b", 2)}, library.FeedState{FeedRef: first, PopularityMax: 50}, 100); err != nil {
		t.Fatal(err)
	}
	if err := pool.ReplaceFeed(t.Context(), second, []library.PoolItem{poolItem("b", 2), poolItem("c", 1)}, library.FeedState{FeedRef: second, PagesRead: 2}, 100); err != nil {
		t.Fatal(err)
	}
	if err := pool.ReplaceFeed(t.Context(), first, []library.PoolItem{poolItem("a", 3)}, library.FeedState{FeedRef: first, PopularityMax: 60}, 200); err != nil {
		t.Fatal(err)
	}
	rows, err := pool.List(t.Context(), library.RecommendationQuery{CategoryIDs: []int64{1}, Type: "trending", UserID: 1, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a", "b", "c"}; !reflect.DeepEqual(ids(rows), want) {
		t.Fatalf("pool = %v, want %v", ids(rows), want)
	}
	if want := []string{"trending"}; !reflect.DeepEqual(rows[1].Types, want) {
		t.Errorf("b is named by %v, want %v", rows[1].Types, want)
	}
	states, err := pool.FeedStates(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	want := []library.FeedState{{FeedRef: first, PopularityMax: 60}, {FeedRef: second, PagesRead: 2}}
	if !reflect.DeepEqual(states, want) {
		t.Errorf("states = %+v, want %+v", states, want)
	}
}

func TestRecommendations_FourHundredFiftyItemsGoInChunksAndGenresFilter(t *testing.T) {
	opened, _ := newLibrary(t)
	pool := library.NewRecommendations(opened)
	ref := library.FeedRef{CategoryID: 2, Kind: "movie", Type: "classics"}
	items := make([]library.PoolItem, 450)
	for index := range items {
		items[index] = poolItem(fmt.Sprintf("m%03d", index), float64(index))
		if index%3 == 0 {
			items[index].Genres = []string{"Horror"}
		}
	}
	if err := pool.ReplaceFeed(t.Context(), ref, items, library.FeedState{FeedRef: ref, PagesRead: 3, Exhausted: true, RefreshedAt: 9}, 100); err != nil {
		t.Fatal(err)
	}
	rows, err := pool.List(t.Context(), library.RecommendationQuery{CategoryIDs: []int64{2}, Genre: "Horror", UserID: 1, Limit: 500})
	if err != nil || len(rows) != 150 {
		t.Fatalf("horror rows = %d, %v", len(rows), err)
	}
	counts, err := pool.Genres(t.Context(), 2, "movie")
	if want := []library.GenreCount{{Genre: "Drama", Items: 300}, {Genre: "Horror", Items: 150}}; err != nil || !reflect.DeepEqual(counts, want) {
		t.Errorf("genres = %+v, %v", counts, err)
	}
	state, err := pool.FeedState(t.Context(), ref)
	if want := (library.FeedState{FeedRef: ref, PagesRead: 3, Exhausted: true, RefreshedAt: 9}); err != nil || state != want {
		t.Errorf("state = %+v, %v", state, err)
	}
	if err := pool.ForgetCategory(t.Context(), 2); err != nil {
		t.Fatal(err)
	}
	rows, _ = pool.List(t.Context(), library.RecommendationQuery{CategoryIDs: []int64{2}, UserID: 1, Limit: 10})
	if len(rows) != 0 {
		t.Errorf("after forget %d rows", len(rows))
	}
}

func TestRecommendations_AutoAddRecordCountsPerDayAndRemembers(t *testing.T) {
	opened, _ := newLibrary(t)
	pool := library.NewRecommendations(opened)
	record := library.AutoAddRecord{CategoryID: 1, Kind: "movie", Provider: "tmdb", ExternalID: "a", Title: "Film a", Type: "trending", Rating: 8, Votes: 900, AddedAt: 1000}
	later := record
	later.ExternalID, later.AddedAt = "b", 5000
	for _, one := range []library.AutoAddRecord{record, record, later} {
		if err := pool.RecordAutoAdd(t.Context(), one); err != nil {
			t.Fatal(err)
		}
	}
	if count, err := pool.AutoAddedSince(t.Context(), 1, 2000); err != nil || count != 1 {
		t.Errorf("since 2000 = %d, %v", count, err)
	}
	if count, err := pool.AutoAddedSince(t.Context(), 1, 0); err != nil || count != 2 {
		t.Errorf("since 0 = %d, %v", count, err)
	}
	if keys, err := pool.AutoAddedKeys(t.Context(), 1); err != nil || !keys[library.AutoAddKey("movie", "tmdb", "a")] {
		t.Errorf("added keys = %v, %v", keys, err)
	}
	if keys, _ := pool.AutoAddedKeys(t.Context(), 2); keys[library.AutoAddKey("movie", "tmdb", "a")] {
		t.Error("another library was told it was added")
	}
}

func TestRecommendations_HeldIsEmptyForAnUnknownProviderID(t *testing.T) {
	opened, _ := newLibrary(t)
	workID, monitored, err := library.NewRecommendations(opened).Held(t.Context(), "tmdb:movie", "404")
	if err != nil || workID != 0 || monitored {
		t.Errorf("held = %d, %v, %v", workID, monitored, err)
	}
}

func TestRecommendations_CollectionCandidatesAreUnwantedMembersOfCollectionsTheLibraryHolds(t *testing.T) {
	opened, _ := newLibrary(t)
	pool := library.NewRecommendations(opened)
	err := opened.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		for _, statement := range []string{
			`INSERT INTO work (id, media_type, canonical_title, sort_title, original_language, year, added_at, updated_at) VALUES
			  (1, 'movie', 'Saga One', 'saga one', 'en', 2001, 1, 1), (2, 'movie', 'Saga Two', 'saga two', 'en', 2003, 1, 1),
			  (3, 'movie', 'Saga Three', 'saga three', 'en', 2005, 1, 1), (4, 'movie', 'Lone', 'lone', 'en', 2005, 1, 1)`,
			`INSERT INTO work_external_id (provider, external_id, work_id, first_seen_at) VALUES ('tmdb', '1', 1, 1), ('tmdb', '2', 2, 1), ('tmdb', '3', 3, 1), ('tmdb', '4', 4, 1)`,
			`INSERT INTO collection (id, media_type, name, kind, source, added_at) VALUES (1, 'movie', 'Saga', 'franchise', 'tmdb', 1), (2, 'movie', 'Other', 'franchise', 'tmdb', 1)`,
			`INSERT INTO collection_external_id (provider, external_id, collection_id) VALUES ('tmdb', 'c1', 1), ('tmdb', 'c2', 2)`,
			`INSERT INTO collection_member (collection_id, work_id, ord) VALUES (1, 1, 1), (1, 2, 2), (1, 3, 3), (2, 4, 1)`,
			`INSERT INTO desired_item (work_id, category_id, profile_id, monitored, state) VALUES (1, 5, 1, 1, 'COMPLETE'), (3, 5, 1, 1, 'MISSING')`,
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := pool.CollectionCandidates(t.Context(), 5, "movie", 10)
	if err != nil {
		t.Fatal(err)
	}
	want := []library.CollectionCandidate{{Collection: "Saga", Title: "Saga Two", OriginalLanguage: "en", Provider: "tmdb", ExternalID: "2", WorkID: 2, Year: 2003}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("candidates = %+v, want %+v", got, want)
	}
}

func TestRecommendations_TasteIsTheMostHeldArtistsAndGenresOfOneLibrary(t *testing.T) {
	opened, _ := newLibrary(t)
	pool := library.NewRecommendations(opened)
	err := opened.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		for _, statement := range []string{
			`INSERT INTO work (id, media_type, canonical_title, sort_title, original_language, year, added_at, updated_at) VALUES
			  (1, 'music', 'One', 'one', '', 2001, 1, 1), (2, 'music', 'Two', 'two', '', 2003, 1, 1), (3, 'music', 'Three', 'three', '', 2005, 1, 1), (4, 'music', 'Elsewhere', 'elsewhere', '', 2005, 1, 1)`,
			`INSERT INTO person (id, name, sort_name, added_at) VALUES (1, 'Ada Quill', 'Quill, Ada', 1), (2, 'Bo Rend', 'Rend, Bo', 1)`,
			`INSERT INTO credit (person_id, work_id, role) VALUES (1, 1, 'artist'), (1, 2, 'artist'), (2, 3, 'artist'), (2, 4, 'artist')`,
			`INSERT INTO desired_item (work_id, category_id, profile_id, monitored, state) VALUES (1, 5, 1, 1, 'COMPLETE'), (2, 5, 1, 1, 'COMPLETE'), (3, 5, 1, 1, 'COMPLETE'), (4, 6, 1, 1, 'COMPLETE')`,
			`INSERT INTO media_object (id, size_bytes, quick_hash, first_seen_at) VALUES (1, 1, 'a', 1), (2, 1, 'b', 1), (3, 1, 'c', 1), (4, 1, 'd', 1)`,
			`INSERT INTO work_file (work_id, media_object_id, first_seen_at) VALUES (1, 1, 1), (2, 2, 1), (3, 3, 1), (4, 4, 1)`,
			`INSERT INTO tag (id, name, slug, source, genre_tree) VALUES (1, 'Folk', 'folk', 'test', 'music'), (2, 'Jazz', 'jazz', 'test', 'music'), (3, 'Owned', 'owned', 'test', '')`,
			`INSERT INTO tag_assignment (tag_id, subject_type, subject_id, source) VALUES (1, 'work', 1, 'test'), (1, 'work', 2, 'test'), (2, 'work', 3, 'test'), (3, 'work', 1, 'test'), (2, 'work', 4, 'test')`,
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	artists, err := pool.TopHeldArtists(t.Context(), 5, 5)
	if want := []string{"Ada Quill", "Bo Rend"}; err != nil || !reflect.DeepEqual(artists, want) {
		t.Errorf("artists = %v, %v; want %v", artists, err, want)
	}
	genres, err := pool.TopGenres(t.Context(), 5, 5)
	if want := []string{"Folk", "Jazz"}; err != nil || !reflect.DeepEqual(genres, want) {
		t.Errorf("genres = %v, %v; want %v", genres, err, want)
	}
}

func TestRecommendations_IgnoreHeldWorkNamesEveryIDItHasAndUndoes(t *testing.T) {
	opened, _ := newLibrary(t)
	result, err := library.NewSeries(opened).Upsert(t.Context(), time.Unix(100, 0), library.SeriesWrite{
		Work: library.WorkIdentity{MediaType: "movie", CanonicalTitle: "Invented Film", SortTitle: "invented film"},
		IDs:  []library.ExternalIDWrite{{Provider: "tmdb", ExternalID: "11", Confidence: 1}, {Provider: "imdb", ExternalID: "tt11", Confidence: 1}},
	})
	if err != nil {
		t.Fatal(err)
	}
	pool := library.NewRecommendations(opened)
	if _, err := pool.IgnoreHeld(t.Context(), 7, false, result.WorkID, "", true, 5); err != nil {
		t.Fatal(err)
	}
	keys, err := pool.IgnoredKeys(t.Context(), 7, "movie")
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]bool{"tmdb:11": true, "imdb:tt11": true}; !reflect.DeepEqual(keys, want) {
		t.Errorf("ignored = %v, want %v", keys, want)
	}
	if _, err := pool.IgnoreHeld(t.Context(), 7, false, result.WorkID, "", false, 6); err != nil {
		t.Fatal(err)
	}
	if keys, _ = pool.IgnoredKeys(t.Context(), 7, "movie"); len(keys) != 0 {
		t.Errorf("after undo = %v", keys)
	}
}

func TestRecommendations_StoppingAnIgnoreReportsWhetherTheWorkWasMonitoredAndStateListsIt(t *testing.T) {
	opened, _ := newLibrary(t)
	pool := library.NewRecommendations(opened)
	var ids [2]int64
	for index, monitored := range []int{1, 0} {
		result, err := library.NewSeries(opened).Upsert(t.Context(), time.Unix(100, 0), library.SeriesWrite{
			Work: library.WorkIdentity{MediaType: "movie", CanonicalTitle: fmt.Sprintf("Invented Film %d", index), SortTitle: fmt.Sprintf("invented film %d", index)},
			IDs:  []library.ExternalIDWrite{{Provider: "tmdb", ExternalID: fmt.Sprint(20 + index), Confidence: 1}},
		})
		if err != nil {
			t.Fatal(err)
		}
		ids[index] = result.WorkID
		err = opened.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `INSERT INTO desired_item (work_id, category_id, profile_id, monitored, state) VALUES (?, 5, 1, ?, 'MISSING')`, result.WorkID, monitored)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.IgnoreHeld(t.Context(), 7, false, result.WorkID, "", true, 5); err != nil {
			t.Fatal(err)
		}
	}
	state, _, err := pool.IgnoredState(t.Context(), 7, "movie", paginate.TextCursor{}, 50)
	if err != nil {
		t.Fatal(err)
	}
	if want := []library.IgnoredHeld{{ID: ids[0]}, {ID: ids[1]}}; !reflect.DeepEqual(state.Works, want) {
		t.Errorf("works = %v, want %v", state.Works, want)
	}
	for index, want := range []bool{true, false} {
		got, err := pool.IgnoreHeld(t.Context(), 7, false, ids[index], "", false, 6)
		if err != nil || got != want {
			t.Errorf("work %d: was monitored = %v, %v; want %v", index, got, err, want)
		}
	}
}

// An ignore recorded for one media type hides nothing of another type, even with the same provider id.
func TestRecommendations_ADismissalOnlyHidesItsOwnMediaType(t *testing.T) {
	opened, _ := newLibrary(t)
	pool := library.NewRecommendations(opened)
	for _, category := range []int64{1, 2} {
		ref := library.FeedRef{CategoryID: category, Kind: "movie", Type: "trending"}
		if err := pool.ReplaceFeed(t.Context(), ref, []library.PoolItem{poolItem("a", 1)}, library.FeedState{FeedRef: ref}, 100); err != nil {
			t.Fatal(err)
		}
	}
	if err := pool.Dismiss(t.Context(), library.RecommendationDismissal{UserID: 7, MediaType: "movie", Kind: "any", Provider: "tmdb", ExternalID: "a", CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	rows, err := pool.List(t.Context(), library.RecommendationQuery{
		CategoryIDs: []int64{1, 2}, MediaTypes: map[int64]string{1: "movie", 2: "tv"}, UserID: 7, Limit: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].CategoryID != 2 {
		t.Errorf("listed %d rows %+v, want only the tv library's copy", len(rows), rows)
	}
}

// Which of many ids carry an exclusion is answered by provider and id together, from one read per chunk.
func TestExclusions_ExcludedAmongMatchesProviderAndID(t *testing.T) {
	opened, _ := newLibrary(t)
	exclusions := library.NewExclusions(opened)
	if err := exclusions.Exclude(t.Context(), time.Unix(1, 0), "movie", "Gone", []library.ExternalIDWrite{{Provider: "tmdb", ExternalID: "10"}}); err != nil {
		t.Fatal(err)
	}
	got, err := exclusions.ExcludedAmong(t.Context(), []library.ExternalIDWrite{
		{Provider: "tmdb", ExternalID: "10"}, {Provider: "tvdb", ExternalID: "10"}, {Provider: "tmdb", ExternalID: "11"}, {Provider: "tmdb", ExternalID: "10"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[library.ExternalIDWrite]bool{{Provider: "tmdb", ExternalID: "10"}: true}; !reflect.DeepEqual(got, want) {
		t.Errorf("excluded = %v, want %v", got, want)
	}
}

// An item crediting a person or organisation the viewer favoured ranks as popularity times three, for that viewer only,
// and paging by the effective rank neither skips nor repeats.
func TestRecommendations_AFavouriteCreditTriplesTheRankForItsViewer(t *testing.T) {
	opened, _ := newLibrary(t)
	pool := library.NewRecommendations(opened)
	ref := library.FeedRef{CategoryID: 1, Kind: "adult", Type: "trending"}
	named := func(id string, popularity float64, credits ...library.PoolCredit) library.PoolItem {
		item := poolItem(id, popularity)
		item.Credits = credits
		return item
	}
	items := []library.PoolItem{
		named("top", 90),
		named("person", 40, library.PoolCredit{Provider: "stashdb", ExternalID: "p1", Name: "Invented Performer"}),
		named("studio", 20, library.PoolCredit{Organisation: true, Name: "Invented Studio"}),
		named("plain", 50),
		named("author", 35, library.PoolCredit{Name: "invented AUTHOR"}),
	}
	if err := pool.ReplaceFeed(t.Context(), ref, items, library.FeedState{FeedRef: ref}, 100); err != nil {
		t.Fatal(err)
	}
	exec := func(statement string, args ...any) {
		t.Helper()
		if _, err := opened.WriteDB().ExecContext(t.Context(), statement, args...); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	exec(`INSERT INTO person (id, name, sort_name, added_at) VALUES (1, 'Invented Performer', 'invented performer', 0)`)
	exec(`INSERT INTO person_external_id (provider, external_id, person_id) VALUES ('stashdb', 'p1', 1)`)
	exec(`INSERT INTO organisation (id, name, sort_name, kind) VALUES (1, 'Invented Studio', 'invented studio', 'studio')`)
	exec(`INSERT INTO person (id, name, sort_name, added_at) VALUES (2, 'Invented Author', 'invented author', 0)`)
	exec(`INSERT INTO favorite (user_id, subject_type, subject_id, created_at) VALUES (7, 'person', 1, 0), (7, 'person', 2, 0), (7, 'organisation', 1, 0)`)

	paged := func(user int64) []string {
		query := library.RecommendationQuery{CategoryIDs: []int64{1}, UserID: user, Limit: 1}
		var seen []string
		for range 10 {
			page, err := pool.List(t.Context(), query)
			if err != nil || len(page) == 0 {
				break
			}
			seen = append(seen, ids(page)...)
			query.After = &library.RecommendationCursor{Rank: page[0].Rank, ID: page[0].ID}
		}
		return seen
	}
	if got, want := paged(7), []string{"person", "author", "top", "studio", "plain"}; !reflect.DeepEqual(got, want) {
		t.Errorf("a favouriting viewer sees %v, want %v (person 120, author 105, top 90, studio 60, plain 50)", got, want)
	}
	if got, want := paged(8), []string{"top", "plain", "person", "author", "studio"}; !reflect.DeepEqual(got, want) {
		t.Errorf("another viewer sees %v, want %v", got, want)
	}
}

func TestRecommendations_AnOwnRowListsWhatItsSourcesNamedAndWhatElseMatchesAndStaysOutOfTheLists(t *testing.T) {
	opened, _ := newLibrary(t)
	pool := library.NewRecommendations(opened)
	store := func(list string, items ...library.PoolItem) {
		t.Helper()
		ref := library.FeedRef{CategoryID: 1, Kind: "movie", Type: list}
		if err := pool.ReplaceFeed(t.Context(), ref, items, library.FeedState{FeedRef: ref, RefreshedAt: 100, PopularityMax: 50}, 100); err != nil {
			t.Fatal(err)
		}
	}
	matching := func(id string, popularity float64, year int64, rating float64) library.PoolItem {
		item := poolItem(id, popularity)
		item.Year, item.Rating, item.Votes, item.OriginalLanguage = year, rating, 100, "ko"
		return item
	}
	crowded := matching("crowded", 6, 2003, 8)
	crowded.Votes = 1000
	store("trending", matching("held", 9, 2001, 8), matching("old", 8, 1980, 9), matching("weak", 7, 2002, 3), crowded)
	store("row:abc", matching("rowed", 1, 1990, 2))
	list := func(row *library.PoolRow, kind string) []string {
		t.Helper()
		rows, err := pool.List(t.Context(), library.RecommendationQuery{CategoryIDs: []int64{1}, UserID: 7, Limit: 10, Row: row, Type: kind})
		if err != nil {
			t.Fatal(err)
		}
		return ids(rows)
	}
	row := library.PoolRow{List: "row:abc", MatchPool: true, Genre: "drama", Language: "ko", YearFrom: 2000, YearTo: 2010, MinRating: 7, MinVotes: 50, MaxVotes: 100}
	if got, want := list(&row, ""), []string{"held", "rowed"}; !reflect.DeepEqual(got, want) {
		t.Errorf("row = %v, want %v", got, want)
	}
	row.MatchPool = false
	if got, want := list(&row, ""), []string{"rowed"}; !reflect.DeepEqual(got, want) {
		t.Errorf("row of its sources only = %v, want %v", got, want)
	}
	if got, want := list(nil, ""), []string{"held", "old", "weak", "crowded"}; !reflect.DeepEqual(got, want) {
		t.Errorf("lists = %v, want %v", got, want)
	}
	if got, want := list(&library.PoolRow{List: "row:abc", MatchPool: true, Order: "rating"}, ""), []string{"old", "crowded", "held", "weak", "rowed"}; !reflect.DeepEqual(got, want) {
		t.Errorf("by rating = %v, want %v", got, want)
	}
	scales, err := pool.FeedScales(t.Context(), 1)
	if err != nil || scales[""] != 50 {
		t.Errorf("scales = %v, %v", scales, err)
	}
	if err := pool.PruneFeeds(t.Context(), 1, "row:", 101); err != nil {
		t.Fatal(err)
	}
	if got := list(&library.PoolRow{List: "row:abc"}, ""); len(got) != 0 {
		t.Errorf("pruned row still lists %v", got)
	}
	if got := list(nil, "trending"); len(got) != 4 {
		t.Errorf("the lists lost %v", got)
	}
}

func TestRecommendations_TheFirstChoicesOfARowAreFavouritedPeopleAndHeldTitles(t *testing.T) {
	opened, _ := newLibrary(t)
	pool := library.NewRecommendations(opened)
	err := opened.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		for _, statement := range []string{
			`INSERT INTO person (id, name, sort_name, added_at) VALUES (1, 'Ann Example', 'Example, Ann', 0), (2, 'Bo Other', 'Other, Bo', 0)`,
			`INSERT INTO person_external_id (person_id, provider, external_id) VALUES (1, 'tmdb', '11'), (2, 'tmdb', '22')`,
			`INSERT INTO favorite (user_id, subject_type, subject_id, created_at) VALUES (7, 'person', 1, 0), (8, 'person', 2, 0)`,
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	people, err := pool.FavouredPeople(t.Context(), 7, "tmdb", 10)
	if want := []library.NamedID{{ExternalID: "11", Name: "Ann Example"}}; err != nil || !reflect.DeepEqual(people, want) {
		t.Errorf("people = %+v, %v", people, err)
	}
	if held, err := pool.HeldTitles(t.Context(), 1, "tmdb:movie", 10); err != nil || len(held) != 0 {
		t.Errorf("held of an empty library = %+v, %v", held, err)
	}
}

func TestRecommendations_WhatARowAddedIsRecordedApartFromTheLibrarysOwnCeiling(t *testing.T) {
	opened, _ := newLibrary(t)
	pool := library.NewRecommendations(opened)
	err := opened.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO work (id, media_type, canonical_title, sort_title, original_language, year, added_at, updated_at)
		  VALUES (7, 'movie', 'Saga One', 'saga one', 'en', 2001, 1, 1)`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	base := library.AutoAddRecord{CategoryID: 1, Kind: "movie", Provider: "tmdb", Title: "Film", Rating: 8, Votes: 9}
	for _, one := range []struct {
		id, listType string
		workID, at   int64
	}{{"a", "trending", 7, 1000}, {"b", "auto:3", 7, 2000}, {"c", "auto:3", 99, 5000}, {"d", "auto:4", 7, 6000}} {
		record := base
		record.ExternalID, record.Type, record.WorkID, record.AddedAt = one.id, one.listType, one.workID, one.at
		if err := pool.RecordAutoAdd(t.Context(), record); err != nil {
			t.Fatal(err)
		}
	}
	if count, err := pool.AutoAddedSince(t.Context(), 1, 0); err != nil || count != 1 {
		t.Errorf("the library's own = %d, %v", count, err)
	}
	if count, err := pool.AutoAddedOfTypeSince(t.Context(), 1, "auto:3", 3000); err != nil || count != 1 {
		t.Errorf("row 3 since 3000 = %d, %v", count, err)
	}
	got, err := pool.RowAdditions(t.Context(), 2)
	want := []library.RowAddition{
		{CategoryID: 1, Type: "auto:4", Title: "Film", WorkID: 7, AddedAt: 6000, Held: true},
		{CategoryID: 1, Type: "auto:3", Title: "Film", WorkID: 99, AddedAt: 5000},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("additions = %+v, %v", got, err)
	}
}
