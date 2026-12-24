package library_test

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/identify/findings"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/listfilter"
)

func TestListWorks_FiltersNarrowToWhatWasAsked(t *testing.T) {
	opened, _ := newLibrary(t)
	works := library.NewWorks(opened)

	createWork(t, opened, "music", "amber rivers")
	createWork(t, opened, "music", "broken signals")
	createWork(t, opened, "tv", "amber gardens")

	page, err := works.List(t.Context(), library.WorkFilter{MediaType: "music"},
		library.WorkCursor{}, 100)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(page) != 2 {
		t.Fatalf("got %d works, want the 2 music ones", len(page))
	}
	for _, work := range page {
		if work.MediaType != "music" {
			t.Errorf("work %d is %s, which the filter excluded", work.ID, work.MediaType)
		}
	}
}

// An unset filter must not narrow anything, or the list silently hides rows a user did
// not ask to hide.
func TestListWorks_AnUnsetFilterExcludesNothing(t *testing.T) {
	opened, _ := newLibrary(t)
	works := library.NewWorks(opened)

	createWork(t, opened, "music", "amber rivers")
	createWork(t, opened, "tv", "broken signals")

	page, err := works.List(t.Context(), library.WorkFilter{}, library.WorkCursor{}, 100)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(page) != 2 {
		t.Errorf("got %d works, want both: an empty filter is not a filter", len(page))
	}
}

func TestListWorks_FiltersCombineWithAnd(t *testing.T) {
	opened, _ := newLibrary(t)
	works := library.NewWorks(opened)

	wanted := createWork(t, opened, "music", "amber rivers")
	write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
		return q.UpdateWorkTimestamp(ctx, librarydb.UpdateWorkTimestampParams{ID: wanted.ID, UpdatedAt: 2})
	})
	createWork(t, opened, "tv", "amber gardens")
	createWork(t, opened, "music", "zenith machines")

	page, err := works.List(t.Context(),
		library.WorkFilter{MediaType: "music", TitlePrefix: "a"}, library.WorkCursor{}, 100)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(page) != 1 || page[0].ID != wanted.ID {
		t.Errorf("got %d works, want only %d: the two filters must both apply", len(page), wanted.ID)
	}
}

func linkRootFolder(t *testing.T, opened *store.Store, workID, rootFolderID int64) {
	t.Helper()
	write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
		return q.LinkWorkRootFolder(ctx, librarydb.LinkWorkRootFolderParams{
			WorkID: workID, RootFolderID: rootFolderID, FirstSeenAt: firstSeen.Unix(),
		})
	})
}

func TestListWorks_RootFolderFilterNarrowsToLinkedWorks(t *testing.T) {
	opened, _ := newLibrary(t)
	works := library.NewWorks(opened)

	inRoot1 := createWork(t, opened, "music", "amber rivers")
	inRoot2 := createWork(t, opened, "music", "broken signals")
	linkRootFolder(t, opened, inRoot1.ID, 1)
	linkRootFolder(t, opened, inRoot2.ID, 2)

	page, err := works.List(t.Context(), library.WorkFilter{RootFolderIDs: []int64{1}}, library.WorkCursor{}, 100)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(page) != 1 || page[0].ID != inRoot1.ID {
		t.Errorf("got %+v, want only the work linked to root folder 1", page)
	}
}

// A nil filter must be unfiltered, but a non-nil empty slice -- "the caller has no
// visible root folders at all" -- must match nothing. The two are easy to conflate
// since len() cannot distinguish them.
func TestListWorks_EmptyNonNilRootFolderFilterMatchesNothing(t *testing.T) {
	opened, _ := newLibrary(t)
	works := library.NewWorks(opened)

	work := createWork(t, opened, "music", "amber rivers")
	linkRootFolder(t, opened, work.ID, 1)

	nilFiltered, err := works.List(t.Context(), library.WorkFilter{RootFolderIDs: nil}, library.WorkCursor{}, 100)
	if err != nil {
		t.Fatalf("List (nil): %v", err)
	}
	if len(nilFiltered) != 1 {
		t.Errorf("nil RootFolderIDs excluded a row, want unfiltered: got %+v", nilFiltered)
	}

	emptyFiltered, err := works.List(t.Context(), library.WorkFilter{RootFolderIDs: []int64{}}, library.WorkCursor{}, 100)
	if err != nil {
		t.Fatalf("List (empty): %v", err)
	}
	if len(emptyFiltered) != 0 {
		t.Errorf("empty non-nil RootFolderIDs = %+v, want nothing visible to mean nothing returned", emptyFiltered)
	}
}

// The confirmed bug private/next.md named: a subscription-discovered work has a
// desired_item.category_id but no work_root_folder row at all (nothing ever calls
// LinkWorkRootFolder for it), so it must still surface when the caller's visible
// categories are passed alongside their visible root folders -- neither alone is
// enough, since a work can have either or both.
func TestListWorks_CategoryFilterFindsASubscriptionDiscoveredWorkWithNoRootFolder(t *testing.T) {
	opened, _ := newLibrary(t)
	works := library.NewWorks(opened)
	desired := library.NewDesired(opened)

	scanned := createWork(t, opened, "music", "amber rivers")
	linkRootFolder(t, opened, scanned.ID, 1)

	subscribed := createWork(t, opened, "music", "broken signals")
	if _, err := desired.EnsureAlbumItem(t.Context(), library.AlbumRequest{
		WorkID: subscribed.ID, CategoryID: 9, ProfileID: 1, Monitored: true,
	}); err != nil {
		t.Fatalf("EnsureAlbumItem: %v", err)
	}

	page, err := works.List(t.Context(),
		library.WorkFilter{RootFolderIDs: []int64{1}, CategoryIDs: []int64{9}}, library.WorkCursor{}, 100)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(page) != 2 {
		t.Fatalf("got %d works, want both the scanned and the subscription-discovered one: %+v", len(page), page)
	}

	// The subscription-discovered work must NOT appear if its category is not
	// in the caller's visible set -- the fix must not leak everything with any
	// desired_item row, only what the caller's own categories admit.
	restricted, err := works.List(t.Context(),
		library.WorkFilter{RootFolderIDs: []int64{1}, CategoryIDs: []int64{}}, library.WorkCursor{}, 100)
	if err != nil {
		t.Fatalf("List (restricted): %v", err)
	}
	if len(restricted) != 1 || restricted[0].ID != scanned.ID {
		t.Errorf("got %+v, want only the scanned work once the subscription's category is not visible", restricted)
	}
}

// Sort titles repeat, so a page boundary lands inside a group. Mutation-testing the id
// tie-break away drops 230 of 250 rows silently (notes section 11).
func TestListWorks_PaginationWalksEveryRowExactlyOnce(t *testing.T) {
	const total = 250
	const pageSize = 20

	opened, _ := newLibrary(t)
	works := library.NewWorks(opened)
	// One sort title for all of them, which is the case that breaks.
	for range total {
		createWork(t, opened, "music", "Greatest Hits")
	}

	seen := make(map[int64]int, total)
	cursor := library.WorkCursor{}
	for page := 0; ; page++ {
		if page > total {
			t.Fatal("pagination did not terminate; the cursor is not advancing")
		}

		rows, err := works.List(t.Context(), library.WorkFilter{}, cursor, pageSize)
		if err != nil {
			t.Fatalf("page %d: %v", page, err)
		}
		if len(rows) == 0 {
			break
		}
		for _, row := range rows {
			seen[row.ID]++
		}
		last := rows[len(rows)-1]
		cursor = library.WorkCursor{SortTitle: last.SortTitle, ID: last.ID}
	}

	if len(seen) != total {
		t.Errorf("walked %d distinct works, want %d -- %d skipped",
			len(seen), total, total-len(seen))
	}
	for id, times := range seen {
		if times != 1 {
			t.Errorf("work %d returned %d times", id, times)
		}
	}
}

