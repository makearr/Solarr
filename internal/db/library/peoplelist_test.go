package library_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/platform/listfilter"
)

func resolvePersonNamed(t *testing.T, people library.People, externalID, name string) int64 {
	t.Helper()
	id, err := people.ResolvePerson(t.Context(), firstSeen, library.PersonLink{
		Provider: "musicbrainz:artist", ExternalID: externalID,
		Person: library.PersonIdentity{Name: name},
	})
	if err != nil {
		t.Fatalf("ResolvePerson(%q): %v", name, err)
	}
	return id
}

func TestListPeople_OrdersBySortNameThenID(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	resolvePersonNamed(t, people, "artist-1", "Katupoken")
	resolvePersonNamed(t, people, "artist-2", "Vutu Doci")
	resolvePersonNamed(t, people, "artist-3", "AVEX")

	got, err := people.List(t.Context(), library.PeopleFilter{}, library.PeopleCursor{}, 50)
	if err != nil {
		t.Fatalf("ListPeople: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("ListPeople = %+v, want 3 people", got)
	}
	// By the name as shown, as Lidarr: a provider's "Doci, Vutu" once filed Vutu Doci under D (2026-09-30).
	if got[0].SortName != "AVEX" || got[1].SortName != "Katupoken" || got[2].SortName != "Vutu Doci" {
		t.Errorf("order = %q, %q, %q, want AVEX, Katupoken, Vutu Doci by name", got[0].SortName, got[1].SortName, got[2].SortName)
	}
}

// Lidarr ignores case: "bokaru" sorts after "avex" and before "Ubra", on every page and either way.
func TestListPeople_OrderIgnoresCase(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	resolvePersonNamed(t, people, "artist-1", "Ubra")
	resolvePersonNamed(t, people, "artist-2", "bokaru")
	resolvePersonNamed(t, people, "artist-3", "Vutu Doci")
	resolvePersonNamed(t, people, "artist-4", "BOKARU")
	resolvePersonNamed(t, people, "artist-5", "avex")

	for _, descending := range []bool{false, true} {
		var got []string
		var after library.PeopleCursor
		for {
			page, err := people.List(t.Context(), library.PeopleFilter{Desc: descending}, after, 2)
			if err != nil {
				t.Fatalf("ListPeople: %v", err)
			}
			if len(page) == 0 {
				break
			}
			for _, person := range page {
				got = append(got, person.SortName)
			}
			last := page[len(page)-1]
			after = library.PeopleCursor{Name: last.SortName, ID: last.ID, Set: true}
		}
		want := []string{"avex", "bokaru", "BOKARU", "Ubra", "Vutu Doci"}
		if descending {
			slices.Reverse(want)
		}
		if !slices.Equal(got, want) {
			t.Errorf("descending %v: order = %q, want %q", descending, got, want)
		}
	}
}

// ADR-54's Artists level: only persons credited role="artist" on a work the
// library wants appear, and a person credited only in another role (a
// producer, say) never does.
func TestListPeople_RoleAndLibraryNarrowToArtistsOfTheLibrary(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	inLibrary := createWork(t, opened, "music", "A")
	elsewhere := createWork(t, opened, "music", "B")
	createDesiredInCategory(t, opened, inLibrary.ID, 1)
	createDesiredInCategory(t, opened, elsewhere.ID, 2)

	artistInCategory := resolvePersonNamed(t, people, "artist-in", "In Category")
	artistElsewhere := resolvePersonNamed(t, people, "artist-out", "Out Of Category")
	producerOnly := resolvePersonNamed(t, people, "producer-only", "Producer Only")
	for _, credit := range []struct {
		work, person int64
		role         string
	}{{inLibrary.ID, artistInCategory, "artist"}, {elsewhere.ID, artistElsewhere, "artist"}, {inLibrary.ID, producerOnly, "producer"}} {
		if err := people.AddCredit(t.Context(), credit.work, credit.person, credit.role, 0); err != nil {
			t.Fatalf("AddCredit: %v", err)
		}
	}

	got, err := people.List(t.Context(), library.PeopleFilter{Roles: []string{"artist"}, Category: 1}, library.PeopleCursor{}, 50)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 1 || got[0].ID != artistInCategory || got[0].Works != 1 || !slices.Equal(got[0].Roles, []string{"artist"}) {
		t.Errorf("List = %+v, want exactly the one artist of library 1, with one work", got)
	}
}

// Unlike TrackParts' own plan test (bench_test.go, corpus-scale, since two
// viable indexes competed there), person_sort is the only index that could
// ever serve this ORDER BY -- there is no competing candidate for a small
// table to pick "correctly" by accident, so the EXISTS-vs-TEMP-B-TREE
// question this asks is scale-independent (ADR-28; see notes.md).
func TestListPeople_ArtistFilterPlanReachesTheIndexAndNeverSorts(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)

	plan, err := people.ExplainList(t.Context(),
		library.PeopleFilter{Roles: []string{"artist"}, Category: 1, Visible: []int64{1, 2}}, library.PeopleCursor{}, 50)
	if err != nil {
		t.Fatalf("ExplainList: %v", err)
	}
	if !strings.Contains(plan, "person_shown_sort") {
		t.Errorf("plan does not reach person_shown_sort:\n%s", plan)
	}
	if sortsOuterResult(plan) {
		t.Errorf("plan sorts the whole result:\n%s", plan)
	}
}

