package book

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/audible"
	"github.com/makearr/Solarr/internal/metadata/wikidata"
	"github.com/makearr/Solarr/internal/platform/clock"
)

type fakeSeries struct{ asked [][]string }

func (f *fakeSeries) BookSeries(_ context.Context, ids []string) ([]wikidata.SeriesBook, error) {
	f.asked = append(f.asked, ids)
	return []wikidata.SeriesBook{
		{SeriesQID: "Q10", SeriesName: "Lantern Cycle", QID: "Q14", Title: "The Last Lantern", OpenLibrary: []string{"OL1004W"}, Ordinal: "4", Year: 1995},
		{SeriesQID: "Q10", SeriesName: "Lantern Cycle", QID: "Q11", Title: "The Lantern Keeper", OpenLibrary: []string{"OL1001W"}, Ordinal: "1", Year: 1987},
		{SeriesQID: "Q10", SeriesName: "Lantern Cycle", QID: "Q12", Title: "The Ember Gate", OpenLibrary: []string{"OL1002W", "OL1009W"}, Ordinal: "2", Year: 1989},
		{SeriesQID: "Q10", SeriesName: "Lantern Cycle", QID: "Q13", Title: "The Cinder Road", OpenLibrary: []string{"OL1003W"}, Ordinal: "3", Year: 1991},
		{SeriesQID: "Q10", SeriesName: "Lantern Cycle", QID: "Q15", Title: "Tales of the Cycle", Year: 1999},
		{SeriesQID: "Q20", SeriesName: "Collected Quell", QID: "Q11", Title: "The Lantern Keeper", OpenLibrary: []string{"OL1001W"}},
		{SeriesQID: "Q20", SeriesName: "Collected Quell", QID: "Q21", Title: "Another Book", OpenLibrary: []string{"OL1021W"}},
	}, nil
}