func TestListWorks_ArtistIsThePersonCreditedInTheArtistRole(t *testing.T) {
	opened, _ := newLibrary(t)
	works := library.NewWorks(opened)
	people := library.NewPeople(opened)

	credited := createWork(t, opened, "music", "KI Pecezinu")
	uncredited := createWork(t, opened, "music", "Unknown Pleasures")

	personID, err := people.ResolvePerson(t.Context(), firstSeen, library.PersonLink{
		Provider: "musicbrainz:artist", ExternalID: "artist-1",
		Person: library.PersonIdentity{Name: "Katupoken"},
	})
	if err != nil {
		t.Fatalf("ResolvePerson: %v", err)
	}
	if err := people.AddLeadCredit(t.Context(), credited.ID, personID, "artist"); err != nil {
		t.Fatalf("AddCredit: %v", err)
	}
	// A non-artist role must not surface as the list's artist column.
	if err := people.AddCredit(t.Context(), uncredited.ID, personID, "producer", 0); err != nil {
		t.Fatalf("AddCredit: %v", err)
	}

	page, err := works.List(t.Context(), library.WorkFilter{}, library.WorkCursor{}, 100)
	if err != nil {
		t.Fatalf("List: %v", err)
	}

	byID := make(map[int64]library.WorkListRow, len(page))
	for _, row := range page {
		byID[row.ID] = row
	}
	if !byID[credited.ID].Artist.Valid || byID[credited.ID].Artist.String != "Katupoken" {
		t.Errorf("Artist for the artist-credited work = %+v, want Katupoken", byID[credited.ID].Artist)
	}
	if byID[uncredited.ID].Artist.Valid {
		t.Errorf("Artist for the producer-only work = %+v, want no artist credit", byID[uncredited.ID].Artist)
	}
}

func TestListWorks_SortByYearOrdersAndPaginatesWithTies(t *testing.T) {
	opened, _ := newLibrary(t)
	works := library.NewWorks(opened)

	// Two works share a year, so the id tie-break must still walk every row
	// exactly once (same reasoning as the sort_title pagination test above).
	older := createWorkWithYear(t, opened, "Older Album", 1990)
	tiedA := createWorkWithYear(t, opened, "Tied Album A", 2000)
	tiedB := createWorkWithYear(t, opened, "Tied Album B", 2000)
	newer := createWorkWithYear(t, opened, "Newer Album", 2010)

	filter := library.WorkFilter{Sort: library.WorkSortYear}
	var seen []int64
	cursor := library.WorkCursor{}
	for {
		page, err := works.List(t.Context(), filter, cursor, 1)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if len(page) == 0 {
			break
		}
		last := page[0]
		seen = append(seen, last.ID)
		cursor = library.WorkCursor{SortYear: last.Year.Int64, ID: last.ID}
	}

	if len(seen) != 4 {
		t.Fatalf("walked %d works, want 4", len(seen))
	}
	if seen[0] != older.ID || seen[3] != newer.ID {
		t.Errorf("order = %v, want %d first and %d last (ascending by year)", seen, older.ID, newer.ID)
	}
	orderedForward := seen[1] == tiedA.ID && seen[2] == tiedB.ID
	orderedBackward := seen[1] == tiedB.ID && seen[2] == tiedA.ID
	if !orderedForward && !orderedBackward {
		t.Errorf("order = %v, want the two tied-year works in the middle, each exactly once", seen)
	}
}

// The Albums view groups by artist, so every album of one artist must arrive
// together, titles in order within, and a page boundary inside a group must
// not drop or repeat a row -- walked one row per page to force every boundary.
func TestListWorks_SortByArtistGroupsThenOrdersByTitleAcrossPages(t *testing.T) {
	opened, queries := newLibrary(t)
	works := library.NewWorks(opened)

	people := library.NewPeople(opened)
	setArtist := func(workID int64, sortName string) {
		t.Helper()
		personID := resolvePersonNamed(t, people, "artist-"+sortName, sortName)
		if err := queries.SetWorkLeadPerson(t.Context(), librarydb.SetWorkLeadPersonParams{
			LeadPersonID:       sql.NullInt64{Int64: personID, Valid: true},
			LeadPersonSortName: sql.NullString{String: sortName, Valid: true},
			ID:                 workID,
		}); err != nil {
			t.Fatalf("SetWorkLeadPerson: %v", err)
		}
	}
	pipoB := createWork(t, opened, "music", "Kebilegev Bibihi")
	hekaW := createWork(t, opened, "music", "Zanuvode")
	pipoA := createWork(t, opened, "music", "Aretimok")
	hekaA := createWork(t, opened, "music", "Dumucamoko")
	unknown := createWork(t, opened, "music", "Zebra")
	unknownFirst := createWork(t, opened, "music", "Abacus")
	lower := createWork(t, opened, "music", "Tavel")
	setArtist(lower.ID, "bokaru")
	setArtist(pipoB.ID, "P!po")
	setArtist(hekaW.ID, "Heka")
	setArtist(pipoA.ID, "P!po")
	setArtist(hekaA.ID, "Heka")

	filter := library.WorkFilter{Sort: library.WorkSortArtist}
	var seen []int64
	cursor := library.WorkCursor{}
	for range 10 {
		page, err := works.List(t.Context(), filter, cursor, 1)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if len(page) == 0 {
			break
		}
		last := page[0]
		seen = append(seen, last.ID)
		cursor = library.WorkCursor{SortArtist: last.ArtistSortName, SortTitle: last.SortTitle, ID: last.ID}
	}

	// A work with no artist sorts last (R2.0 finding 12), titles in order there too; case is ignored.
	want := []int64{lower.ID, hekaA.ID, hekaW.ID, pipoA.ID, pipoB.ID, unknownFirst.ID, unknown.ID}
	if !slices.Equal(seen, want) {
		t.Errorf("order = %v, want %v", seen, want)
	}
}

func TestListWorks_SortDirectionDescendingReversesOrder(t *testing.T) {
	opened, _ := newLibrary(t)
	works := library.NewWorks(opened)

	older := createWorkWithYear(t, opened, "Older Album", 1990)
	newer := createWorkWithYear(t, opened, "Newer Album", 2010)

	page, err := works.List(t.Context(),
		library.WorkFilter{Sort: library.WorkSortYear, Direction: library.SortDescending},
		library.WorkCursor{}, 100)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(page) != 2 || page[0].ID != newer.ID || page[1].ID != older.ID {
		t.Errorf("descending order = %+v, want %d then %d", page, newer.ID, older.ID)
	}
}

