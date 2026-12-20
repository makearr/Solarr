package book

import (
	"context"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/metadata/openlibrary"
	"github.com/makearr/Solarr/internal/metadata/podcast"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// openLibraryRemovingTheWork removes the book while the providers are being asked, as a revert does under a running refresh.
type openLibraryRemovingTheWork struct {
	*fakeOpenLibrary
	remove func()
}

func (o openLibraryRemovingTheWork) Work(ctx context.Context, key string) (openlibrary.Work, error) {
	o.remove()
	return o.fakeOpenLibrary.Work(ctx, key)
}

// feedRemovingTheWork is oneEpisodeFeed that removes the show while its feed is read.
type feedRemovingTheWork struct {
	oneEpisodeFeed
	remove func()
}

func (f feedRemovingTheWork) Search(ctx context.Context, title string, limit int) ([]podcast.Show, error) {
	f.remove()
	return f.oneEpisodeFeed.Search(ctx, title, limit)
}

func removeWork(t *testing.T, opened *store.Store, workID int64) func() {
	return func() {
		if _, err := opened.WriteDB().ExecContext(t.Context(), `DELETE FROM work WHERE id = ?`, workID); err != nil {
			t.Error(err)
		}
	}
}

func worksStored(t *testing.T, opened *store.Store) int {
	t.Helper()
	var works int
	if err := opened.WriteDB().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM work`).Scan(&works); err != nil {
		t.Fatal(err)
	}
	return works
}

func TestRefreshOfABookRemovedMeanwhileStoresNothing(t *testing.T) {
	opened := openFollowLibrary(t)
	series := library.NewSeries(opened)
	stored, err := series.Upsert(t.Context(), clock.NewFakeAtEpoch().Now(), library.SeriesWrite{
		Work: library.WorkIdentity{MediaType: "book", CanonicalTitle: "The Lantern Keeper", SortTitle: "lantern keeper"},
		IDs:  []library.ExternalIDWrite{{Provider: ProviderOpenLibrary, ExternalID: "OL1001W"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	service := Service{Format: Ebook, OpenLibrary: openLibraryRemovingTheWork{&fakeOpenLibrary{}, removeWork(t, opened, stored.WorkID)}, GoogleBooks: fakeGoogle{}, Wikidata: fakeWikidata{},
		Series: series, Reader: library.NewSeriesReader(opened), Clock: clock.NewFakeAtEpoch(),
		PriorityFor: func(int64) []string { return []string{"openlibrary"} }}
	if _, err := service.Refresh(t.Context(), 7, stored.WorkID); err != nil {
		t.Fatalf("refresh of a removed book: %v, want it to end quietly", err)
	}
	if works := worksStored(t, opened); works != 0 {
		t.Errorf("works after the refresh = %d, want 0", works)
	}
}

func TestRefreshOfAnAudiobookRemovedMeanwhileStoresNothing(t *testing.T) {
	opened := openFollowLibrary(t)
	series := library.NewSeries(opened)
	stored, err := series.Upsert(t.Context(), clock.NewFakeAtEpoch().Now(), library.SeriesWrite{
		Work: library.WorkIdentity{MediaType: "audiobook", CanonicalTitle: "The Lantern Keeper", SortTitle: "lantern keeper"},
		IDs:  []library.ExternalIDWrite{{Provider: Audiobook.Provider(ProviderOpenLibrary), ExternalID: "OL1001W"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	service := Service{Format: Audiobook, OpenLibrary: openLibraryRemovingTheWork{&fakeOpenLibrary{}, removeWork(t, opened, stored.WorkID)}, GoogleBooks: fakeGoogle{}, Wikidata: fakeWikidata{},
		Series: series, Reader: library.NewSeriesReader(opened), Clock: clock.NewFakeAtEpoch(),
		PriorityFor: func(int64) []string { return []string{"openlibrary"} }}
	if _, err := service.Refresh(t.Context(), 7, stored.WorkID); err != nil {
		t.Fatalf("refresh of a removed audiobook: %v, want it to end quietly", err)
	}
	if works := worksStored(t, opened); works != 0 {
		t.Errorf("works after the refresh = %d, want 0", works)
	}
}

func TestRefreshOfAPodcastShowRemovedMeanwhileStoresNothing(t *testing.T) {
	opened := openFollowLibrary(t)
	series := library.NewSeries(opened)
	stored, err := series.Upsert(t.Context(), clock.NewFakeAtEpoch().Now(), library.SeriesWrite{
		Work: library.WorkIdentity{MediaType: "audiobook", CanonicalTitle: "Daily Lantern", SortTitle: "daily lantern"},
		IDs:  []library.ExternalIDWrite{{Provider: Audiobook.Provider(ProviderPodcast), ExternalID: PersonKey("Daily Lantern")}},
	})
	if err != nil {
		t.Fatal(err)
	}
	service := Service{Format: Audiobook, Shows: &ShowCache{Source: feedRemovingTheWork{remove: removeWork(t, opened, stored.WorkID)}},
		Series: series, Reader: library.NewSeriesReader(opened), Clock: clock.NewFakeAtEpoch()}
	if _, err := service.Refresh(t.Context(), 7, stored.WorkID); err != nil {
		t.Fatalf("refresh of a removed show: %v, want it to end quietly", err)
	}
	if works := worksStored(t, opened); works != 0 {
		t.Errorf("works after the refresh = %d, want 0", works)
	}
}
