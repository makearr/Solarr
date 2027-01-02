package persons_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/cmd/solarr/adapters/adaptertest"
	"github.com/makearr/Solarr/cmd/solarr/adapters/persons"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/paginate"
	"github.com/makearr/Solarr/internal/service/franchisefacts"
)

// lackingType lacks the same works of every collection, and states another count of its own.
type lackingType struct{ missing []media.FranchiseMember }

func (lackingType) Descriptor() media.Descriptor { return media.Descriptor{Key: "music"} }

func (l lackingType) MissingFranchiseMembers(context.Context, int64, int64) ([]media.FranchiseMember, error) {
	return l.missing, nil
}

func (lackingType) FranchiseFacts(_ context.Context, refs []media.FranchiseRef) map[int64]media.FranchiseFact {
	facts := map[int64]media.FranchiseFact{}
	for _, ref := range refs {
		facts[ref.ID] = media.FranchiseFact{Total: 9}
	}
	return facts
}

func (lackingType) MonitorFranchise(context.Context, int64, int64, bool) (int, error) { return 0, nil }

type oneLibrary struct{ category settings.Category }

func (o oneLibrary) Categories() []settings.Category { return []settings.Category{o.category} }

func TestTheListAndThePageOfACollectionCountTheSame(t *testing.T) {
	cache := adaptertest.NewSettings(t)
	songs, err := cache.CreateCategory(t.Context(), "music", "Music", 0)
	if err != nil {
		t.Fatal(err)
	}
	opened := adaptertest.NewLibrary(t)
	works, err := library.NewIdentity(opened).ResolveWorks(t.Context(), clock.NewFakeAtEpoch().Now(), []library.WorkLink{
		{Provider: "musicbrainz:release-group", ExternalID: "rg-1", Confidence: 1, Work: library.WorkIdentity{MediaType: "music", CanonicalTitle: "One", SortTitle: "one"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := library.NewDesired(opened).EnsureAlbumItem(t.Context(), library.AlbumRequest{WorkID: works[0], CategoryID: songs.ID, ProfileID: 1}); err != nil {
		t.Fatal(err)
	}
	store := library.NewFranchises(opened)
	collection, err := store.Join(t.Context(), "music", "musicbrainz:series", "s-1", "A series", works[0])
	if err != nil {
		t.Fatal(err)
	}
	registry, err := media.NewRegistry(lackingType{missing: []media.FranchiseMember{
		{Title: "Two", Provider: "musicbrainz:release-group", ExternalID: "rg-2"},
		{Title: "Three", Provider: "musicbrainz:release-group", ExternalID: "rg-3"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	pass := franchisefacts.Service{Libraries: oneLibrary{songs}, Franchises: store, Media: registry, Clock: clock.NewFakeAtEpoch()}
	franchises := persons.LibraryFranchises{Cache: cache, Registry: registry, Store: store, Clock: clock.NewFakeAtEpoch()}
	// Until it is counted the list claims no total, a provider's own included.
	if err := store.SetTotal(t.Context(), collection, 9); err != nil {
		t.Fatal(err)
	}
	if before, err := franchises.List(t.Context(), []int64{songs.ID}, paginate.TextCursor{}, 10); err != nil || len(before) != 1 || before[0].Total != nil || len(before[0].Members) != 1 {
		t.Fatalf("List before counting = %+v, %v, want the held work and no total", before, err)
	}
	if err := pass.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	listed, err := franchises.List(t.Context(), []int64{songs.ID}, paginate.TextCursor{}, 10)
	if err != nil || len(listed) != 1 || listed[0].Total == nil {
		t.Fatalf("List = %+v, %v, want the collection with a count", listed, err)
	}
	page, err := franchises.Get(t.Context(), songs.ID, collection)
	if err != nil || page.Total == nil {
		t.Fatalf("Get = %+v, %v, want the collection with a count", page, err)
	}
	if *listed[0].Total != 3 || *page.Total != 3 {
		t.Errorf("list counts %d, page counts %d, want 3 in both: one held and two lacked", *listed[0].Total, *page.Total)
	}
}

// A provider's own count does not replace a counted one, and a page opened later keeps it.
func TestACountedCollectionKeepsItsCount(t *testing.T) {
	opened := adaptertest.NewLibrary(t)
	store := library.NewFranchises(opened)
	collection, err := store.Create(t.Context(), "music", 1, "A series")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetTotal(t.Context(), collection, 7); err != nil {
		t.Fatal(err)
	}
	if row, err := store.Get(t.Context(), collection); err != nil || row.Total != 7 {
		t.Fatalf("Get = %+v, %v, want the provider's 7 before anything was counted", row, err)
	}
	lacked := []library.AbsentWork{{Provider: "p", ExternalID: "2"}, {Provider: "p", ExternalID: "1"}, {Provider: "p", ExternalID: "2"}}
	if total, err := store.SetAbsent(t.Context(), collection, 3, lacked); err != nil || total != 5 {
		t.Fatalf("SetAbsent = %d, %v, want 5: three held and two lacked", total, err)
	}
	if err := store.SetTotal(t.Context(), collection, 9); err != nil {
		t.Fatal(err)
	}
	keys, err := store.AbsentKeys(t.Context(), []int64{collection})
	if err != nil || !reflect.DeepEqual(keys, map[int64][]string{collection: {"p:1", "p:2"}}) {
		t.Fatalf("AbsentKeys = %v, %v", keys, err)
	}
	if row, err := store.Get(t.Context(), collection); err != nil || row.Total != 5 {
		t.Errorf("Get = %+v, %v, want the counted 5 kept", row, err)
	}
	if total, err := store.SetAbsent(t.Context(), collection, 2, nil); err != nil || total != 2 {
		t.Fatalf("SetAbsent = %d, %v, want 2 when nothing is lacked", total, err)
	}
	if err := store.SetTotal(t.Context(), collection, 9); err != nil {
		t.Fatal(err)
	}
	if row, err := store.Get(t.Context(), collection); err != nil || row.Total != 2 {
		t.Errorf("Get = %+v, %v, want the counted 2 kept with nothing lacked", row, err)
	}
}