// The one thing todo 4.20's Fresh filter must get right: a full day-precision
// date on or after the cutoff matches, a year-only or month-only date never
// does (day precision is the whole point), and a work with no date at all
// is silently excluded rather than erroring.
func TestListWorks_FreshFiltersToDayPreciseRecentReleases(t *testing.T) {
	opened, _ := newLibrary(t)
	works := library.NewWorks(opened)

	recent := createWorkWithDate(t, opened, "Recent Release", "2026-09-05")
	createWorkWithDate(t, opened, "Old Release", "1997-05-21")
	createWorkWithDate(t, opened, "Year Only Release", "2026")
	createWork(t, opened, "music", "No Date At All")

	page, err := works.List(t.Context(), library.WorkFilter{FreshSince: "2026-09-01"}, library.WorkCursor{}, 100)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(page) != 1 || page[0].ID != recent.ID {
		t.Fatalf("Fresh page = %+v, want only %q (%d)", page, "Recent Release", recent.ID)
	}
}

// A work an RSS feed showed a release for inside the window is fresh without a release date.
func TestListWorks_FreshIncludesWorksRSSShowedRecently(t *testing.T) {
	opened, _ := newLibrary(t)
	seen := createWork(t, opened, "music", "Seen On RSS")
	stale := createWork(t, opened, "music", "Seen Long Ago")
	createWork(t, opened, "music", "Never Seen")
	for work, at := range map[int64]int64{seen.ID: 2_000, stale.ID: 10} {
		item := createDesired(t, opened, work, "SET", 10)
		write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
			return q.RecordRSSSighting(ctx, librarydb.RecordRSSSightingParams{DesiredItemID: item.ID, SeenAt: at})
		})
	}

	page, err := library.NewWorks(opened).List(t.Context(),
		library.WorkFilter{FreshSince: "2026-09-01", FreshRSSSince: 1_000}, library.WorkCursor{}, 100)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(page) != 1 || page[0].ID != seen.ID {
		t.Fatalf("Fresh page = %+v, want only the work RSS showed inside the window (%d)", page, seen.ID)
	}
}

// The Wanted screen's own filter (2026-09-11): monitored and not COMPLETE
// includes a work, an unmonitored one is excluded even with the same state,
// and a monitored-but-COMPLETE one is excluded too -- COMPLETE means nothing
// is missing, so it is not "wanted" regardless of monitored. wanted_state
// comes back set only for the row that actually matched.
func TestListWorks_WantedFiltersToMonitoredIncompleteDesiredItems(t *testing.T) {
	opened, _ := newLibrary(t)
	works := library.NewWorks(opened)

	missing := createWork(t, opened, "music", "Missing Album")
	addTrack(t, opened, missing.ID)
	createDesired(t, opened, missing.ID, "SET", 10)

	complete := createWork(t, opened, "music", "Complete Album")
	addTrack(t, opened, complete.ID)
	completeItem := createDesired(t, opened, complete.ID, "SET", 10)
	write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
		return q.SetDesiredItemState(ctx, librarydb.SetDesiredItemStateParams{
			ID: completeItem.ID, State: "COMPLETE", PresentCount: 10,
		})
	})

	unmonitored := createWork(t, opened, "music", "Unmonitored Album")
	addTrack(t, opened, unmonitored.ID)
	unmonitoredItem := createDesired(t, opened, unmonitored.ID, "SET", 10)
	write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
		return q.SetDesiredItemMonitored(ctx, librarydb.SetDesiredItemMonitoredParams{
			ID: unmonitoredItem.ID, Monitored: 0,
		})
	})

	createWork(t, opened, "music", "No Desired Item At All")

	// M1d: an album below its cutoff is Wanted -> Cutoff Unmet, never Missing.
	belowCutoff := createWork(t, opened, "music", "Below Cutoff Album")
	addTrack(t, opened, belowCutoff.ID)
	belowItem := createDesired(t, opened, belowCutoff.ID, "SET", 10)
	write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
		return q.SetDesiredItemState(ctx, librarydb.SetDesiredItemStateParams{
			ID: belowItem.ID, State: "UPGRADABLE", PresentCount: 10,
		})
	})

	page, err := works.List(t.Context(), library.WorkFilter{WantedOnly: true}, library.WorkCursor{}, 100)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(page) != 1 || page[0].ID != missing.ID {
		t.Fatalf("wanted page = %+v, want only %q (%d)", page, "Missing Album", missing.ID)
	}
	cutoff, err := works.List(t.Context(), library.WorkFilter{CutoffUnmetOnly: true}, library.WorkCursor{}, 100)
	if err != nil {
		t.Fatalf("List cutoff unmet: %v", err)
	}
	if len(cutoff) != 1 || cutoff[0].ID != belowCutoff.ID {
		t.Fatalf("cutoff unmet page = %+v, want only %q", cutoff, "Below Cutoff Album")
	}
	if !page[0].WantedState.Valid || page[0].WantedState.String != "MISSING" {
		t.Errorf("WantedState = %+v, want MISSING", page[0].WantedState)
	}
}

// Wanted sorts by last searched: never searched first, then oldest, across pages.
func TestListWorks_SortBySearchedPutsNeverSearchedFirst(t *testing.T) {
	opened, _ := newLibrary(t)
	works := library.NewWorks(opened)
	desired := library.NewDesired(opened)
	for _, title := range []string{"Searched Late", "Never Searched", "Searched Early"} {
		work := createWork(t, opened, "music", title)
		addTrack(t, opened, work.ID)
		item := createDesired(t, opened, work.ID, "SET", 10)
		switch title {
		case "Searched Late":
			mustRecordSearched(t, desired, item.ID, 2000)
		case "Searched Early":
			mustRecordSearched(t, desired, item.ID, 1000)
			mustRecordSearched(t, desired, item.ID, 1500)
		}
	}

	var got []string
	var after library.WorkCursor
	for {
		page, err := works.List(t.Context(), library.WorkFilter{WantedOnly: true, Sort: library.WorkSortSearched}, after, 1)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if len(page) == 0 {
			break
		}
		got = append(got, fmt.Sprintf("%s@%d", page[0].CanonicalTitle, page[0].LastSearchedAt))
		after = library.WorkCursor{SortSearched: page[0].LastSearchedAt, ID: page[0].ID}
	}
	want := []string{"Never Searched@0", "Searched Early@1500", "Searched Late@2000"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
}

func mustRecordSearched(t *testing.T, desired library.Desired, itemID, at int64) {
	t.Helper()
	if err := desired.RecordSearched(t.Context(), itemID, at); err != nil {
		t.Fatalf("RecordSearched: %v", err)
	}
}

func createWorkWithDate(t *testing.T, opened *store.Store, title, date string) librarydb.Work {
	t.Helper()
	created := createWorkWithYear(t, opened, title, 0)
	write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
		return q.SetWorkDate(ctx, librarydb.SetWorkDateParams{
			WorkID: created.ID, Kind: library.WorkDateStreet, Region: "", Date: date, Source: "musicbrainz",
		})
	})
	return created
}

func createWorkWithYear(t *testing.T, opened *store.Store, title string, year int64) librarydb.Work {
	t.Helper()
	var created librarydb.Work
	write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
		row, err := q.CreateWork(ctx, librarydb.CreateWorkParams{
			MediaType: "music", CanonicalTitle: title, SortTitle: title,
			Year: sql.NullInt64{Int64: year, Valid: true}, AddedAt: 1, UpdatedAt: 1,
		})
		created = row
		return err
	})
	return created
}

