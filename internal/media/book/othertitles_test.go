package book

import (
	"context"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/metadata/openlibrary"
	"github.com/makearr/Solarr/internal/metadata/wikidata"
	"github.com/makearr/Solarr/internal/platform/clock"
)

type cycleOpenLibrary struct{ *fakeOpenLibrary }

func (cycleOpenLibrary) ByAuthor(context.Context, string, int) ([]openlibrary.Doc, error) {
	doc := func(id, title, author string) openlibrary.Doc {
		return openlibrary.Doc{Key: "/works/" + id, Title: title, AuthorNames: []string{author}}
	}
	return []openlibrary.Doc{
		doc("OL1001W", "The Lantern Keeper", "Mara Quell"), doc("OL1002W", "Lantern Keeper Reborn", "Mara Quell"),
		doc("OL1003W", "The Lantern Cycle", "Mara Quell"), doc("OL1005W", "The Lantern Cycle Collection", "Mara Quell"), doc("OL1004W", "Somebody's Book", "Someone Else"), doc("OL1001W", "Der Lantern Keeper", "Mara Quell"),
	}, nil
}

type cycleSeries struct{}

func (cycleSeries) BookSeries(context.Context, []string) ([]wikidata.SeriesBook, error) {
	return []wikidata.SeriesBook{
		{SeriesName: "The Lantern Cycle", Title: "The Lantern Keeper", OpenLibrary: []string{"OL1001W"}},
		{SeriesName: "The Lantern Cycle", Title: "Children of the Lantern Keeper"},
		{SeriesName: "The Lantern Cycle", Title: "The Keeper's Lantern", OpenLibrary: []string{"OL1001W"}},
	}, nil
}

func (cycleSeries) BookSeriesNamed(context.Context, string) ([]wikidata.SeriesBook, error) {
	return nil, nil
}

func TestRefresh_KeepsTheAuthorsAndTheSeriesOtherTitles(t *testing.T) {
	opened := openFollowLibrary(t)
	series := library.NewSeries(opened)
	stored, err := series.Upsert(t.Context(), clock.NewFakeAtEpoch().Now(), library.SeriesWrite{
		Work: library.WorkIdentity{MediaType: "book", CanonicalTitle: "The Lantern Keeper", SortTitle: "lantern keeper"},
		IDs:  []library.ExternalIDWrite{{Provider: ProviderOpenLibrary, ExternalID: "OL1001W"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	reader := library.NewSeriesReader(opened)
	service := Service{Format: Ebook, OpenLibrary: cycleOpenLibrary{&fakeOpenLibrary{}}, Wikidata: fakeWikidata{}, SeriesTitles: cycleSeries{},
		Series: series, Reader: reader, Identity: library.NewIdentity(opened), Clock: clock.NewFakeAtEpoch()}
	if _, err := service.Refresh(t.Context(), 0, stored.WorkID); err != nil {
		t.Fatal(err)
	}
	got, err := reader.OtherTitles(t.Context(), stored.WorkID, "book", RoleAuthor)
	if want := []string{"Children of the Lantern Keeper", "Lantern Keeper Reborn"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("other titles = %q, %v; want %q", got, err, want)
	}
}