func TestListPeople_MonitoredFilterNarrows(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	unmonitoredID := resolvePersonNamed(t, people, "artist-1", "Katupoken")
	monitoredID := resolvePersonNamed(t, people, "artist-2", "Vutu Doci")
	if _, err := people.Subscribe(t.Context(), firstSeen, monitoredID, 1,
		library.SubscriptionRequest{MediaTypes: []string{"music"}}); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}

	monitored := true
	got, err := people.List(t.Context(), library.PeopleFilter{Monitored: &monitored}, library.PeopleCursor{}, 50)
	if err != nil {
		t.Fatalf("ListPeople: %v", err)
	}
	if len(got) != 1 || got[0].ID != monitoredID {
		t.Errorf("ListPeople(monitored) = %+v, want only person %d", got, monitoredID)
	}
	_ = unmonitoredID
}

// The name filter matches anywhere in the name, in any case (user, 2026-10-23), and a LIKE wildcard typed is literal.
func TestListPeople_NameContainsNarrows(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	resolvePersonNamed(t, people, "artist-1", "Katupoken")
	resolvePersonNamed(t, people, "artist-2", "Vutu Doci")
	resolvePersonNamed(t, people, "artist-3", "Do_ci 100%")

	for _, test := range []struct {
		search string
		want   []string
	}{
		{"Kat", []string{"Katupoken"}},
		{"upok", []string{"Katupoken"}},
		{"DOCI", []string{"Vutu Doci"}},
		{"o_c", []string{"Do_ci 100%"}},
		{"0%", []string{"Do_ci 100%"}},
	} {
		got, err := people.List(t.Context(), library.PeopleFilter{NameContains: test.search}, library.PeopleCursor{}, 50)
		if err != nil {
			t.Fatalf("ListPeople(%q): %v", test.search, err)
		}
		var names []string
		for _, entry := range got {
			names = append(names, entry.SortName)
		}
		if !slices.Equal(names, test.want) {
			t.Errorf("ListPeople(contains %q) = %v, want %v", test.search, names, test.want)
		}
	}
}

