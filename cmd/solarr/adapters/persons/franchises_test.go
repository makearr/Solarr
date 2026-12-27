package persons_test

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/cmd/solarr/adapters/adaptertest"
	"github.com/makearr/Solarr/cmd/solarr/adapters/persons"
	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/paginate"
)

func TestMonitoringAHandMadeCollectionMonitorsItsWorksAndThoseAddedWhileMonitored(t *testing.T) {
	cache := adaptertest.NewSettings(t)
	songs, err := cache.CreateCategory(t.Context(), "music", "Music", 0)
	if err != nil {
		t.Fatal(err)
	}
	opened := adaptertest.NewLibrary(t)
	works, err := library.NewIdentity(opened).ResolveWorks(t.Context(), clock.NewFakeAtEpoch().Now(), []library.WorkLink{
		{Provider: "musicbrainz:release-group", ExternalID: "rg-1", Confidence: 1, Work: library.WorkIdentity{MediaType: "music", CanonicalTitle: "One", SortTitle: "one"}},
		{Provider: "musicbrainz:release-group", ExternalID: "rg-2", Confidence: 1, Work: library.WorkIdentity{MediaType: "music", CanonicalTitle: "Two", SortTitle: "two"}},
		{Provider: "musicbrainz:release-group", ExternalID: "rg-3", Confidence: 1, Work: library.WorkIdentity{MediaType: "music", CanonicalTitle: "Three", SortTitle: "three"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	store := library.NewFranchises(opened)
	collection, err := store.Create(t.Context(), "music", songs.ID, "Road trip")
	if err != nil {
		t.Fatal(err)
	}
	var monitored []int64
	franchises := persons.LibraryFranchises{Cache: cache, Store: store, Clock: clock.NewFakeAtEpoch(), MonitorWork: func(_ context.Context, workID int64) error {
		monitored = append(monitored, workID)
		return nil
	}}
	if err := franchises.AddMember(t.Context(), songs.ID, collection, works[0]); err != nil {
		t.Fatal(err)
	}
	if len(monitored) != 0 {
		t.Fatalf("monitored = %v before the collection is, want none", monitored)
	}
	count, err := franchises.Monitor(t.Context(), songs.ID, collection, true)
	if err != nil || count != 1 {
		t.Fatalf("Monitor = %d, %v, want its one work", count, err)
	}
	if err := franchises.AddMember(t.Context(), songs.ID, collection, works[1]); err != nil {
		t.Fatal(err)
	}
	if _, err := franchises.Monitor(t.Context(), songs.ID, collection, false); err != nil {
		t.Fatal(err)
	}
	if err := franchises.AddMember(t.Context(), songs.ID, collection, works[2]); err != nil {
		t.Fatal(err)
	}
	if want := []int64{works[0], works[1]}; !reflect.DeepEqual(monitored, want) {
		t.Errorf("monitored = %v, want %v: the member, then the work added while monitored", monitored, want)
	}
	if row, _ := store.Get(t.Context(), collection); row.Monitored {
		t.Errorf("the collection is still monitored after Unmonitor")
	}
}

func TestAHandLinkShowsWhoMadeItAndUnlinkingIsKept(t *testing.T) {
	cache := adaptertest.NewSettings(t)
	first, err := cache.CreateCategory(t.Context(), "music", "Music", 0)
	if err != nil {
		t.Fatal(err)
	}
	second, err := cache.CreateCategory(t.Context(), "music", "Soundtracks", 0)
	if err != nil {
		t.Fatal(err)
	}
	opened := adaptertest.NewLibrary(t)
	store := library.NewFranchises(opened)
	registry, err := media.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	franchises := persons.LibraryFranchises{Cache: cache, Registry: registry, Store: store, Clock: clock.NewFakeAtEpoch()}
	one, err := store.Create(t.Context(), "music", first.ID, "Film scores")
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.Create(t.Context(), "music", second.ID, "Film scores, again")
	if err != nil {
		t.Fatal(err)
	}
	if err := franchises.Link(t.Context(), first.ID, one, second.ID, other); err != nil {
		t.Fatal(err)
	}
	view, err := franchises.Get(t.Context(), first.ID, one)
	if err != nil || view.Links == nil || len(*view.Links) != 1 {
		t.Fatalf("links = %+v, %v; want the one collection", view.Links, err)
	}
	if link := (*view.Links)[0]; link.Reason == nil || *link.Reason != gen.FranchiseLinkReasonHand || link.CategoryId != second.ID {
		t.Errorf("link = %+v, want one made by hand in the second library", link)
	}
	if err := franchises.Unlink(t.Context(), first.ID, one, other); err != nil {
		t.Fatal(err)
	}
	if view, err = franchises.Get(t.Context(), first.ID, one); err != nil || view.Links != nil {
		t.Errorf("links after unlinking = %+v, %v", view.Links, err)
	}
}

func TestTheCollectionPageCarriesTheShowsDescriptionAndAuthor(t *testing.T) {
	cache := adaptertest.NewSettings(t)
	shows, err := cache.CreateCategory(t.Context(), "music", "Music", 0)
	if err != nil {
		t.Fatal(err)
	}
	opened := adaptertest.NewLibrary(t)
	store := library.NewFranchises(opened)
	registry, err := media.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	franchises := persons.LibraryFranchises{Cache: cache, Registry: registry, Store: store, Clock: clock.NewFakeAtEpoch()}
	show, err := store.Create(t.Context(), "music", shows.ID, "The Lantern Hour")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := opened.WriteDB().ExecContext(t.Context(), `INSERT INTO collection_detail (collection_id, description, author) VALUES (?, 'Told by lamplight.', 'Mara Quell')`, show); err != nil {
		t.Fatal(err)
	}
	view, err := franchises.Get(t.Context(), shows.ID, show)
	if err != nil || view.Description == nil || *view.Description != "Told by lamplight." || view.Author == nil || *view.Author != "Mara Quell" {
		t.Errorf("view = %+v, %v; want the description and author of the show", view, err)
	}
}

func TestCollectionsOfSeveralLibrariesAreOneListThatNamesEachRowsLibrary(t *testing.T) {
	cache := adaptertest.NewSettings(t)
	songs, err := cache.CreateCategory(t.Context(), "music", "Music", 0)
	if err != nil {
		t.Fatal(err)
	}
	films, err := cache.CreateCategory(t.Context(), "movie", "Films", 1)
	if err != nil {
		t.Fatal(err)
	}
	store := library.NewFranchises(adaptertest.NewLibrary(t))
	for _, made := range []struct {
		mediaType string
		category  int64
		name      string
	}{{"music", songs.ID, "Amber"}, {"movie", films.ID, "Birch"}, {"music", songs.ID, "Cedar"}} {
		if _, err := store.Create(t.Context(), made.mediaType, made.category, made.name); err != nil {
			t.Fatal(err)
		}
	}
	franchises := persons.LibraryFranchises{Cache: cache, Store: store, Clock: clock.NewFakeAtEpoch()}
	listed := func(after paginate.TextCursor, limit int, categories ...int64) (rows []string) {
		found, err := franchises.List(t.Context(), categories, after, limit)
		if err != nil {
			t.Fatal(err)
		}
		for _, one := range found {
			rows = append(rows, fmt.Sprintf("%s %s %d", one.Name, one.MediaType, one.CategoryId))
		}
		return rows
	}
	all := []string{fmt.Sprintf("Amber music %d", songs.ID), fmt.Sprintf("Birch movie %d", films.ID), fmt.Sprintf("Cedar music %d", songs.ID)}

	if got := listed(paginate.TextCursor{}, 10, songs.ID, films.ID); !reflect.DeepEqual(got, all) {
		t.Errorf("both libraries = %v, want %v", got, all)
	}
	first, err := franchises.List(t.Context(), []int64{songs.ID, films.ID}, paginate.TextCursor{}, 1)
	if err != nil || len(first) != 1 {
		t.Fatalf("first page = %v, %v", first, err)
	}
	if got := listed(paginate.TextCursor{Sort: first[0].Name, ID: first[0].Id}, 10, songs.ID, films.ID); !reflect.DeepEqual(got, all[1:]) {
		t.Errorf("after the first, across the border between libraries = %v, want %v", got, all[1:])
	}
	if got, want := listed(paginate.TextCursor{}, 10, films.ID), all[1:2]; !reflect.DeepEqual(got, want) {
		t.Errorf("one library = %v, want %v", got, want)
	}
}