func TestASeriesMissingBooksAreThoseItHoldsUnderNoIDInSeriesOrder(t *testing.T) {
	opened := openFollowLibrary(t)
	now := clock.NewFakeAtEpoch().Now()
	series := library.NewSeries(opened)
	inSeries := func(title, openLibrary string) {
		t.Helper()
		if _, err := series.Upsert(t.Context(), now, library.SeriesWrite{
			Work:      library.WorkIdentity{MediaType: "book", CanonicalTitle: title, SortTitle: title},
			IDs:       []library.ExternalIDWrite{{Provider: ProviderOpenLibrary, ExternalID: openLibrary}},
			Franchise: &library.SeriesFranchiseWrite{Provider: ProviderSeries, ExternalID: PersonKey("Lantern Cycle"), Name: "Lantern Cycle"},
		}); err != nil {
			t.Fatal(err)
		}
	}
	inSeries("The Lantern Keeper", "OL1001W")
	inSeries("The Ember Gate", "OL1009W")
	exclusions := library.NewExclusions(opened)
	if err := exclusions.Exclude(t.Context(), now, "book", "The Cinder Road", []library.ExternalIDWrite{{Provider: ProviderOpenLibrary, ExternalID: "OL1003W"}}); err != nil {
		t.Fatal(err)
	}
	summaries, err := library.NewFranchises(opened).Summaries(t.Context(), "book")
	if err != nil || len(summaries) != 1 {
		t.Fatalf("collections = %+v, %v; want the series", summaries, err)
	}
	source := &fakeSeries{}
	books := SeriesBooks{
		Franchises: library.NewFranchises(opened), Reader: library.NewSeriesReader(opened), Source: source,
		Catalog: Catalog{Service: Service{Format: Ebook, Series: series, Exclusions: exclusions}},
	}
	missing, err := books.MissingFranchiseMembers(t.Context(), 5, summaries[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	want := []media.FranchiseMember{{Title: "The Last Lantern", Year: 1995, Provider: ProviderOpenLibrary, ExternalID: "OL1004W"}}
	if !reflect.DeepEqual(missing, want) {
		t.Errorf("missing = %+v\nwant %+v: book 2 is held under its other id, 3 is excluded, the untitled-id one cannot be added, Q20 is another series", missing, want)
	}
	if len(source.asked) != 1 || len(source.asked[0]) != 2 {
		t.Errorf("asked = %v, want the two held books' ids", source.asked)
	}
}

type fakeLister []ListedBook

func (f fakeLister) ListSeries(context.Context, string) ([]ListedBook, error) { return f, nil }

// The provider's list completes Wikidata's: a book Wikidata gives no Open Library id is added by the provider's id, a
// book only the provider knows is listed too, and the count is the whole series.
func TestASeriesIsCompletedFromTheBookProvidersList(t *testing.T) {
	opened := openFollowLibrary(t)
	now := clock.NewFakeAtEpoch().Now()
	series := library.NewSeries(opened)
	if _, err := series.Upsert(t.Context(), now, library.SeriesWrite{
		Work:      library.WorkIdentity{MediaType: "book", CanonicalTitle: "The Lantern Keeper", SortTitle: "The Lantern Keeper"},
		IDs:       []library.ExternalIDWrite{{Provider: ProviderOpenLibrary, ExternalID: "OL1001W"}},
		Franchise: &library.SeriesFranchiseWrite{Provider: ProviderSeries, ExternalID: PersonKey("Lantern Cycle"), Name: "Lantern Cycle"},
	}); err != nil {
		t.Fatal(err)
	}
	summaries, err := library.NewFranchises(opened).Summaries(t.Context(), "book")
	if err != nil || len(summaries) != 1 {
		t.Fatalf("collections = %+v, %v", summaries, err)
	}
	books := SeriesBooks{
		Franchises: library.NewFranchises(opened), Reader: library.NewSeriesReader(opened), Source: &fakeSeries{},
		Lister: fakeLister{
			{ID: "1", Title: "The Lantern Keeper", Position: 1},
			{ID: "15", Title: "Tales of the Cycle", Year: 1999},
			{ID: "16", Title: "Book Five", Year: 2001, Position: 5},
		},
		Catalog: Catalog{Service: Service{Format: Ebook, Series: series, Exclusions: library.NewExclusions(opened)}},
	}
	missing, err := books.MissingFranchiseMembers(t.Context(), 5, summaries[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, member := range missing {
		got = append(got, member.Provider+":"+member.ExternalID)
	}
	want := []string{ProviderOpenLibrary + ":OL1002W", ProviderOpenLibrary + ":OL1003W", ProviderOpenLibrary + ":OL1004W", ProviderHardcover + ":16", ProviderHardcover + ":15"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("missing = %v, want %v in series order", got, want)
	}
	facts := books.FranchiseFacts(t.Context(), []media.FranchiseRef{{ID: summaries[0].ID}})
	if facts[summaries[0].ID].Total != 6 {
		t.Errorf("series total = %+v, want 6 books in all", facts)
	}
}

// A collection lists the books in the languages its library prefers: a translation the provider lists is not part of the
// series there, a book that states no language is.
func TestASeriesLeavesOutBooksInLanguagesTheLibraryDoesNotPrefer(t *testing.T) {
	opened := openFollowLibrary(t)
	now := clock.NewFakeAtEpoch().Now()
	series := library.NewSeries(opened)
	if _, err := series.Upsert(t.Context(), now, library.SeriesWrite{
		Work:      library.WorkIdentity{MediaType: "book", CanonicalTitle: "The Lantern Keeper", SortTitle: "The Lantern Keeper"},
		IDs:       []library.ExternalIDWrite{{Provider: ProviderOpenLibrary, ExternalID: "OL1001W"}},
		Franchise: &library.SeriesFranchiseWrite{Provider: ProviderSeries, ExternalID: PersonKey("Lantern Cycle"), Name: "Lantern Cycle"},
	}); err != nil {
		t.Fatal(err)
	}
	summaries, err := library.NewFranchises(opened).Summaries(t.Context(), "book")
	if err != nil || len(summaries) != 1 {
		t.Fatalf("collections = %+v, %v", summaries, err)
	}
	books := SeriesBooks{
		Franchises: library.NewFranchises(opened), Reader: library.NewSeriesReader(opened), Source: &fakeSeries{},
		Lister: fakeLister{
			{ID: "20", Title: "Fuenf Buecher", Year: 2002, Position: 6, Language: "de"},
			{ID: "21", Title: "Book Seven", Year: 2003, Position: 7, Language: "en"},
			{ID: "22", Title: "Book Eight", Year: 2004, Position: 8},
		},
		Languages: func(int64) []string { return []string{"en"} },
		Catalog:   Catalog{Service: Service{Format: Ebook, Series: series, Exclusions: library.NewExclusions(opened)}},
	}
	missing, err := books.MissingFranchiseMembers(t.Context(), 5, summaries[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, member := range missing {
		if member.Provider == ProviderHardcover {
			got = append(got, member.ExternalID)
		}
	}
	if want := []string{"21", "22"}; !reflect.DeepEqual(got, want) {
		t.Errorf("listed books = %v, want %v: the German one is another language", got, want)
	}
}

func (f *fakeSeries) BookSeriesNamed(context.Context, string) ([]wikidata.SeriesBook, error) {
	return nil, nil
}

// namedSeries answers only by name, as Wikidata does for books that carry no Open Library id.
type namedSeries struct{ fakeSeries }

func (n *namedSeries) BookSeries(context.Context, []string) ([]wikidata.SeriesBook, error) {
	return nil, nil
}

func (n *namedSeries) BookSeriesNamed(ctx context.Context, name string) ([]wikidata.SeriesBook, error) {
	if name != "Lantern Cycle" {
		return nil, nil
	}
	return n.fakeSeries.BookSeries(ctx, nil)
}

func TestASeriesOfBooksWithoutOpenLibraryIDsIsListedByItsName(t *testing.T) {
	opened := openFollowLibrary(t)
	now := clock.NewFakeAtEpoch().Now()
	series := library.NewSeries(opened)
	if _, err := series.Upsert(t.Context(), now, library.SeriesWrite{
		Work:      library.WorkIdentity{MediaType: "book", CanonicalTitle: "The Lantern Keeper", SortTitle: "The Lantern Keeper"},
		IDs:       []library.ExternalIDWrite{{Provider: "audible", ExternalID: "B000000001"}},
		Franchise: &library.SeriesFranchiseWrite{Provider: ProviderSeries, ExternalID: PersonKey("Lantern Cycle"), Name: "Lantern Cycle"},
	}); err != nil {
		t.Fatal(err)
	}
	summaries, err := library.NewFranchises(opened).Summaries(t.Context(), "book")
	if err != nil || len(summaries) != 1 {
		t.Fatalf("collections = %+v, %v; want the series", summaries, err)
	}
	books := SeriesBooks{
		Franchises: library.NewFranchises(opened), Reader: library.NewSeriesReader(opened), Source: &namedSeries{},
		Titles:  library.NewWorks(opened),
		Catalog: Catalog{Service: Service{Format: Ebook, Series: series, Exclusions: library.NewExclusions(opened)}},
	}
	missing, err := books.MissingFranchiseMembers(t.Context(), 5, summaries[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, member := range missing {
		titles = append(titles, member.Title)
	}
	want := []string{"The Ember Gate", "The Cinder Road", "The Last Lantern"}
	if !reflect.DeepEqual(titles, want) {
		t.Errorf("missing = %v, want %v: the held first book is told from the listed one by its title", titles, want)
	}
}

type audibleSeries []ListedBook

func (a audibleSeries) ListSeries(context.Context, string) ([]ListedBook, error) { return a, nil }

func TestASeriesIsWholeFromAudiblesListAndHeldWorksJoinByTheirAudibleID(t *testing.T) {
	opened := openFollowLibrary(t)
	now := clock.NewFakeAtEpoch().Now()
	series := library.NewSeries(opened)
	franchises := library.NewFranchises(opened)
	held := func(title, asin string) int64 {
		t.Helper()
		result, err := series.Upsert(t.Context(), now, library.SeriesWrite{
			Work: library.WorkIdentity{MediaType: "audiobook", CanonicalTitle: title, SortTitle: title},
			IDs:  []library.ExternalIDWrite{{Provider: Audiobook.Provider(ProviderAudible), ExternalID: asin}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return result.WorkID
	}
	first, third := held("The Lantern Keeper", "B000000001"), held("The Cinder Road", "B000000003")
	if _, err := franchises.Join(t.Context(), "audiobook", ProviderSeries, PersonKey("Lantern Cycle"), "Lantern Cycle", first); err != nil {
		t.Fatal(err)
	}
	var listed audibleSeries
	for index, title := range []string{"The Lantern Keeper", "The Ember Gate", "The Cinder Road", "The Last Lantern", "The Quiet Lantern", "The Lantern Court"} {
		listed = append(listed, ListedBook{ID: "B00000000" + string(rune('1'+index)), Title: title, Position: float64(index + 1), Provider: ProviderAudible})
	}
	summaries, err := franchises.Summaries(t.Context(), "audiobook")
	if err != nil || len(summaries) != 1 {
		t.Fatalf("collections = %+v, %v", summaries, err)
	}
	books := SeriesBooks{
		Franchises: franchises, Reader: library.NewSeriesReader(opened), MoreListers: []SeriesLister{listed}, Titles: library.NewWorks(opened),
		Catalog: Catalog{Service: Service{Format: Audiobook, Series: series, Exclusions: library.NewExclusions(opened)}},
	}
	members, err := books.members(t.Context(), summaries[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	heldCount := 0
	for _, member := range members {
		if member.held {
			heldCount++
		}
	}
	if len(members) != 6 || heldCount != 2 {
		t.Fatalf("members = %d, held = %d, want 6 and 2", len(members), heldCount)
	}
	inside, err := franchises.MembersOf(t.Context(), summaries[0].ID)
	if err != nil || len(inside) != 2 || !slices.Contains(inside, third) {
		t.Errorf("collection holds %v, %v, want both held works joined", inside, err)
	}
}

type fakeAudibleCatalog []audible.Product

func (f fakeAudibleCatalog) Search(context.Context, string, string, int) ([]audible.Product, error) {
	return f, nil
}

func (f fakeAudibleCatalog) Book(context.Context, string) (audible.Book, error) {
	return audible.Book{}, nil
}

func TestAudibleSeriesListsOnlyProductsOfTheNamedSeriesWithTheirPlace(t *testing.T) {
	var inSeries, other audible.Product
	inSeries.ASIN, inSeries.Title, inSeries.ReleaseDate, inSeries.Language = "B000000002", "The Ember Gate", "1989-01-01", "english"
	inSeries.Series = []struct {
		ASIN     string `json:"asin"`
		Title    string `json:"title"`
		Sequence string `json:"sequence"`
	}{{Title: "Lantern Cycle", Sequence: "2"}}
	other.ASIN, other.Title = "B000000099", "Unrelated"
	got, err := AudibleSeries{Source: fakeAudibleCatalog{inSeries, other}}.ListSeries(t.Context(), "lantern cycle")
	want := []ListedBook{{ID: "B000000002", Title: "The Ember Gate", Year: 1989, Position: 2, Language: "en", Provider: ProviderAudible}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("listed = %+v, %v, want %+v", got, err, want)
	}
}

func TestASeriesListsOneMemberPerPlaceWhateverLanguageAnEditionIsIn(t *testing.T) {
	members := []seriesMember{
		{title: "The Lantern Keeper", ordinal: 1, language: "en"},
		{title: "Der Laternenhueter Zwei", ordinal: 2, language: "de"},
		{title: "The Ember Gate", ordinal: 2, language: "en"},
		{title: "The Cinder Road", ordinal: 3, language: "en"},
	}
	got := foldTranslations(members, nil)
	var titles []string
	for _, member := range got {
		titles = append(titles, member.title)
	}
	if want := []string{"The Lantern Keeper", "The Ember Gate", "The Cinder Road"}; !slices.Equal(titles, want) {
		t.Errorf("members = %v, want %v: the German edition of part 2 is not a part of its own", titles, want)
	}
	if held := foldTranslations([]seriesMember{{title: "Zwei", ordinal: 2, language: "de", held: true}, {title: "Two", ordinal: 2, language: "en"}}, nil); len(held) != 1 || held[0].title != "Zwei" {
		t.Errorf("members = %+v, want the held edition to stand for its place", held)
	}
}

func TestASeriesDropsABookInALanguageTheLibraryDoesNotRead(t *testing.T) {
	members := []seriesMember{
		{title: "The Lantern Keeper", ordinal: 1, language: "en"},
		{title: "Der Laternenhueter Zwei", ordinal: 2, language: "de"},
		{title: "Held German", ordinal: 3, language: "de", held: true},
	}
	got := foldTranslations(members, []string{"en"})
	if len(got) != 2 || got[0].title != "The Lantern Keeper" || got[1].title != "Held German" {
		t.Errorf("members = %+v, want the English part 1 and the held part 3", got)
	}
}