func TestPeopleGet_IncludesAliasesBiographyAndLibraries(t *testing.T) {
	opened, queries := newLibrary(t)
	identity := library.NewIdentity(opened)
	people := library.NewPeople(opened)

	personID, err := people.ResolvePerson(t.Context(), firstSeen, library.PersonLink{
		Provider: "musicbrainz:artist", ExternalID: "artist-1",
		Person: library.PersonIdentity{Name: "Vessa Lund", Biography: "A musician."},
	})
	if err != nil {
		t.Fatalf("ResolvePerson: %v", err)
	}
	write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
		return q.AddPersonAlias(ctx, librarydb.AddPersonAliasParams{
			PersonID: personID, Alias: "Vessa Lund and the Low Tides", Normalized: "vessa lund and the low tides", Source: "musicbrainz",
		})
	})
	workID := newWorkForCredits(t, identity, queries, "rg-detail-1")
	createDesiredInCategory(t, opened, workID, 3)
	if err := people.AddLeadCredit(t.Context(), workID, personID, "artist"); err != nil {
		t.Fatalf("AddCredit: %v", err)
	}

	profile, err := people.Get(t.Context(), personID, []int64{3})
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if profile.Name != "Vessa Lund" || profile.Biography != "A musician." || profile.IDs["musicbrainz:artist"] != "artist-1" {
		t.Errorf("profile = %+v, want the name, the decoded biography and the artist id", profile)
	}
	if !slices.Equal(profile.Aliases, []string{"Vessa Lund and the Low Tides"}) {
		t.Errorf("Aliases = %+v, want the one alias", profile.Aliases)
	}
	if want := []library.PersonLibrary{{CategoryID: 3, Role: "artist", Works: 1}}; !slices.Equal(profile.Libraries, want) {
		t.Errorf("Libraries = %+v, want %+v", profile.Libraries, want)
	}
	credits, err := people.Credits(t.Context(), personID, []int64{3})
	if err != nil || len(credits) != 1 || credits[0].ID != workID || credits[0].CategoryID != 3 || credits[0].Role != "artist" {
		t.Errorf("Credits = %+v, %v; want the one credited work in library 3", credits, err)
	}
}

func TestSubscribe_MissingPersonReportsNoRows(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)

	_, err := people.Subscribe(t.Context(), firstSeen, 404, 1,
		library.SubscriptionRequest{MediaTypes: []string{"music"}})
	if !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("Subscribe to a missing person = %v, want an error wrapping sql.ErrNoRows", err)
	}
}

func TestSubscribe_MarksThePersonMonitored(t *testing.T) {
	opened, queries := newLibrary(t)
	people := library.NewPeople(opened)
	personID := resolvePersonNamed(t, people, "artist-1", "Vutu Doci")

	before, err := queries.GetPerson(t.Context(), personID)
	if err != nil {
		t.Fatalf("GetPerson: %v", err)
	}
	if before.Monitored != 0 {
		t.Fatal("a newly resolved person is already monitored, want false")
	}

	if _, err := people.Subscribe(t.Context(), firstSeen, personID, 1,
		library.SubscriptionRequest{MediaTypes: []string{"music"}, Roles: []string{"artist"}}); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}

	after, err := queries.GetPerson(t.Context(), personID)
	if err != nil {
		t.Fatalf("GetPerson: %v", err)
	}
	if after.Monitored != 1 {
		t.Error("Monitored = false after Subscribe, want true (ADR-32: subscribing monitors them)")
	}
}

// FiltersJSON stays opaque here (todo 4.4) -- library only has to store and
// return it byte for byte, never parse it (a media type's own concern, ADR-23).
func TestSubscribe_FiltersJSONRoundTripsThroughListEnabled(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	subscriptions := library.NewSubscriptions(opened)
	personID := resolvePersonNamed(t, people, "artist-1", "Vutu Doci")

	if _, err := people.Subscribe(t.Context(), firstSeen, personID, 1, library.SubscriptionRequest{
		MediaTypes: []string{"music"}, FiltersJSON: `{"exclude_secondary_types":["live"]}`,
	}); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}

	rows, err := subscriptions.ListEnabled(t.Context())
	if err != nil {
		t.Fatalf("ListEnabled: %v", err)
	}
	found := false
	for _, row := range rows {
		if row.SubjectID != personID {
			continue
		}
		found = true
		if row.FiltersJSON != `{"exclude_secondary_types":["live"]}` {
			t.Errorf("FiltersJSON = %q, want the exact JSON passed to Subscribe", row.FiltersJSON)
		}
	}
	if !found {
		t.Fatal("subscription not found in ListEnabled")
	}
}