func TestWorks_AlternateTitles_ExcludesPrimaryAndIncludesEverythingElse(t *testing.T) {
	opened, _ := newLibrary(t)
	work := createWork(t, opened, "music", "Devokavur")
	works := library.NewWorks(opened)

	write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
		for _, title := range []struct{ title, kind string }{
			{"Devokavur", "primary"},
			{"Découverte", "translit"},
			{"Discoverie", "alias"},
		} {
			if _, err := q.AddWorkTitle(ctx, librarydb.AddWorkTitleParams{
				WorkID: work.ID, Title: title.title, Normalized: title.title, Kind: title.kind,
			}); err != nil {
				return err
			}
		}
		return nil
	})

	aliases, err := works.AlternateTitles(t.Context(), work.ID)
	if err != nil {
		t.Fatalf("AlternateTitles: %v", err)
	}
	if len(aliases) != 2 {
		t.Fatalf("aliases = %v, want 2 (primary excluded)", aliases)
	}
	found := map[string]bool{}
	for _, alias := range aliases {
		found[alias] = true
	}
	if !found["Découverte"] || !found["Discoverie"] {
		t.Errorf("aliases = %v, want Découverte and Discoverie", aliases)
	}
	if found["Devokavur"] {
		t.Errorf("aliases = %v, want the primary title excluded", aliases)
	}
}

func TestWorks_AlternateTitles_EmptyForAWorkWithNoTitlesRecorded(t *testing.T) {
	opened, _ := newLibrary(t)
	work := createWork(t, opened, "music", "Devokavur")
	works := library.NewWorks(opened)

	aliases, err := works.AlternateTitles(t.Context(), work.ID)
	if err != nil {
		t.Fatalf("AlternateTitles: %v", err)
	}
	if len(aliases) != 0 {
		t.Errorf("aliases = %v, want none -- nothing populates work_title yet", aliases)
	}
}

// The descending twin of the test above. The cursor WHERE is a row value, so
// it only agrees with the ORDER BY while the id tie-break runs in the same
// direction as the sort. A mixed direction still *looks* right -- it seeks,
// and a first page is correct -- but silently drops rows inside a tie group,
// which is exactly what a plan assertion cannot see.
func TestListWorks_DescendingPaginationWalksEveryRowExactlyOnce(t *testing.T) {
	const total = 250
	const pageSize = 20

	opened, _ := newLibrary(t)
	works := library.NewWorks(opened)
	for range total {
		createWork(t, opened, "music", "Greatest Hits")
	}

	seen := make(map[int64]int, total)
	cursor := library.WorkCursor{}
	filter := library.WorkFilter{Direction: library.SortDescending}
	for page := 0; ; page++ {
		if page > total {
			t.Fatal("pagination did not terminate; the cursor is not advancing")
		}
		rows, err := works.List(t.Context(), filter, cursor, pageSize)
		if err != nil {
			t.Fatalf("page %d: %v", page, err)
		}
		if len(rows) == 0 {
			break
		}
		for _, row := range rows {
			seen[row.ID]++
		}
		last := rows[len(rows)-1]
		cursor = library.WorkCursor{SortTitle: last.SortTitle, ID: last.ID}
	}

	if len(seen) != total {
		t.Errorf("walked %d distinct works descending, want %d -- %d skipped",
			len(seen), total, total-len(seen))
	}
	for id, times := range seen {
		if times != 1 {
			t.Errorf("work %d returned %d times", id, times)
		}
	}
}

// A track wanted on its own before its album was monitored made a complete album read MISSING:
// the list took the oldest item. The album's own SET is its state (2026-09-18 finding).
func TestListWorks_StateIsTheAlbumsNotAnEarlierTracks(t *testing.T) {
	opened, _ := newLibrary(t)
	work := createWork(t, opened, "music", "complete album")
	createDesired(t, opened, work.ID, "SINGLE", 1)
	album := createDesired(t, opened, work.ID, "SET", 12)
	err := opened.Write(t.Context(), store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE desired_item SET state = 'COMPLETE', present_count = 12 WHERE id = ?", album.ID)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	page, err := library.NewWorks(opened).List(t.Context(), library.WorkFilter{}, library.WorkCursor{}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 1 || !page[0].WantedState.Valid || page[0].WantedState.String != "COMPLETE" {
		t.Errorf("works = %+v, want the album's COMPLETE", page)
	}
}

// Import revert deletes only the works a session created, so the flag must be exact: an existing
// work is matched, a new one created once, and the same key again in one batch reuses it.
func TestResolveWorksDetailed_CreatedOnlyForTheFirstLinkOfANewWork(t *testing.T) {
	opened, _ := newLibrary(t)
	identity := library.NewIdentity(opened)
	link := func(id string) library.WorkLink {
		return library.WorkLink{Provider: "test", ExternalID: id, Confidence: 1,
			Work: library.WorkIdentity{MediaType: "music", CanonicalTitle: id, SortTitle: id}}
	}
	if _, err := identity.ResolveWorks(t.Context(), firstSeen, []library.WorkLink{link("old")}); err != nil {
		t.Fatal(err)
	}

	resolutions, err := identity.ResolveWorksDetailed(t.Context(), firstSeen,
		[]library.WorkLink{link("new"), link("old"), link("new"), link("other")})
	if err != nil {
		t.Fatal(err)
	}
	var created []bool
	for _, r := range resolutions {
		created = append(created, r.WorkCreated)
	}
	if want := []bool{true, false, false, true}; !slices.Equal(created, want) {
		t.Errorf("created = %v, want %v", created, want)
	}
	if resolutions[0].WorkID != resolutions[2].WorkID || resolutions[0].WorkID == resolutions[3].WorkID {
		t.Errorf("ids = %+v: a repeated key must share its work and different keys must not", resolutions)
	}
	for _, r := range resolutions {
		work, err := library.NewWorks(opened).Detail(t.Context(), r.WorkID)
		if err != nil {
			t.Fatalf("work %d was not written: %v", r.WorkID, err)
		}
		if len(work.ExternalIDs) != 1 {
			t.Errorf("work %d has external ids %+v, want its own one", r.WorkID, work.ExternalIDs)
		}
	}
}

// An album whose tracks are not known yet may be complete on disk: it is not wanted and never
// searched until enrichment gives it a tracklist (answered 2026-09-28).
func TestWanted_AnAlbumWithoutATracklistIsWaitingNotMissing(t *testing.T) {
	opened, _ := newLibrary(t)
	works := library.NewWorks(opened)
	waiting := createWork(t, opened, "music", "Waiting Album")
	createDesired(t, opened, waiting.ID, "SET", 10)
	missing := createWork(t, opened, "music", "Missing Album")
	addTrack(t, opened, missing.ID)
	createDesired(t, opened, missing.ID, "SET", 10)

	page, err := works.List(t.Context(), library.WorkFilter{WantedOnly: true}, library.WorkCursor{}, 100)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(page) != 1 || page[0].ID != missing.ID {
		t.Errorf("wanted page = %+v, want only the album with a tracklist", page)
	}
	items, err := library.NewDesired(opened).IncompleteItems(t.Context(), 0, 0, 0, 100, library.WantedVideos{})
	if err != nil {
		t.Fatalf("IncompleteItems: %v", err)
	}
	if len(items) != 1 || items[0].WorkID != missing.ID {
		t.Errorf("searched items = %+v, want only the album with a tracklist", items)
	}
}

