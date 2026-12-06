package library_test

import (
	"database/sql"
	"errors"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

func TestArrImports_StartAddItemFinishRoundTrips(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	imports := library.NewArrImports(opened)

	importID, err := imports.Start(t.Context(), 7, "lidarr", 1000)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	run, err := imports.Get(t.Context(), importID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if run.State != library.ArrImportRunning || run.InstanceID != 7 || run.App != "lidarr" {
		t.Fatalf("run = %+v, want RUNNING for instance 7/lidarr", run)
	}

	personID := resolvePersonNamed(t, people, "artist-1", "Vutu Doci")
	itemID, err := imports.AddItem(t.Context(), importID, library.NewArrImportItem{
		Kind: library.ArrImportItemArtist, SourceID: "lidarr-artist-1", Title: "Vutu Doci",
		PersonID: &personID, PersonCreated: true,
	}, 1001)
	if err != nil {
		t.Fatalf("AddItem: %v", err)
	}

	items, err := imports.ListItems(t.Context(), importID)
	if err != nil {
		t.Fatalf("ListItems: %v", err)
	}
	if len(items) != 1 || items[0].ID != itemID || items[0].PersonID == nil || *items[0].PersonID != personID {
		t.Fatalf("items = %+v, want one artist item naming person %d", items, personID)
	}
	if !items[0].PersonCreated {
		t.Error("PersonCreated = false, want true")
	}

	if err := imports.Finish(t.Context(), importID, library.ArrImportDone, 1002, "", []string{"Enter the key of one", "Enter the key of two"},
		library.ArrImportCounts{ArtistsCreated: 1}); err != nil {
		t.Fatalf("Finish: %v", err)
	}
	finished, err := imports.Get(t.Context(), importID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if finished.State != library.ArrImportDone || finished.ArtistsCreated != 1 {
		t.Errorf("finished run = %+v, want DONE with ArtistsCreated=1", finished)
	}
	if want := []string{"Enter the key of one", "Enter the key of two"}; !reflect.DeepEqual(finished.Notes, want) {
		t.Errorf("Notes = %q, want %q", finished.Notes, want)
	}
	if finished.FinishedAt == nil || *finished.FinishedAt != 1002 {
		t.Errorf("FinishedAt = %v, want 1002", finished.FinishedAt)
	}

	runs, err := imports.ListForInstance(t.Context(), 7)
	if err != nil {
		t.Fatalf("ListForInstance: %v", err)
	}
	if len(runs) != 1 || runs[0].ID != importID {
		t.Fatalf("ListForInstance = %+v, want the one run", runs)
	}
}

// A run that created a person, its subscription and a work must have all
// three gone after Revert, and the run itself marked REVERTED -- the same
// "only what this run created, never what it only matched" contract
// library.ImportRevert already holds for a normal import, one level up.
func TestArrImportRevert_DeletesWhatTheRunCreated(t *testing.T) {
	opened, queries := newLibrary(t)
	people := library.NewPeople(opened)
	subscriptions := library.NewSubscriptions(opened)
	imports := library.NewArrImports(opened)
	identity := library.NewIdentity(opened)

	personID := resolvePersonNamed(t, people, "artist-1", "Vutu Doci")
	subscriptionID, err := people.Subscribe(t.Context(), firstSeen, personID, 0,
		library.SubscriptionRequest{MediaTypes: []string{"music"}, Roles: []string{"artist"}})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	work := createWork(t, opened, "music", "The Sezo Siluko")

	importID, err := imports.Start(t.Context(), 1, "lidarr", firstSeen.Unix())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if _, err := imports.AddItem(t.Context(), importID, library.NewArrImportItem{
		Kind: library.ArrImportItemArtist, SourceID: "lidarr-artist-1", Title: "Vutu Doci",
		PersonID: &personID, PersonCreated: true, SubscriptionID: &subscriptionID,
	}, firstSeen.Unix()); err != nil {
		t.Fatalf("AddItem (artist): %v", err)
	}
	if _, err := imports.AddItem(t.Context(), importID, library.NewArrImportItem{
		Kind: library.ArrImportItemAlbum, SourceID: "lidarr-album-1", Title: "The Sezo Siluko",
		WorkID: &work.ID, WorkCreated: true,
	}, firstSeen.Unix()); err != nil {
		t.Fatalf("AddItem (album): %v", err)
	}
	if err := imports.Finish(t.Context(), importID, library.ArrImportDone, firstSeen.Unix(), "", nil,
		library.ArrImportCounts{ArtistsCreated: 1, AlbumsCreated: 1}); err != nil {
		t.Fatalf("Finish: %v", err)
	}

	revert := library.NewArrImportRevert(imports, identity, people, subscriptions)
	result, err := revert.Revert(t.Context(), importID)
	if err != nil {
		t.Fatalf("Revert: %v", err)
	}
	if len(result.Errors) != 0 {
		t.Fatalf("Revert errors = %v, want none", result.Errors)
	}
	if result.WorksDeleted != 1 || result.SubscriptionsDeleted != 1 || result.PeopleDeleted != 1 {
		t.Errorf("result = %+v, want one of each deleted", result)
	}

	if _, err := queries.GetWork(t.Context(), work.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("GetWork after revert = %v, want sql.ErrNoRows", err)
	}
	if _, err := queries.GetPerson(t.Context(), personID); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("GetPerson after revert = %v, want sql.ErrNoRows", err)
	}
	remaining, err := queries.ListEnabledSubscriptions(t.Context())
	if err != nil {
		t.Fatalf("ListEnabledSubscriptions: %v", err)
	}
	for _, row := range remaining {
		if row.ID == subscriptionID {
			t.Error("subscription still enabled after revert, want deleted")
		}
	}

	run, err := imports.Get(t.Context(), importID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if run.State != library.ArrImportReverted {
		t.Errorf("run.State = %q, want REVERTED", run.State)
	}
}

// A revert of a work or person the run only matched (WorkCreated/
// PersonCreated false) must leave both untouched -- ArrImportRevert must
// never delete something it did not create, mirroring library.ImportRevert's
// own two-pass reasoning for a work two units both resolve to.
func TestArrImportRevert_NeverDeletesWhatTheRunOnlyMatched(t *testing.T) {
	opened, queries := newLibrary(t)
	people := library.NewPeople(opened)
	subscriptions := library.NewSubscriptions(opened)
	imports := library.NewArrImports(opened)
	identity := library.NewIdentity(opened)

	personID := resolvePersonNamed(t, people, "artist-1", "Vutu Doci")
	work := createWork(t, opened, "music", "The Sezo Siluko")

	importID, err := imports.Start(t.Context(), 1, "lidarr", firstSeen.Unix())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if _, err := imports.AddItem(t.Context(), importID, library.NewArrImportItem{
		Kind: library.ArrImportItemArtist, SourceID: "lidarr-artist-1", Title: "Vutu Doci",
		PersonID: &personID, PersonCreated: false,
	}, firstSeen.Unix()); err != nil {
		t.Fatalf("AddItem (artist): %v", err)
	}
	if _, err := imports.AddItem(t.Context(), importID, library.NewArrImportItem{
		Kind: library.ArrImportItemAlbum, SourceID: "lidarr-album-1", Title: "The Sezo Siluko",
		WorkID: &work.ID, WorkCreated: false,
	}, firstSeen.Unix()); err != nil {
		t.Fatalf("AddItem (album): %v", err)
	}
	if err := imports.Finish(t.Context(), importID, library.ArrImportDone, firstSeen.Unix(), "", nil,
		library.ArrImportCounts{ArtistsMatched: 1, AlbumsMatched: 1}); err != nil {
		t.Fatalf("Finish: %v", err)
	}

	revert := library.NewArrImportRevert(imports, identity, people, subscriptions)
	result, err := revert.Revert(t.Context(), importID)
	if err != nil {
		t.Fatalf("Revert: %v", err)
	}
	if result.WorksDeleted != 0 || result.PeopleDeleted != 0 {
		t.Errorf("result = %+v, want nothing deleted (matched, not created)", result)
	}

	if _, err := queries.GetWork(t.Context(), work.ID); err != nil {
		t.Errorf("GetWork after revert = %v, want the matched work still present", err)
	}
	if _, err := queries.GetPerson(t.Context(), personID); err != nil {
		t.Errorf("GetPerson after revert = %v, want the matched person still present", err)
	}
}

// A person this run created and set as a work it also created's primary
// artist (AddCredit's own role="artist" ord=0 case, work.lead_person_id)
// must still delete cleanly: work.lead_person_id carries no ON DELETE
// clause of its own, so deleting the person while that reference still
// stands would foreign-key-violate. Revert must delete the work -- clearing
// the reference -- before the person, not the other way round.
func TestArrImportRevert_DeletesTheWorkBeforeItsOwnPrimaryArtist(t *testing.T) {
	opened, queries := newLibrary(t)
	people := library.NewPeople(opened)
	subscriptions := library.NewSubscriptions(opened)
	imports := library.NewArrImports(opened)
	identity := library.NewIdentity(opened)

	personID := resolvePersonNamed(t, people, "artist-1", "Vutu Doci")
	work := createWork(t, opened, "music", "The Sezo Siluko")
	if err := people.AddLeadCredit(t.Context(), work.ID, personID, "artist"); err != nil {
		t.Fatalf("AddCredit: %v", err)
	}
	if row, err := queries.GetWork(t.Context(), work.ID); err != nil || !row.LeadPersonID.Valid {
		t.Fatalf("work.lead_person_id after AddCredit = %+v, err=%v, want it set (test setup)", row, err)
	}

	importID, err := imports.Start(t.Context(), 1, "lidarr", firstSeen.Unix())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if _, err := imports.AddItem(t.Context(), importID, library.NewArrImportItem{
		Kind: library.ArrImportItemArtist, SourceID: "lidarr-artist-1", Title: "Vutu Doci",
		PersonID: &personID, PersonCreated: true,
	}, firstSeen.Unix()); err != nil {
		t.Fatalf("AddItem (artist): %v", err)
	}
	if _, err := imports.AddItem(t.Context(), importID, library.NewArrImportItem{
		Kind: library.ArrImportItemAlbum, SourceID: "lidarr-album-1", Title: "The Sezo Siluko",
		WorkID: &work.ID, WorkCreated: true,
	}, firstSeen.Unix()); err != nil {
		t.Fatalf("AddItem (album): %v", err)
	}
	if err := imports.Finish(t.Context(), importID, library.ArrImportDone, firstSeen.Unix(), "", nil,
		library.ArrImportCounts{ArtistsCreated: 1, AlbumsCreated: 1}); err != nil {
		t.Fatalf("Finish: %v", err)
	}

	revert := library.NewArrImportRevert(imports, identity, people, subscriptions)
	result, err := revert.Revert(t.Context(), importID)
	if err != nil {
		t.Fatalf("Revert: %v", err)
	}
	if len(result.Errors) != 0 {
		t.Fatalf("Revert errors = %v, want none (the work must delete before its own primary artist)", result.Errors)
	}
	if result.WorksDeleted != 1 || result.PeopleDeleted != 1 {
		t.Errorf("result = %+v, want one work and one person deleted", result)
	}
}

func TestAbandonRunningMarksOnlyTheRunsARestartCutShort(t *testing.T) {
	opened, _ := newLibrary(t)
	imports := library.NewArrImports(opened)
	running, err := imports.Start(t.Context(), 1, "sonarr", 100)
	if err != nil {
		t.Fatal(err)
	}
	done, err := imports.Start(t.Context(), 2, "sonarr", 100)
	if err != nil {
		t.Fatal(err)
	}
	if err := imports.Finish(t.Context(), done, library.ArrImportDone, 200, "", nil, library.ArrImportCounts{}); err != nil {
		t.Fatal(err)
	}
	abandoned, err := imports.AbandonRunning(t.Context(), 300)
	if err != nil || abandoned != 1 {
		t.Fatalf("abandoned = %d, err = %v; want the one running run", abandoned, err)
	}
	for id, want := range map[int64]string{running: library.ArrImportFailed, done: library.ArrImportDone} {
		run, err := imports.Get(t.Context(), id)
		if err != nil || run.State != want {
			t.Errorf("run %d: state = %q, err = %v; want %q", id, run.State, err, want)
		}
	}
}

// RACE-6: a second start for an instance with a run going is refused, and one is allowed again once it finished.
func TestArrImports_OneRunningPerInstance(t *testing.T) {
	opened, _ := newLibrary(t)
	imports := library.NewArrImports(opened)
	first, err := imports.Start(t.Context(), 7, "lidarr", 1000)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := imports.Start(t.Context(), 7, "lidarr", 1001); !errors.Is(err, library.ErrArrImportRunning) {
		t.Errorf("second start = %v, want ErrArrImportRunning", err)
	}
	if _, err := imports.Start(t.Context(), 8, "sonarr", 1001); err != nil {
		t.Errorf("another instance = %v, want it side by side", err)
	}
	if err := imports.Finish(t.Context(), first, library.ArrImportDone, 1002, "", nil, library.ArrImportCounts{}); err != nil {
		t.Fatal(err)
	}
	if _, err := imports.Start(t.Context(), 7, "lidarr", 1003); err != nil {
		t.Errorf("start after finish = %v", err)
	}
}

// A run keeps what a revert acts on and parked payloads; an item it only matched is in its counts, not its items.
func TestArrImports_AddItemKeepsOnlyWhatARevertNeeds(t *testing.T) {
	opened, _ := newLibrary(t)
	imports := library.NewArrImports(opened)
	importID, err := imports.Start(t.Context(), 7, "sonarr", 1000)
	if err != nil {
		t.Fatal(err)
	}
	matched, err := imports.AddItem(t.Context(), importID, library.NewArrImportItem{
		Kind: library.ArrImportItemSeries, SourceID: "1", Title: "Matched Only",
	}, 1001)
	if err != nil || matched != 0 {
		t.Fatalf("AddItem(matched) = %d, %v; want 0 unrecorded", matched, err)
	}
	parked, err := imports.AddItem(t.Context(), importID, library.NewArrImportItem{
		Kind: library.ArrImportItemSeries, SourceID: "2", Title: "Parked", PayloadJSON: `{"id":2}`,
	}, 1002)
	if err != nil {
		t.Fatal(err)
	}
	items, err := imports.ListItems(t.Context(), importID)
	if err != nil || len(items) != 1 || items[0].ID != parked || items[0].Title != "Parked" {
		t.Errorf("items = %+v, %v; want only the parked one", items, err)
	}
}