// A second Subscribe for the same person and user must return the existing
// subscription, not error on the UNIQUE(subject_type, subject_id, user_id)
// constraint or create a duplicate row (Invariant 80) -- found needed live
// while wiring the Lidarr importer's own re-run: a re-import subscribing an
// artist a second time must be a no-op, the same idempotent shape
// ResolvePerson and Desired.EnsureAlbumItem already have.
func TestSubscribe_SecondCallForTheSamePersonIsIdempotent(t *testing.T) {
	opened, queries := newLibrary(t)
	people := library.NewPeople(opened)
	personID := resolvePersonNamed(t, people, "artist-1", "Vutu Doci")

	first, err := people.Subscribe(t.Context(), firstSeen, personID, 1,
		library.SubscriptionRequest{MediaTypes: []string{"music"}, Roles: []string{"artist"}})
	if err != nil {
		t.Fatalf("first Subscribe: %v", err)
	}

	second, err := people.Subscribe(t.Context(), firstSeen, personID, 1,
		library.SubscriptionRequest{MediaTypes: []string{"music"}, Roles: []string{"artist"}})
	if err != nil {
		t.Fatalf("second Subscribe: %v", err)
	}
	if second != first {
		t.Errorf("second Subscribe returned id %d, want the same id %d as the first", second, first)
	}

	rows, err := queries.ListEnabledSubscriptions(t.Context())
	if err != nil {
		t.Fatalf("ListEnabledSubscriptions: %v", err)
	}
	count := 0
	for _, row := range rows {
		if row.SubjectType == "person" && row.SubjectID == personID {
			count++
		}
	}
	if count != 1 {
		t.Errorf("subscription rows for person %d = %d, want exactly 1", personID, count)
	}
}