// The dashboard's Recently added: newest file first, pages by the arrival cursor, works without files left out.
func TestListWorks_SortByImportedOrdersByTheNewestFile(t *testing.T) {
	opened, _ := newLibrary(t)
	works := library.NewWorks(opened)
	physical := library.NewPhysical(opened)
	arrivals := map[string][]int64{"Two Files": {100, 300}, "One File": {200}, "Only Wanted": nil}
	for title, times := range arrivals {
		work := createWork(t, opened, "music", title)
		for index, at := range times {
			object := registerFileForArtwork(t, physical, 1, fmt.Sprintf("%s/%d.flac", title, index), fmt.Sprintf("%s%d", title, index))
			if err := opened.Write(t.Context(), store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
				return librarydb.New(tx).LinkWorkFile(ctx, librarydb.LinkWorkFileParams{WorkID: work.ID, MediaObjectID: object, FirstSeenAt: at})
			}); err != nil {
				t.Fatalf("LinkWorkFile: %v", err)
			}
		}
	}

	var got []string
	var after library.WorkCursor
	for {
		page, err := works.List(t.Context(), library.WorkFilter{Sort: library.WorkSortImported, Direction: library.SortDescending}, after, 1)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if len(page) == 0 {
			break
		}
		got = append(got, fmt.Sprintf("%s@%d", page[0].CanonicalTitle, page[0].ArrivedAt))
		after = library.WorkCursor{SortImported: page[0].ArrivedAt, ID: page[0].ID}
	}
	want := []string{"Two Files@300", "One File@200"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
}

// A poster marks an album shown by its artist's image: it has a primary artist and no cover of its own.
func TestListWorks_ArtistCoverMarksAnAlbumWithoutItsOwnCover(t *testing.T) {
	opened, queries := newLibrary(t)
	works := library.NewWorks(opened)
	personID := resolvePersonNamed(t, library.NewPeople(opened), "artist-1", "Katupoken")
	credited := func(title string) librarydb.Work {
		work := createWork(t, opened, "music", title)
		if err := queries.SetWorkLeadPerson(t.Context(), librarydb.SetWorkLeadPersonParams{
			LeadPersonID: sql.NullInt64{Int64: personID, Valid: true}, LeadPersonSortName: sql.NullString{String: "Katupoken", Valid: true},
			ID: work.ID,
		}); err != nil {
			t.Fatalf("SetWorkLeadPerson: %v", err)
		}
		return work
	}
	covered := credited("Aretimok")
	credited("Bafu")
	createWork(t, opened, "music", "Cesoge")
	// A film with a lead person and a provider poster is not an album shown by its artist.
	poster := credited("Dolimeku")
	if err := queries.SetWorkField(t.Context(), librarydb.SetWorkFieldParams{
		WorkID: poster.ID, Field: "images", Provider: "tmdb", Value: sql.NullString{String: `[{"kind":"poster","url":"https://image.tmdb.org/x.jpg"}]`, Valid: true}, FetchedAt: 1,
	}); err != nil {
		t.Fatalf("SetWorkField: %v", err)
	}
	if err := queries.UpsertArtwork(t.Context(), librarydb.UpsertArtworkParams{
		SubjectType: "work", SubjectID: covered.ID, Kind: "cover", CacheKey: "k",
	}); err != nil {
		t.Fatalf("UpsertArtwork: %v", err)
	}

	page, err := works.List(t.Context(), library.WorkFilter{}, library.WorkCursor{}, 10)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	got := map[string]bool{}
	for _, row := range page {
		got[row.CanonicalTitle] = row.ArtistCover
	}
	want := map[string]bool{"Aretimok": false, "Bafu": true, "Cesoge": false, "Dolimeku": false}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("artist cover = %v, want %v", got, want)
	}
}

// The Radarr-style orders (M1g 1.4) each walk every album exactly once, one row per page, in the order asked.
func TestListWorks_ProfileAndTagSortsWalkEveryAlbumInOrder(t *testing.T) {
	opened, _ := newLibrary(t)
	works := library.NewWorks(opened)
	titles := []string{"Alpha", "Bravo", "Charlie", "Delta"}
	profiles := []int64{3, 1, 3, 2}
	tags := []string{"jazz", "blues", "jazz", ""}
	ids := make([]int64, len(titles))
	for index, title := range titles {
		work := createWork(t, opened, "music", title)
		ids[index] = work.ID
		write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
			if _, err := q.CreateDesiredItem(ctx, librarydb.CreateDesiredItemParams{
				WorkID: work.ID, CategoryID: 1, ProfileID: profiles[index], Monitored: 1, Dirty: 1,
				SatisfactionKind: "SET", State: "MISSING",
			}); err != nil {
				return err
			}
			if tags[index] == "" {
				return nil
			}
			tag, err := q.CreateTag(ctx, librarydb.CreateTagParams{Name: tags[index], Slug: tags[index] + title, Source: "user"})
			if err != nil {
				return err
			}
			return q.AssignTag(ctx, librarydb.AssignTagParams{TagID: tag.ID, SubjectType: "work", SubjectID: work.ID, Source: "user"})
		})
	}
	walk := func(sort library.WorkSort, direction library.SortDirection) []int64 {
		var seen []int64
		cursor := library.WorkCursor{}
		for {
			page, err := works.List(t.Context(), library.WorkFilter{Sort: sort, Direction: direction}, cursor, 1)
			if err != nil {
				t.Fatalf("List %q: %v", sort, err)
			}
			if len(page) == 0 {
				return seen
			}
			seen = append(seen, page[0].ID)
			cursor = library.WorkCursor{SortNumber: page[0].SortNumber, SortText: page[0].SortText, ID: page[0].ID}
		}
	}
	for _, check := range []struct {
		sort      library.WorkSort
		direction library.SortDirection
		want      []int64
	}{
		{library.WorkSortProfile, library.SortAscending, []int64{ids[1], ids[3], ids[0], ids[2]}},
		{library.WorkSortProfile, library.SortDescending, []int64{ids[2], ids[0], ids[3], ids[1]}},
		{library.WorkSortTag, library.SortAscending, []int64{ids[3], ids[1], ids[0], ids[2]}},
		{library.WorkSortStatus, library.SortAscending, ids},
	} {
		if got := walk(check.sort, check.direction); !slices.Equal(got, check.want) {
			t.Errorf("sort %q %q = %v, want %v", check.sort, check.direction, got, check.want)
		}
	}
}