// The scheduled refresh takes monitored artists never refreshed first, then the stalest, and skips
// the recently refreshed, the unmonitored and an artist with no MusicBrainz id.
func TestArtistsDueRefresh_StalestMonitoredFirst(t *testing.T) {
	opened, queries := newLibrary(t)
	people := library.NewPeople(opened)
	never := resolvePersonNamed(t, people, "a1", "Never")
	stale := resolvePersonNamed(t, people, "a2", "Stale")
	recent := resolvePersonNamed(t, people, "a3", "Recent")
	resolvePersonNamed(t, people, "a4", "Unmonitored")
	nameOnly, err := people.ResolvePerson(t.Context(), firstSeen, library.PersonLink{
		Provider: "tmdb", ExternalID: "11", Person: library.PersonIdentity{Name: "Name Only"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{never, stale, recent, nameOnly} {
		if err := queries.SetPersonMonitored(t.Context(), librarydb.SetPersonMonitoredParams{Monitored: 1, ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	if err := people.RecordRefresh(t.Context(), stale, 100); err != nil {
		t.Fatal(err)
	}
	if err := people.RecordRefresh(t.Context(), recent, 900); err != nil {
		t.Fatal(err)
	}

	due, err := people.ArtistsDueRefresh(t.Context(), 500, 10)
	if want := []int64{never, stale}; err != nil || !slices.Equal(due, want) {
		t.Errorf("due = %v, %v; want %v", due, err, want)
	}
}

// A name header clicked twice lists Z to A, across pages.
func TestListPeople_DescendingPagesZToA(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	resolvePersonNamed(t, people, "artist-1", "Katupoken")
	resolvePersonNamed(t, people, "artist-2", "Vutu Doci")
	resolvePersonNamed(t, people, "artist-3", "AVEX")

	var got []string
	var after library.PeopleCursor
	for {
		page, err := people.List(t.Context(), library.PeopleFilter{Desc: true}, after, 1)
		if err != nil {
			t.Fatalf("ListPeople: %v", err)
		}
		if len(page) == 0 {
			break
		}
		got = append(got, page[0].SortName)
		after = library.PeopleCursor{Name: page[0].SortName, ID: page[0].ID, Set: true}
	}
	if want := []string{"Vutu Doci", "Katupoken", "AVEX"}; !slices.Equal(got, want) {
		t.Errorf("order = %q, want %q", got, want)
	}
}

// Every field a people custom filter offers is valid SQL, and a condition narrows the list.
func TestPeopleList_CustomFilterConditions(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	fields := library.PersonFields([]string{"artist"})
	for field, spec := range fields {
		value := map[listfilter.Kind]string{listfilter.Text: "x", listfilter.Number: "1", listfilter.Bool: "true"}[spec.Kind]
		if spec.Kind == listfilter.Enum {
			value = spec.Choices[0]
		}
		op := map[listfilter.Kind]string{listfilter.Text: "contains", listfilter.Number: "ge", listfilter.Bool: "is", listfilter.Enum: "is"}[spec.Kind]
		conditions, err := listfilter.Parse(`[{"field":"`+field+`","op":"`+op+`","value":"`+value+`"}]`, fields)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := people.List(t.Context(), library.PeopleFilter{Where: conditions, Category: 1}, library.PeopleCursor{}, 10); err != nil {
			t.Errorf("field %s: %v", field, err)
		}
	}
}

// Sorting by works pages through everyone once, most works first, the id breaking ties.
func TestListPeople_SortByWorksPagesMostFirst(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	counts := map[string]int{"One": 1, "Three": 3, "Two": 2, "Also Two": 2}
	for name, works := range counts {
		person := resolvePersonNamed(t, people, "a-"+name, name)
		for i := range works {
			work := createWork(t, opened, "music", fmt.Sprintf("%s %d", name, i))
			createDesiredInCategory(t, opened, work.ID, 1)
			if err := people.AddLeadCredit(t.Context(), work.ID, person, "artist"); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, sort := range []string{library.PeopleByWorks, library.PeopleByLatest} {
		var got []int64
		var after library.PeopleCursor
		for {
			page, err := people.List(t.Context(), library.PeopleFilter{Category: 1, Visible: []int64{1}, Sort: sort, Desc: true}, after, 1)
			if err != nil {
				t.Fatalf("%s: %v", sort, err)
			}
			if len(page) == 0 {
				break
			}
			value := page[0].Works
			if sort == library.PeopleByLatest {
				value = page[0].Latest
			}
			got = append(got, page[0].Works)
			after = library.PeopleCursor{Value: value, ID: page[0].ID, Set: true}
		}
		if sort == library.PeopleByWorks && !slices.Equal(got, []int64{3, 2, 2, 1}) {
			t.Errorf("by works = %v, want 3, 2, 2, 1", got)
		}
		if len(got) != 4 {
			t.Errorf("%s pages %d people, want 4", sort, len(got))
		}
	}
}

// R2.0 finding 13: a person with no cached picture says so, so the grid shows their initial without asking.
func TestListPeople_NoArtworkWhenNoPictureIsCached(t *testing.T) {
	opened, queries := newLibrary(t)
	people := library.NewPeople(opened)
	pictured := resolvePersonNamed(t, people, "artist-1", "Katupoken")
	resolvePersonNamed(t, people, "artist-2", "Vutu Doci")
	looked := resolvePersonNamed(t, people, "artist-3", "Bokaru")
	// A row with no cache key records that a picture was looked for and none found.
	for _, artwork := range []librarydb.UpsertArtworkParams{
		{SubjectType: "person", SubjectID: pictured, Kind: "photo", CacheKey: "k"},
		{SubjectType: "person", SubjectID: looked, Kind: "cover", CacheKey: ""},
	} {
		if err := queries.UpsertArtwork(t.Context(), artwork); err != nil {
			t.Fatalf("UpsertArtwork: %v", err)
		}
	}

	got, err := people.List(t.Context(), library.PeopleFilter{}, library.PeopleCursor{}, 50)
	if err != nil {
		t.Fatalf("ListPeople: %v", err)
	}
	none := map[string]bool{}
	for _, person := range got {
		none[person.Name] = person.NoArtwork
	}
	if want := map[string]bool{"Bokaru": true, "Katupoken": false, "Vutu Doci": true}; fmt.Sprint(none) != fmt.Sprint(want) {
		t.Errorf("no artwork = %v, want %v", none, want)
	}
}

// A person's credits come in keyset pages: each credit once across the pages, none missed, the last page without a cursor.
func TestPeopleCreditsPage_WalksEveryCreditOnceInOrder(t *testing.T) {
	opened, queries := newLibrary(t)
	identity := library.NewIdentity(opened)
	people := library.NewPeople(opened)
	personID, err := people.ResolvePerson(t.Context(), firstSeen, library.PersonLink{
		Provider: "musicbrainz:artist", ExternalID: "artist-2", Person: library.PersonIdentity{Name: "Orin Vale"},
	})
	if err != nil {
		t.Fatal(err)
	}
	const works = 7
	for i := 0; i < works; i++ {
		workID := newWorkForCredits(t, identity, queries, fmt.Sprintf("rg-page-%d", i))
		createDesiredInCategory(t, opened, workID, 3)
		if err := people.AddLeadCredit(t.Context(), workID, personID, "artist"); err != nil {
			t.Fatal(err)
		}
	}
	all, err := people.Credits(t.Context(), personID, []int64{3})
	if err != nil || len(all) != works {
		t.Fatalf("all credits = %d, %v; want %d", len(all), err, works)
	}
	var walked []int64
	var after *library.CreditCursor
	for pages := 0; ; pages++ {
		page, next, err := people.CreditsPage(t.Context(), personID, []int64{3}, after, 3)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) > 3 {
			t.Fatalf("a page of %d credits, want at most 3", len(page))
		}
		for _, credit := range page {
			walked = append(walked, credit.ID)
		}
		if next == nil {
			if pages != 2 {
				t.Errorf("the last page came after %d pages, want 3 (3 + 3 + 1)", pages+1)
			}
			break
		}
		after = next
	}
	var want []int64
	for _, credit := range all {
		want = append(want, credit.ID)
	}
	if !slices.Equal(walked, want) {
		t.Errorf("walked %v, want %v", walked, want)
	}
}

// An artist matches a status preset when one of their albums does: missing items is an artist with an incomplete album.
func TestListPeople_StatusPresetMatchesAnArtistWhenOneOfTheirAlbumsDoes(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	partial := createWork(t, opened, "music", "Partial")
	partialItem := createDesiredInCategory(t, opened, partial.ID, 1)
	write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
		return q.SetDesiredItemState(ctx, librarydb.SetDesiredItemStateParams{ID: partialItem.ID, State: "PARTIAL", PresentCount: 2})
	})
	whole := createWork(t, opened, "music", "Whole")
	createDesiredInCategory(t, opened, whole.ID, 1)

	withGap := resolvePersonNamed(t, people, "artist-gap", "With Gap")
	without := resolvePersonNamed(t, people, "artist-whole", "Without Gap")
	for _, credit := range []struct{ work, person int64 }{{partial.ID, withGap}, {whole.ID, without}} {
		if err := people.AddCredit(t.Context(), credit.work, credit.person, "artist", 0); err != nil {
			t.Fatal(err)
		}
	}

	got, err := people.List(t.Context(), library.PeopleFilter{Roles: []string{"artist"}, Category: 1, Status: "incomplete"}, library.PeopleCursor{}, 50)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 1 || got[0].ID != withGap {
		t.Errorf("incomplete artists = %+v, want only the artist with the partial album", got)
	}
}

func TestListPeople_SortByWorksRanksAFollowedPersonWithoutWorksLastOnce(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	credited := resolvePersonNamed(t, people, "a-credited", "Credited")
	followed := resolvePersonNamed(t, people, "a-followed", "Followed")
	work := createWork(t, opened, "music", "One")
	createDesiredInCategory(t, opened, work.ID, 1)
	if err := people.AddLeadCredit(t.Context(), work.ID, credited, "artist"); err != nil {
		t.Fatal(err)
	}
	if _, err := people.Subscribe(t.Context(), firstSeen, followed, 1,
		library.SubscriptionRequest{CategoryID: 1, MediaTypes: []string{"music"}, Roles: []string{"artist"}}); err != nil {
		t.Fatal(err)
	}
	page, err := people.List(t.Context(), library.PeopleFilter{Category: 1, Visible: []int64{1}, Sort: library.PeopleByWorks, Desc: true}, library.PeopleCursor{}, 10)
	if err != nil {
		t.Fatal(err)
	}
	var got []int64
	for _, entry := range page {
		got = append(got, entry.ID)
	}
	if want := []int64{credited, followed}; !slices.Equal(got, want) {
		t.Errorf("people by works = %v, want %v", got, want)
	}
}

func TestPeopleWithGap_ThoseWithTheKnownIDAndNotTheMissingOneNotAskedSince(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	link := func(provider, externalID, name string) int64 {
		id, err := people.ResolvePerson(t.Context(), firstSeen, library.PersonLink{Provider: provider, ExternalID: externalID, Person: library.PersonIdentity{Name: name}})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	never := link("openlibrary:author", "OL1A", "Never Read")
	stale := link("openlibrary:author", "OL2A", "Stale Read")
	recent := link("openlibrary:author", "OL3A", "Recent Read")
	complete := link("openlibrary:author", "OL4A", "Complete")
	if err := people.AddExternalID(t.Context(), complete, library.ProviderWikidata, "Q4"); err != nil {
		t.Fatal(err)
	}
	link("tmdb", "9", "Other Source")
	for id, at := range map[int64]int64{stale: 100, recent: 900} {
		if err := people.RecordRefresh(t.Context(), id, at); err != nil {
			t.Fatal(err)
		}
	}

	got, err := people.PeopleWithGap(t.Context(), library.IdentityGap{Has: "openlibrary:author", Lacks: library.ProviderWikidata}, 500, 10)
	if want := []int64{never, stale}; err != nil || !slices.Equal(got, want) {
		t.Errorf("people = %v, %v; want %v", got, err, want)
	}
}

// A person followed for a role is in the monitored list of the library however the list is sorted and whatever roles it asks.
func TestListPeople_AMonitoredFilterKeepsAPersonFollowedForARole(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	credited := resolvePersonNamed(t, people, "a-credited", "Credited")
	actor := resolvePersonNamed(t, people, "a-actor", "Actor")
	directing := resolvePersonNamed(t, people, "a-directing", "Directing")
	work := createWork(t, opened, "tv", "One")
	createDesiredInCategory(t, opened, work.ID, 1)
	if err := people.AddCredit(t.Context(), work.ID, credited, "actor", 1); err != nil {
		t.Fatal(err)
	}
	if err := people.AddCredit(t.Context(), work.ID, directing, "director", 2); err != nil {
		t.Fatal(err)
	}
	for _, followed := range []struct {
		id    int64
		roles []string
	}{{actor, []string{"actor"}}, {directing, []string{"actor"}}} {
		if _, err := people.Subscribe(t.Context(), firstSeen, followed.id, 1,
			library.SubscriptionRequest{CategoryID: 1, MediaTypes: []string{"tv"}, Roles: followed.roles}); err != nil {
			t.Fatal(err)
		}
	}
	monitored := true
	for _, sort := range []string{library.PeopleByName, library.PeopleByWorks, library.PeopleByLatest} {
		for _, roles := range [][]string{nil, {"actor"}} {
			page, err := people.List(t.Context(), library.PeopleFilter{Category: 1, Visible: []int64{1}, Roles: roles, Sort: sort, Monitored: &monitored}, library.PeopleCursor{}, 10)
			if err != nil {
				t.Fatal(err)
			}
			var got []int64
			for _, entry := range page {
				got = append(got, entry.ID)
			}
			slices.Sort(got)
			want := []int64{actor, directing}
			if len(roles) == 1 {
				want = []int64{actor, directing}
			}
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("sort %v roles %v: monitored people = %v, want %v", sort, roles, got, want)
			}
		}
	}
}