// A work is filtered by the quality profile one of its items follows, by id.
func TestWorksList_CustomFilterByQualityProfile(t *testing.T) {
	opened, _ := newLibrary(t)
	works := library.NewWorks(opened)
	profiles := map[string]int64{"Alpha": 3, "Bravo": 1, "Charlie": 3, "Delta": 2}
	for _, title := range []string{"Alpha", "Bravo", "Charlie", "Delta"} {
		work := createWork(t, opened, "tv", title)
		write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
			_, err := q.CreateDesiredItem(ctx, librarydb.CreateDesiredItemParams{
				WorkID: work.ID, CategoryID: 1, ProfileID: profiles[title], Monitored: 1, Dirty: 1, SatisfactionKind: "SET", State: "MISSING",
			})
			return err
		})
	}
	titles := func(raw string) []string {
		t.Helper()
		conditions, err := listfilter.Parse(raw, library.WorkFields)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := works.List(t.Context(), library.WorkFilter{Where: conditions}, library.WorkCursor{}, 50)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, row := range rows {
			out = append(out, row.CanonicalTitle)
		}
		slices.Sort(out)
		return out
	}
	if got := titles(`[{"field":"profile","op":"is","value":"3"}]`); !slices.Equal(got, []string{"Alpha", "Charlie"}) {
		t.Errorf("profile 3 = %v", got)
	}
	if got := titles(`[{"field":"profile","op":"is_not","value":"3"}]`); !slices.Equal(got, []string{"Bravo", "Delta"}) {
		t.Errorf("not profile 3 = %v", got)
	}
	if _, err := listfilter.Parse(`[{"field":"profile","op":"is","value":"Standard"}]`, library.WorkFields); err == nil {
		t.Error("a profile is named by its id: a name is refused")
	}
}

// A custom filter narrows the Albums list by what the conditions name, and every field the list offers is valid SQL.
func TestWorksList_CustomFilterConditions(t *testing.T) {
	opened, _ := newLibrary(t)
	createWorkWithYear(t, opened, "Alpha", 1999)
	createWorkWithYear(t, opened, "Beta", 2005)
	createWorkWithYear(t, opened, "Gamma", 2012)
	works := library.NewWorks(opened)
	titles := func(raw string) []string {
		t.Helper()
		conditions, err := listfilter.Parse(raw, library.WorkFields)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := works.List(t.Context(), library.WorkFilter{Where: conditions}, library.WorkCursor{}, 50)
		if err != nil {
			t.Fatalf("List %s: %v", raw, err)
		}
		var out []string
		for _, row := range rows {
			out = append(out, row.CanonicalTitle)
		}
		return out
	}
	if got := titles(`[{"field":"year","op":"gt","value":"2000"},{"field":"title","op":"not_contains","value":"gam"}]`); len(got) != 1 || got[0] != "Beta" {
		t.Errorf("year > 2000 and title not containing gam = %v, want Beta", got)
	}
	if got := titles(`[{"field":"title","op":"starts_with","value":"al"}]`); len(got) != 1 || got[0] != "Alpha" {
		t.Errorf("starts with al = %v", got)
	}
	for field, spec := range library.WorkFields {
		value := map[listfilter.Kind]string{listfilter.Text: "x", listfilter.Number: "1", listfilter.Bool: "true", listfilter.Enum: "MISSING"}[spec.Kind]
		if spec.Valid != nil {
			value = "1"
		}
		if field == "finding" {
			value = string(findings.CoverMissing)
		}
		op := map[listfilter.Kind]string{listfilter.Text: "contains", listfilter.Number: "ge", listfilter.Bool: "is", listfilter.Enum: "is"}[spec.Kind]
		titles(`[{"field":"` + field + `","op":"` + op + `","value":"` + value + `"}]`)
		if spec.Kind == listfilter.Text {
			titles(`[{"field":"` + field + `","op":"not_contains","value":"x"}]`)
		}
	}

	err := library.NewFindings(opened, clock.NewFakeAtEpoch()).Record(t.Context(), []findings.Observation{{
		Check: findings.CoverMissing, Kind: findings.SubjectWork, SubjectID: 2, WorkID: 2, Label: "Beta", Failing: true,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if got := titles(`[{"field":"finding","op":"is","value":"cover_missing"}]`); len(got) != 1 || got[0] != "Beta" {
		t.Errorf("albums with an open cover finding = %v, want Beta", got)
	}
	if got := titles(`[{"field":"finding","op":"is_not","value":"cover_missing"}]`); len(got) != 2 {
		t.Errorf("albums without one = %v, want the other two", got)
	}
}

// R2.0 finding 13: a grid asks for no picture the server knows it lacks; a work's own cover or its lead's image is one.
func TestListWorks_NoArtworkWhenNeitherTheWorkNorItsLeadHasAPicture(t *testing.T) {
	opened, queries := newLibrary(t)
	works := library.NewWorks(opened)
	people := library.NewPeople(opened)
	pictured := resolvePersonNamed(t, people, "artist-1", "Katupoken")
	bare := resolvePersonNamed(t, people, "artist-2", "Lovimeno")
	lead := func(title string, personID int64) librarydb.Work {
		work := createWork(t, opened, "music", title)
		if err := queries.SetWorkLeadPerson(t.Context(), librarydb.SetWorkLeadPersonParams{
			LeadPersonID: sql.NullInt64{Int64: personID, Valid: true}, ID: work.ID,
		}); err != nil {
			t.Fatalf("SetWorkLeadPerson: %v", err)
		}
		return work
	}
	covered := lead("Aretimok", bare)
	lead("Bafu", pictured)
	lead("Cesoge", bare)
	createWork(t, opened, "music", "Dumu")
	for _, artwork := range []librarydb.UpsertArtworkParams{
		{SubjectType: "work", SubjectID: covered.ID, Kind: "cover", CacheKey: "k1"},
		{SubjectType: "person", SubjectID: pictured, Kind: "photo", CacheKey: "k2"},
	} {
		if err := queries.UpsertArtwork(t.Context(), artwork); err != nil {
			t.Fatalf("UpsertArtwork: %v", err)
		}
	}

	page, err := works.List(t.Context(), library.WorkFilter{}, library.WorkCursor{}, 10)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	got := map[string]bool{}
	for _, row := range page {
		got[row.CanonicalTitle] = row.NoArtwork
	}
	want := map[string]bool{"Aretimok": false, "Bafu": false, "Cesoge": true, "Dumu": true}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("no artwork = %v, want %v", got, want)
	}
}

func TestListWorks_NarratorsAreTheNarratorCreditsInOrder(t *testing.T) {
	opened, _ := newLibrary(t)
	works := library.NewWorks(opened)
	people := library.NewPeople(opened)

	book := createWork(t, opened, "audiobook", "Pipo Tales")
	plain := createWork(t, opened, "audiobook", "Silent Pages")
	for index, name := range []string{"Heka Bokaru", "Pipo Lower"} {
		personID, err := people.ResolvePerson(t.Context(), firstSeen, library.PersonLink{
			Provider: "audible:person", ExternalID: name, Person: library.PersonIdentity{Name: name},
		})
		if err != nil {
			t.Fatalf("ResolvePerson: %v", err)
		}
		if err := people.AddCredit(t.Context(), book.ID, personID, "narrator", index); err != nil {
			t.Fatalf("AddCredit: %v", err)
		}
	}

	page, err := works.List(t.Context(), library.WorkFilter{}, library.WorkCursor{}, 100)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	got := map[int64]string{}
	for _, row := range page {
		got[row.ID] = row.Narrators
	}
	if got[book.ID] != "Heka Bokaru, Pipo Lower" || got[plain.ID] != "" {
		t.Errorf("Narrators = %q / %q, want %q / empty", got[book.ID], got[plain.ID], "Heka Bokaru, Pipo Lower")
	}
}

func TestListWorks_CreditFacetFiltersAndReadsNarrators(t *testing.T) {
	opened, _ := newLibrary(t)
	works := library.NewWorks(opened)
	people := library.NewPeople(opened)
	facets := []library.WorkFacet{{Key: "narrator", Source: library.FacetCredit, Name: "narrator", Kind: listfilter.Text}}

	book := createWork(t, opened, "audiobook", "Pipo Tales")
	other := createWork(t, opened, "audiobook", "Silent Pages")
	for work, name := range map[int64]string{book.ID: "Heka Bokaru", other.ID: "Pipo Lower"} {
		personID, err := people.ResolvePerson(t.Context(), firstSeen, library.PersonLink{
			Provider: "audible:person", ExternalID: name, Person: library.PersonIdentity{Name: name},
		})
		if err != nil {
			t.Fatalf("ResolvePerson: %v", err)
		}
		if err := people.AddCredit(t.Context(), work, personID, "narrator", 0); err != nil {
			t.Fatalf("AddCredit: %v", err)
		}
	}
	conditions, err := listfilter.Parse(`[{"field":"narrator","op":"is","value":"heka bokaru"}]`, library.FacetFields(library.WorkFields, facets))
	if err != nil {
		t.Fatal(err)
	}
	rows, err := works.List(t.Context(), library.WorkFilter{Where: conditions, Facets: facets}, library.WorkCursor{}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ID != book.ID {
		t.Fatalf("rows = %+v, want only the book narrated by Heka Bokaru", rows)
	}
	values, err := works.FacetValues(t.Context(), facets, []int64{book.ID})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"Heka Bokaru"}; !reflect.DeepEqual(values[book.ID]["narrator"], want) {
		t.Errorf("narrator values = %v, want %v", values[book.ID]["narrator"], want)
	}
}

func TestRecordSearchUnansweredKeepsTheCountAndDuesTheItemSoon(t *testing.T) {
	opened, _ := newLibrary(t)
	desired := library.NewDesired(opened)
	hunt := library.NewHunt(opened)
	work := createWork(t, opened, "music", "Unanswered")
	addTrack(t, opened, work.ID)
	item := createDesired(t, opened, work.ID, "SET", 10)
	backoff := func(count int64) time.Duration { return time.Duration(count) * time.Hour }

	if err := desired.RecordSearchUnanswered(t.Context(), item.ID, 100_000, backoff, 15*time.Minute); err != nil {
		t.Fatal(err)
	}
	entry, _, err := hunt.Entry(t.Context(), item.ID)
	if err != nil || entry.SearchCount != 0 || entry.LastSearchedAt != 100_000 {
		t.Fatalf("first unanswered: %+v, %v; want count 0, searched at 100000", entry, err)
	}
	mustRecordSearched(t, desired, item.ID, 100_000)
	mustRecordSearched(t, desired, item.ID, 100_000)
	if err := desired.RecordSearchUnanswered(t.Context(), item.ID, 200_000, backoff, 15*time.Minute); err != nil {
		t.Fatal(err)
	}
	entry, _, err = hunt.Entry(t.Context(), item.ID)
	// A backoff of 2 h from last_searched_at ends 15 minutes after the unanswered search.
	if err != nil || entry.SearchCount != 2 || entry.LastSearchedAt != 200_000+900-2*3600 {
		t.Fatalf("after two answered searches: %+v, %v; want count 2, searched at %d", entry, err, 200_000+900-2*3600)
	}
}

// A list's status filter keeps the works whose row shows that availability: upcoming beats downloading, which beats present.
func TestList_StatusFilterKeepsTheWorksWhoseRowShowsThatAvailability(t *testing.T) {
	opened, _ := newLibrary(t)
	works := library.NewWorks(opened)
	const now = int64(1_000_000)

	wanted := createWork(t, opened, "music", "Wanted Album")
	createDesired(t, opened, wanted.ID, "SET", 10)

	complete := createWork(t, opened, "music", "Complete Album")
	completeItem := createDesired(t, opened, complete.ID, "SET", 10)
	write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
		return q.SetDesiredItemState(ctx, librarydb.SetDesiredItemStateParams{ID: completeItem.ID, State: "COMPLETE", PresentCount: 10})
	})

	upcoming := createWork(t, opened, "music", "Upcoming Album")
	upcomingItem := createDesired(t, opened, upcoming.ID, "SET", 10)

	downloading := createWork(t, opened, "music", "Downloading Album")
	downloadingItem := createDesired(t, opened, downloading.ID, "SET", 10)
	write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
		_, err := q.CreateAcquisition(ctx, librarydb.CreateAcquisitionParams{
			DesiredItemID: sql.NullInt64{Int64: downloadingItem.ID, Valid: true}, CandidateID: sql.NullInt64{Int64: 1, Valid: true},
			IndexerID: sql.NullInt64{Int64: 1, Valid: true}, CandidateGuid: sql.NullString{String: "guid-d", Valid: true},
			CandidateTitle: sql.NullString{String: "Downloading.Album", Valid: true}, DownloaderID: 1, DownloadClientRef: "ref-1",
			Protocol: "usenet", State: "DOWNLOADING", CreatedAt: 2, UpdatedAt: 2,
		})
		return err
	})
	if err := opened.Write(t.Context(), store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE desired_item SET available_from = ? WHERE id = ?", now+3600, upcomingItem.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	for status, want := range map[string]int64{"wanted": wanted.ID, "present": complete.ID, "upcoming": upcoming.ID, "downloading": downloading.ID} {
		page, err := works.List(t.Context(), library.WorkFilter{Status: status, Now: now}, library.WorkCursor{}, 100)
		if err != nil {
			t.Fatalf("%s: %v", status, err)
		}
		if len(page) != 1 || page[0].ID != want {
			t.Errorf("%s: page = %+v, want only work %d", status, page, want)
		}
	}
}

// A level cut to subtypes lists only those; its sibling leaves them out and keeps a work with no subtype.
func TestListWorks_SubtypeFiltersSplitAlbumsFromVideos(t *testing.T) {
	opened, _ := newLibrary(t)
	works := library.NewWorks(opened)
	titles := map[string]string{"Nupu Live": "Concert video", "Kova Clip": "Music video", "Rada Songs": "Album", "Untyped": ""}
	for title, subtype := range titles {
		write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
			_, err := q.CreateWork(ctx, librarydb.CreateWorkParams{
				MediaType: "music", CanonicalTitle: title, SortTitle: title, AddedAt: 1, UpdatedAt: 1,
				Subtype: sql.NullString{String: subtype, Valid: subtype != ""},
			})
			return err
		})
	}
	videos := []string{"Concert video", "Music video"}
	list := func(filter library.WorkFilter) []string {
		page, err := works.List(t.Context(), filter, library.WorkCursor{}, 100)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		var got []string
		for _, work := range page {
			got = append(got, work.CanonicalTitle)
		}
		slices.Sort(got)
		return got
	}
	if got, want := list(library.WorkFilter{Subtypes: videos}), []string{"Kova Clip", "Nupu Live"}; !reflect.DeepEqual(got, want) {
		t.Errorf("videos = %v, want %v", got, want)
	}
	if got, want := list(library.WorkFilter{ExceptSubtypes: videos}), []string{"Rada Songs", "Untyped"}; !reflect.DeepEqual(got, want) {
		t.Errorf("albums = %v, want %v", got, want)
	}
	if got := list(library.WorkFilter{}); len(got) != 4 {
		t.Errorf("unfiltered = %v, want all four", got)
	}
}

// A work is linked by a provider id that starts with the prefix, whichever of the alternatives holds.
func TestListWorks_LinkedKeepsWorksHoldingAProviderIDPrefix(t *testing.T) {
	opened, _ := newLibrary(t)
	works := library.NewWorks(opened)
	identity := library.NewIdentity(opened)
	for provider, id := range map[string]string{"video-album": "rg-1/rec-1", "live-video": "rg-1", "other": "rg-1/rec-9"} {
		if _, err := identity.ResolveWorks(t.Context(), firstSeen, []library.WorkLink{{
			Provider: provider, ExternalID: id, Confidence: 1,
			Work: library.WorkIdentity{MediaType: "music", CanonicalTitle: provider, SortTitle: provider},
		}}); err != nil {
			t.Fatalf("ResolveWorks: %v", err)
		}
	}
	list := func(linked ...library.LinkedID) []string {
		page, err := works.List(t.Context(), library.WorkFilter{Linked: linked}, library.WorkCursor{}, 100)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		var got []string
		for _, work := range page {
			got = append(got, work.CanonicalTitle)
		}
		slices.Sort(got)
		return got
	}
	both := []library.LinkedID{{Provider: "video-album", Prefix: "rg-1"}, {Provider: "live-video", Prefix: "rg-1"}}
	if got, want := list(both...), []string{"live-video", "video-album"}; !reflect.DeepEqual(got, want) {
		t.Errorf("linked = %v, want %v", got, want)
	}
	if got := list(library.LinkedID{Provider: "video-album", Prefix: "rg-2"}); len(got) != 0 {
		t.Errorf("other prefix = %v, want none", got)
	}
	if got := list(); len(got) != 3 {
		t.Errorf("unfiltered = %v, want all three", got)
	}
}

// A video work has no tracklist: it is wanted, listed and searched only where its library switched music videos on.
func TestWanted_AVideoWorkIsWantedOnlyInALibraryThatSwitchedVideosOn(t *testing.T) {
	opened, _ := newLibrary(t)
	video := createWork(t, opened, "music", "Invented Song")
	write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
		return q.UpdateWorkSubtypeIfNull(ctx, librarydb.UpdateWorkSubtypeIfNullParams{Subtype: sql.NullString{String: "Music video", Valid: true}, UpdatedAt: 1, ID: video.ID})
	})
	createDesiredInCategory(t, opened, video.ID, 7)
	subtypes := []string{"Concert video", "Music video"}
	cases := []struct {
		name   string
		videos library.WantedVideos
		want   []int64
	}{
		{"switch off", library.WantedVideos{}, nil},
		{"another library has it on", library.WantedVideos{CategoryIDs: []int64{8}, Subtypes: subtypes}, nil},
		{"its library has it on", library.WantedVideos{CategoryIDs: []int64{7}, Subtypes: subtypes}, []int64{video.ID}},
		{"another subtype", library.WantedVideos{CategoryIDs: []int64{7}, Subtypes: []string{"Concert video"}}, nil},
	}
	for _, tc := range cases {
		page, err := library.NewWorks(opened).List(t.Context(), library.WorkFilter{WantedOnly: true, WantedVideos: tc.videos}, library.WorkCursor{}, 100)
		if err != nil {
			t.Fatalf("%s: List: %v", tc.name, err)
		}
		var listed []int64
		for _, row := range page {
			listed = append(listed, row.ID)
		}
		if !slices.Equal(listed, tc.want) {
			t.Errorf("%s: wanted list = %v, want %v", tc.name, listed, tc.want)
		}
		items, err := library.NewDesired(opened).IncompleteItems(t.Context(), 0, 0, 0, 100, tc.videos)
		if err != nil {
			t.Fatalf("%s: IncompleteItems: %v", tc.name, err)
		}
		var searched []int64
		for _, item := range items {
			searched = append(searched, item.WorkID)
		}
		if !slices.Equal(searched, tc.want) {
			t.Errorf("%s: searched = %v, want %v", tc.name, searched, tc.want)
		}
	}
}

// The preset filters of every library index: missing is nothing on disk, incomplete some parts here and some not,
// wanted monitored and missing, unmonitored no monitored item.
func TestList_StatusPresetsMissingIncompleteWantedAndUnmonitored(t *testing.T) {
	opened, _ := newLibrary(t)
	works := library.NewWorks(opened)

	wanted := createWork(t, opened, "music", "Wanted Album")
	createDesired(t, opened, wanted.ID, "SET", 10)

	partial := createWork(t, opened, "music", "Partial Album")
	partialItem := createDesired(t, opened, partial.ID, "SET", 10)
	write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
		return q.SetDesiredItemState(ctx, librarydb.SetDesiredItemStateParams{ID: partialItem.ID, State: "PARTIAL", PresentCount: 4})
	})

	unmonitored := createWork(t, opened, "music", "Unmonitored Album")
	unmonitoredItem := createDesired(t, opened, unmonitored.ID, "SET", 10)
	write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
		return q.SetDesiredItemMonitored(ctx, librarydb.SetDesiredItemMonitoredParams{Monitored: 0, ID: unmonitoredItem.ID})
	})

	titles := func(status string) []string {
		page, err := works.List(t.Context(), library.WorkFilter{Status: status, Now: 1_000_000}, library.WorkCursor{}, 100)
		if err != nil {
			t.Fatalf("%s: %v", status, err)
		}
		var out []string
		for _, one := range page {
			out = append(out, one.CanonicalTitle)
		}
		slices.Sort(out)
		return out
	}
	for status, want := range map[string][]string{
		"wanted":      {"Partial Album", "Wanted Album"},
		"incomplete":  {"Partial Album"},
		"unmonitored": {"Unmonitored Album"},
		"missing":     {"Partial Album", "Unmonitored Album", "Wanted Album"},
	} {
		if got := titles(status); !slices.Equal(got, want) {
			t.Errorf("status %q lists %v, want %v", status, got, want)
		}
	}
}

// A release only a catalogue beside MusicBrainz lists is marked, and the filter lists those or everything else.
func TestWorksList_MarksAndFiltersReleasesMusicBrainzLacks(t *testing.T) {
	opened, _ := newLibrary(t)
	for title, providers := range map[string][]string{
		"Beside": {"catalogue:album"}, "Joined": {"catalogue:album", "musicbrainz:release-group"}, "Plain": {"musicbrainz:release-group"}, "Tagged": {"local:album"},
	} {
		work := createWork(t, opened, "music", title)
		for _, provider := range providers {
			write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
				return q.LinkWorkExternalID(ctx, librarydb.LinkWorkExternalIDParams{WorkID: work.ID, Provider: provider, ExternalID: title, Confidence: 1, FirstSeenAt: 1})
			})
		}
	}
	works := library.NewWorks(opened)
	for value, want := range map[string][]string{"true": {"Beside"}, "false": {"Joined", "Plain", "Tagged"}} {
		conditions, err := listfilter.Parse(`[{"field":"catalogue_only","op":"is","value":"`+value+`"}]`, library.WorkFields)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := works.List(t.Context(), library.WorkFilter{Where: conditions}, library.WorkCursor{}, 50)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, row := range rows {
			got = append(got, row.CanonicalTitle)
			if row.CatalogueOnly != (value == "true") {
				t.Errorf("%s: marked %v", row.CanonicalTitle, row.CatalogueOnly)
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("catalogue_only %s = %v, want %v", value, got, want)
		}
	}
}
