package book

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/bookmeta"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parsebook"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/audible"
	"github.com/makearr/Solarr/internal/metadata/googlebooks"
	"github.com/makearr/Solarr/internal/metadata/openlibrary"
	"github.com/makearr/Solarr/internal/metadata/wikidata"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

type fakeOpenLibrary struct {
	asked []string
	works []openlibrary.Doc
}

func (f *fakeOpenLibrary) Search(_ context.Context, title, author string, _ int) ([]openlibrary.Doc, error) {
	f.asked = append(f.asked, "search:"+title+"|"+author)
	return []openlibrary.Doc{{Key: "/works/OL1001W", Title: "The Lantern Keeper", AuthorNames: []string{"Mara Quell"}}}, nil
}

func (f *fakeOpenLibrary) ByAuthor(_ context.Context, author string, _ int) ([]openlibrary.Doc, error) {
	f.asked = append(f.asked, "author:"+author)
	return []openlibrary.Doc{
		{Key: "/works/OL1001W", Title: "The Lantern Keeper", AuthorNames: []string{"Mara Quell"}, FirstPublishYear: 1987},
		{Key: "/works/OL1002W", Title: "The Glass Orchard", AuthorNames: []string{"Mara Quell"}, FirstPublishYear: 1991, CoverID: 7},
		{Key: "/works/OL1003W", Title: "Not Hers", AuthorNames: []string{"Someone Else"}, FirstPublishYear: 2001},
	}, nil
}

func (f *fakeOpenLibrary) ByAuthorKey(_ context.Context, authorID string, limit, offset int) ([]openlibrary.Doc, int, error) {
	f.asked = append(f.asked, fmt.Sprintf("key:%s@%d", authorID, offset))
	if f.works == nil {
		return nil, 0, nil
	}
	return f.works[min(offset, len(f.works)):min(offset+limit, len(f.works))], len(f.works), nil
}

func (f *fakeOpenLibrary) Doc(_ context.Context, workID string) (openlibrary.Doc, error) {
	return openlibrary.Doc{Key: "/works/" + workID, Title: "The Lantern Keeper", AuthorNames: []string{"Mara Quell"}, AuthorKeys: []string{"OL2001A"},
		FirstPublishYear: 1987, Publishers: []string{"Northlight"}, Pages: 312, Languages: []string{"eng"}, ISBN: []string{"0000000000", "9780000000002"}}, nil
}

func (f *fakeOpenLibrary) Work(_ context.Context, workID string) (openlibrary.Work, error) {
	f.asked = append(f.asked, "work:"+workID)
	if workID != "OL1001W" {
		return openlibrary.Work{}, openlibrary.ErrNotFound
	}
	return openlibrary.Work{Key: "/works/OL1001W", Title: "The Lantern Keeper", Description: "Open Library's own words.",
		Subjects: []string{"Fantasy fiction", "Accessible book", "Fiction / Fantasy / Epic"}, Covers: []int64{42}}, nil
}

func (f *fakeOpenLibrary) ByISBN(_ context.Context, isbn string) (openlibrary.Edition, error) {
	f.asked = append(f.asked, "isbn:"+isbn)
	return openlibrary.Edition{}, openlibrary.ErrNotFound
}

type fakeGoogle struct{}

func (fakeGoogle) Volume(context.Context, string) (googlebooks.Volume, error) {
	var volume googlebooks.Volume
	volume.ID = "abcDEF123"
	volume.VolumeInfo.Title, volume.VolumeInfo.Description, volume.VolumeInfo.PageCount = "The Lantern Keeper", "Google's words.", 320
	volume.VolumeInfo.Categories = []string{"Fiction"}
	return volume, nil
}
func (fakeGoogle) Search(context.Context, string, string, int) ([]googlebooks.Volume, error) {
	return nil, nil
}
func (fakeGoogle) ByISBN(ctx context.Context, _ string) (googlebooks.Volume, error) {
	return fakeGoogle{}.Volume(ctx, "")
}

type fakeWikidata struct{}

func (fakeWikidata) BookIDs(context.Context, string) (wikidata.WorkIDs, bool, error) {
	return wikidata.WorkIDs{QID: "Q500", OpenLibrary: "OL1001W", GoogleBooks: "abcDEF123", Goodreads: "77"}, true, nil
}

func (fakeWikidata) BookIDsByISBN(context.Context, string) (wikidata.WorkIDs, bool, error) {
	return wikidata.WorkIDs{}, false, nil
}

func (fakeWikidata) FactsOf(_ context.Context, _ wikidata.FactKind, ids []string) (map[string]wikidata.WorkFacts, error) {
	return map[string]wikidata.WorkFacts{ids[0]: {QID: "Q500", OriginalTitle: "Der Laternenhüter", Summary: "Wikipedia's lead about the lantern keeper.", Date: "1986-11-02",
		Makers: []string{"Mara Quell"}, Series: &wikidata.SeriesPlace{QID: "Q600", Name: "The Lantern Cycle", Position: "1"}}}, nil
}

type fakeAudible struct{}

func (fakeAudible) Search(context.Context, string, string, int) ([]audible.Product, error) {
	return nil, nil
}
func (fakeAudible) Book(_ context.Context, asin string) (audible.Book, error) {
	return audible.Book{ASIN: asin, Title: "The Lantern Keeper", Authors: []audible.Person{{Name: "Mara Quell"}}, Narrators: []audible.Person{{Name: "Tobin Reyes"}},
		RuntimeLengthMin: 612, ReleaseDate: "2015-03-02T00:00:00.000Z", SeriesPrimary: &audible.SeriesRef{Name: "The Lantern Cycle", Position: "Book 1"}}, nil
}

func TestFetchFor_WikidataLeadsWhatItHoldsAndNeverTheTitle(t *testing.T) {
	openLibrary := &fakeOpenLibrary{}
	service := Service{Format: Ebook, OpenLibrary: openLibrary, GoogleBooks: fakeGoogle{}, Wikidata: fakeWikidata{}}
	book, err := service.FetchFor(t.Context(), 0, IDs{OpenLibrary: "OL1001W"}, Hint{})
	if err != nil {
		t.Fatal(err)
	}
	if book.Title != "The Lantern Keeper" || book.Overview != "Wikipedia's lead about the lantern keeper." || book.Year != 1986 || book.Pages != 312 {
		t.Errorf("book = %+v", book)
	}
	if !reflect.DeepEqual(book.IDs, IDs{OpenLibrary: "OL1001W", GoogleBooks: "abcDEF123", ISBN: "9780000000002", Goodreads: "77", Wikidata: "Q500"}) {
		t.Errorf("ids = %+v", book.IDs)
	}
	if book.Series == nil || *book.Series != (Series{Key: "Q600", Name: "The Lantern Cycle", Position: "1"}) {
		t.Errorf("series = %+v", book.Series)
	}
	if !slices.Contains(book.Aliases, "Der Laternenhüter") {
		t.Errorf("the original title should be another name: %v", book.Aliases)
	}
	if !reflect.DeepEqual(book.Genres, []string{"Fantasy fiction", "Epic"}) {
		t.Errorf("genres = %v", book.Genres)
	}
	if book.Credits[0].Image == "" || book.Credits[0].OpenLibrary != "OL2001A" {
		t.Errorf("the author's photo and key should come from Open Library: %+v", book.Credits)
	}
}

func TestFetchFor_TheLibrarysOwnOrderDecides(t *testing.T) {
	service := Service{Format: Ebook, OpenLibrary: &fakeOpenLibrary{}, GoogleBooks: fakeGoogle{}, Wikidata: fakeWikidata{},
		PriorityFor: func(int64) []string { return []string{"googlebooks", "openlibrary"} }}
	book, err := service.FetchFor(t.Context(), 7, IDs{OpenLibrary: "OL1001W"}, Hint{})
	if err != nil {
		t.Fatal(err)
	}
	if book.Overview != "Open Library's own words." || book.Pages != 320 || book.Series != nil {
		t.Errorf("Google first, the fuller description still taken, Wikidata not asked: %+v", book)
	}
}

func TestFetchFor_AnAudiobookFindsItsWorkFromItsReading(t *testing.T) {
	openLibrary := &fakeOpenLibrary{}
	service := Service{Format: Audiobook, OpenLibrary: openLibrary, Audible: fakeAudible{}}
	book, err := service.FetchFor(t.Context(), 0, IDs{ASIN: "B000000001"}, Hint{})
	if err != nil {
		t.Fatal(err)
	}
	if book.IDs.OpenLibrary != "OL1001W" || book.RuntimeMin != 612 || book.Series.Position != "1" || book.Published != "2015-03-02" {
		t.Errorf("book = %+v", book)
	}
	if !slices.Contains(openLibrary.asked, "search:The Lantern Keeper|Mara Quell") {
		t.Errorf("asked %v", openLibrary.asked)
	}
	roles := map[string]string{}
	for _, credit := range book.Credits {
		roles[credit.Role] = credit.Name
	}
	if roles[RoleNarrator] != "Tobin Reyes" || roles[RoleAuthor] != "Mara Quell" {
		t.Errorf("credits = %+v", book.Credits)
	}
}

func TestFormat_AnAudiobookKeepsItsWorkIDsApartFromTheBooks(t *testing.T) {
	ids := IDs{OpenLibrary: "OL1001W", ASIN: "B000000001", ISBN: "9780000000002"}
	providers := func(format Format) []string {
		var out []string
		for _, write := range format.idWrites(ids) {
			out = append(out, write.Provider)
		}
		return out
	}
	if got := providers(Ebook); !reflect.DeepEqual(got, []string{"audible", "openlibrary", "isbn"}) {
		t.Errorf("book providers = %v", got)
	}
	if got := providers(Audiobook); !reflect.DeepEqual(got, []string{"audible", "openlibrary:audiobook", "isbn:audiobook"}) {
		t.Errorf("audiobook providers = %v", got)
	}
	stored := map[string]string{"audible": "B000000001", "openlibrary:audiobook": "OL1001W"}
	if got := Audiobook.idsOf(stored); got != (IDs{OpenLibrary: "OL1001W", ASIN: "B000000001"}) {
		t.Errorf("read back %+v", got)
	}
	if named, ok := Audiobook.NamedIDs("openlibrary:audiobook", "OL1001W"); !ok || named.OpenLibrary != "OL1001W" {
		t.Errorf("named %+v %v", named, ok)
	}
}

func TestReleaseFacts_StandsTheClaimedFormatInForTheFile(t *testing.T) {
	info, _ := parsebook.Parse("Mara Quell - The Lantern Keeper (2015) [M4B] 64k")
	facts := ReleaseFacts(Audiobook, info, indexer.RawItem{Title: "x"}, "newznab")
	if facts.File.Extension != "m4b" || facts.File.AudioCodec != "aac" || facts.File.AudioBitrate != 64000 {
		t.Errorf("facts = %+v", facts.File)
	}
	if Ebook.Claims(info) {
		t.Error("an M4B release is no ebook")
	}
}

func TestPickCandidate_TakesTheExactTitleByTheNamedAuthorOnly(t *testing.T) {
	candidates := []Candidate{
		{IDs: IDs{OpenLibrary: "OL9W"}, Title: "The Lantern Keeper", Author: "Tobin Reyes"},
		{IDs: IDs{OpenLibrary: "OL1001W"}, Title: "The Lantern Keeper", Author: "Mara Quell"},
	}
	pick, _, ok := pickCandidate(candidates, parsebook.Info{Title: "The Lantern Keeper", Author: "Mara Quell"})
	if !ok || pick.IDs.OpenLibrary != "OL1001W" {
		t.Errorf("pick = %+v, %v", pick, ok)
	}
	if _, _, ok := pickCandidate(candidates, parsebook.Info{Title: "The Lantern Keeper"}); ok {
		t.Error("two books of one title and no author named is a person's decision")
	}
}

func TestPickCandidate_AnEditionSuffixAndAnAuthorInAnotherScriptDoNotHideTheBook(t *testing.T) {
	candidates := []Candidate{{IDs: IDs{OpenLibrary: "OL7W"}, Title: "The Lantern Keeper (Lantern Series Book 2)", Author: "马拉"}}
	pick, _, ok := pickCandidate(candidates, parsebook.Info{Title: "The Lantern Keeper", Author: "Mara Quell"})
	if !ok || pick.IDs.OpenLibrary != "OL7W" {
		t.Errorf("pick = %+v, %v", pick, ok)
	}
	candidates[0].Author = "Tobin Reyes"
	if _, _, ok := pickCandidate(candidates, parsebook.Info{Title: "The Lantern Keeper", Author: "Mara Quell"}); ok {
		t.Error("a readable other author is not the named one")
	}
}

func TestPickCandidate_ASubtitleAfterTheNamedTitleIsTheBookOnlyByTheNamedAuthorAndAlone(t *testing.T) {
	candidates := []Candidate{{IDs: IDs{OpenLibrary: "OL8W"}, Title: "Ember Roads: Detox Your Mind for Clearer Thinking", Author: "Mara Quell"}}
	info := parsebook.Info{Title: "Detox Your Mind", Titles: []string{"Detox Your Mind", "Ember Roads"}, Author: "Mara Quell"}
	if pick, _, ok := pickCandidate(candidates, info); !ok || pick.IDs.OpenLibrary != "OL8W" {
		t.Errorf("pick = %+v, %v", pick, ok)
	}
	candidates = append(candidates, Candidate{IDs: IDs{OpenLibrary: "OL9W"}, Title: "Ember Roads: The Second Volume", Author: "Mara Quell"})
	if _, _, ok := pickCandidate(candidates, info); ok {
		t.Error("two subtitled hits are a person's decision")
	}
	candidates = candidates[:1]
	candidates[0].Author = "Tobin Reyes"
	if _, _, ok := pickCandidate(candidates, info); ok {
		t.Error("another author's book is not the named one")
	}
}

func TestOtherReadings_AreTheTitlesNotYetSearchedAtMostTwo(t *testing.T) {
	info := parsebook.Info{Title: "A Novel", Titles: []string{"A Novel", "Ember Roads - A Novel", "Ember Roads", "Ember Roads", "Third"}}
	if got, want := otherReadings(info), []string{"Ember Roads - A Novel", "Ember Roads"}; !reflect.DeepEqual(got, want) {
		t.Errorf("readings %v, want %v", got, want)
	}
}

func TestWarn_APausedProviderIsNotAWarningPerBook(t *testing.T) {
	var logged strings.Builder
	service := Service{Format: Ebook, Logger: slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelInfo}))}
	service.warn("googlebooks", "isbn", fmt.Errorf("googlebooks: %w", &httpx.OpenError{Provider: "googlebooks"}))
	if logged.Len() != 0 {
		t.Errorf("logged %q for a paused provider, want nothing at info or above", logged.String())
	}
	service.warn("googlebooks", "isbn", errors.New("googlebooks: status 500"))
	if !strings.Contains(logged.String(), "book metadata source failed") {
		t.Errorf("logged %q for a failure, want a warning", logged.String())
	}
}

func TestPickCandidate_AnExactTitleByTheNamedAuthorIsTakenWhereverTheProviderRanksIt(t *testing.T) {
	var candidates []Candidate
	for i, title := range []string{"Book Four", "Book Five", "Book Six", "Book Seven", "Book Eight", "Book Nine", "Book Ten", "Dungeon Crawler Carl"} {
		candidates = append(candidates, Candidate{IDs: IDs{ASIN: "B00000000" + string(rune('0'+i))}, Title: title, Author: "Matt Dinniman"})
	}
	pick, _, ok := pickCandidate(candidates, parsebook.Info{Title: "Dungeon Crawler Carl", Author: "Matt Dinniman"})
	if !ok || pick.Title != "Dungeon Crawler Carl" {
		t.Errorf("pick = %+v, %v", pick, ok)
	}
	if _, _, ok := pickCandidate(candidates, parsebook.Info{Title: "Dungeon Crawler Carl"}); ok {
		t.Error("an exact title below the top three was taken with no author named")
	}
}

func TestPickCandidate_ABookByTwoAuthorsIsFoundUnderEither(t *testing.T) {
	candidates := []Candidate{{IDs: IDs{ASIN: "B00DUX1RT2"}, Title: "The Long War", Author: "Stephen Baxter", CoAuthors: []string{"Terry Pratchett"}}}
	if pick, _, ok := pickCandidate(candidates, parsebook.Info{Title: "The Long War", Author: "Terry Pratchett"}); !ok || pick.IDs.ASIN != "B00DUX1RT2" {
		t.Errorf("pick = %+v, %v", pick, ok)
	}
	if _, _, ok := pickCandidate(candidates, parsebook.Info{Title: "The Long War", Author: "Mara Quell"}); ok {
		t.Error("a book by neither author was taken")
	}
}

func TestPickCandidate_AFolderThatPrefixesTheSeriesNamesTheBookByTheLastWordsAndTheAuthor(t *testing.T) {
	candidates := []Candidate{{IDs: IDs{OpenLibrary: "OL5W"}, Title: "The Last Ember", Author: "Mara Quell"}}
	info := parsebook.Info{Title: "Lantern Cycle and the Last Ember", Author: "Mara Quell"}
	pick, confidence, ok := pickCandidate(candidates, info)
	if !ok || pick.IDs.OpenLibrary != "OL5W" || confidence != model.FolderLooseMatch {
		t.Errorf("pick = %+v, %v, %v; want the book at the loose confidence", pick, confidence, ok)
	}
	candidates[0].Author = "Tobin Reyes"
	if _, _, ok := pickCandidate(candidates, info); ok {
		t.Error("another author's book of those last words was taken")
	}
	if _, _, ok := pickCandidate([]Candidate{{Title: "Ember", Author: "Mara Quell"}}, info); ok {
		t.Error("a single last word was taken for a title")
	}
}

type searchOpenLibrary struct {
	*fakeOpenLibrary
	docs []openlibrary.Doc
}

func (f searchOpenLibrary) Search(context.Context, string, string, int) ([]openlibrary.Doc, error) {
	f.asked = append(f.asked, "search")
	return f.docs, nil
}

type searchGoogle struct {
	fakeGoogle
	volumes []googlebooks.Volume
	asked   *int
}

func (f searchGoogle) Search(context.Context, string, string, int) ([]googlebooks.Volume, error) {
	*f.asked++
	return f.volumes, nil
}

func googleVolume(title string, authors ...string) googlebooks.Volume {
	var volume googlebooks.Volume
	volume.ID = "vol" + title
	volume.VolumeInfo.Title, volume.VolumeInfo.Authors = title, authors
	return volume
}

func TestSearchUntil_AsksTheNextSourceWhenTheHitsAreNotTheBook(t *testing.T) {
	asked := 0
	format := Ebook
	format.Sources = []string{settings.BookSourceOpenLibrary, settings.BookSourceGoogleBooks}
	service := Service{
		Format:      format,
		OpenLibrary: searchOpenLibrary{fakeOpenLibrary: &fakeOpenLibrary{}, docs: []openlibrary.Doc{{Key: "/works/OL1W", Title: "Another Book", AuthorNames: []string{"Someone Else"}}}},
		GoogleBooks: searchGoogle{volumes: []googlebooks.Volume{googleVolume("The Lantern Keeper", "Mara Quell", "Jo Vale")}, asked: &asked},
	}
	info := parsebook.Info{Title: "The Lantern Keeper", Author: "Jo Vale"}
	placed := func(found []Candidate) bool { _, _, ok := pickCandidate(found, info); return ok }
	found, err := service.SearchUntil(context.Background(), 0, info.Title, info.Author, 10, placed)
	if err != nil || len(found) != 2 {
		t.Fatalf("found %d, err %v", len(found), err)
	}
	pick, _, ok := pickCandidate(found, info)
	if !ok || pick.Title != "The Lantern Keeper" || !slices.Equal(pick.CoAuthors, []string{"Jo Vale"}) {
		t.Errorf("pick %+v ok=%v", pick, ok)
	}
	asked = 0
	service.OpenLibrary = searchOpenLibrary{fakeOpenLibrary: &fakeOpenLibrary{}, docs: []openlibrary.Doc{{Key: "/works/OL2W", Title: "The Lantern Keeper", AuthorNames: []string{"Jo Vale"}}}}
	if _, err := service.SearchUntil(context.Background(), 0, info.Title, info.Author, 10, placed); err != nil || asked != 0 {
		t.Errorf("second source asked %d times after the first placed the book, err %v", asked, err)
	}
}

func TestRefreshedAnotherBook_ANeighbourWithOtherIdsIsRefusedARetitledBookIsNot(t *testing.T) {
	stored := IDs{OpenLibrary: "OL1W", ISBN: "9780000000001"}
	cases := []struct {
		name                 string
		storedTitle, fetched string
		fetchedIDs           IDs
		want                 bool
	}{
		{"same title", "Dune", "Dune", IDs{OpenLibrary: "OL9W"}, false},
		{"same title folded", "Dune!", "dune", IDs{OpenLibrary: "OL9W"}, false},
		{"neighbour, other ids", "Dune", "Dune Messiah", IDs{OpenLibrary: "OL2W", ISBN: "9780000000002"}, true},
		{"retitled, same id", "Dune", "Dune (Deluxe)", IDs{OpenLibrary: "OL1W"}, false},
		{"neighbour without ids", "Dune", "Dune Messiah", IDs{}, false},
	}
	for _, c := range cases {
		if got := refreshedAnotherBook(c.storedTitle, c.fetched, stored, c.fetchedIDs); got != c.want {
			t.Errorf("%s: refreshedAnotherBook = %v, want %v", c.name, got, c.want)
		}
	}
}

// downOpenLibrary answers every work with an outage, as Open Library timing out does.
type downOpenLibrary struct{ *fakeOpenLibrary }

func (downOpenLibrary) Work(context.Context, string) (openlibrary.Work, error) {
	return openlibrary.Work{}, errors.New("timeout")
}

func TestFetchFor_NamesTheSourcesThatAnsweredAnErrorNotTheOnesThatKnewNothing(t *testing.T) {
	service := Service{Format: Ebook, OpenLibrary: downOpenLibrary{&fakeOpenLibrary{}}, GoogleBooks: fakeGoogle{}, Wikidata: fakeWikidata{},
		PriorityFor: func(int64) []string { return []string{"openlibrary", "googlebooks"} }}
	book, err := service.FetchFor(t.Context(), 7, IDs{OpenLibrary: "OL1001W", GoogleBooks: "gb1"}, Hint{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(book.Failed, []string{"openlibrary"}) {
		t.Errorf("Failed = %v, want only openlibrary", book.Failed)
	}
}

func TestFailedSupplier_OnlyASourceHoldingTheStoredIDStopsARefresh(t *testing.T) {
	stored := IDs{OpenLibrary: "OL1001W", ASIN: "B000000001"}
	for _, test := range []struct {
		failed []string
		source string
		down   bool
	}{
		{[]string{"openlibrary"}, "openlibrary", true},
		{[]string{"googlebooks"}, "", false},
		{[]string{"googlebooks", "audible"}, "audible", true},
		{nil, "", false},
	} {
		if source, down := failedSupplier(stored, test.failed); source != test.source || down != test.down {
			t.Errorf("failedSupplier(%v) = %q, %v; want %q, %v", test.failed, source, down, test.source, test.down)
		}
	}
}

func TestRefresh_WhileTheSourceThatSuppliedTheBookIsDownNothingIsStored(t *testing.T) {
	opened := openFollowLibrary(t)
	now := clock.NewFakeAtEpoch().Now()
	series := library.NewSeries(opened)
	stored, err := series.Upsert(t.Context(), now, library.SeriesWrite{
		Work: library.WorkIdentity{MediaType: "book", CanonicalTitle: "The Lantern Keeper", SortTitle: "lantern keeper"},
		IDs:  []library.ExternalIDWrite{{Provider: ProviderOpenLibrary, ExternalID: "OL1001W"}, {Provider: ProviderGoogleBooks, ExternalID: "gb1"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	service := Service{Format: Ebook, OpenLibrary: downOpenLibrary{&fakeOpenLibrary{}}, GoogleBooks: fakeGoogle{}, Wikidata: fakeWikidata{},
		Series: series, Reader: library.NewSeriesReader(opened), Clock: clock.NewFakeAtEpoch(),
		PriorityFor: func(int64) []string { return []string{"openlibrary", "googlebooks"} }}
	if _, err := service.Refresh(t.Context(), 7, stored.WorkID); !errors.Is(err, media.ErrSourceUnavailable) {
		t.Fatalf("Refresh error = %v, want ErrSourceUnavailable", err)
	}
}

// exchangedOpenLibrary knows the book only under the author as the title, as a name read the wrong way round asks.
type exchangedOpenLibrary struct {
	*fakeOpenLibrary
}

func (exchangedOpenLibrary) Search(_ context.Context, title, author string, _ int) ([]openlibrary.Doc, error) {
	if title == "Mara Quell" && author == "Invented Tale" {
		return nil, nil
	}
	if title == "Invented Tale" && author == "Mara Quell" {
		return []openlibrary.Doc{{Key: "/works/OL5W", Title: "Invented Tale", AuthorNames: []string{"Mara Quell"}}}, nil
	}
	return nil, nil
}

func TestFind_ANameReadTheWrongWayRoundIsSearchedOnceExchangedAndSaysSo(t *testing.T) {
	format := Ebook
	format.Sources = []string{settings.BookSourceOpenLibrary}
	resolver := Resolver{Service: Service{Format: format, OpenLibrary: exchangedOpenLibrary{&fakeOpenLibrary{}}}}
	got := resolver.find(context.Background(), 0, parsebook.Info{Author: "Invented Tale", Title: "Mara Quell"})
	if !got.ok || got.picked.Title != "Invented Tale" || got.reading != readingExchanged {
		t.Errorf("found %+v", got)
	}
	right := resolver.find(context.Background(), 0, parsebook.Info{Author: "Mara Quell", Title: "Invented Tale"})
	if !right.ok || right.reading != "" {
		t.Errorf("the name the right way round %+v", right)
	}
}

func TestConfidenceOf_ATitleOnlyTheFilesMetadataGaveIsNotPlacedByItselfButAnIdMatchIsEnough(t *testing.T) {
	resolver := Resolver{}
	pick := Candidate{IDs: IDs{ISBN: "9780306406157"}}
	unbacked := found{ok: true, picked: pick, confidence: model.FolderExactMatch, unbacked: true}
	if got := resolver.confidenceOf(unbacked, parsebook.Info{}, IDs{}); model.AcceptsFolderMatch(got, resolver.Threshold) {
		t.Errorf("an unbacked title scored %v", got)
	}
	if got := resolver.confidenceOf(unbacked, parsebook.Info{}, IDs{ISBN: "9780306406157"}); !model.AcceptsFolderMatch(got, resolver.Threshold) {
		t.Errorf("an unbacked title the file's own ISBN names scored %v", got)
	}
	unbacked.unbacked = false
	if got := resolver.confidenceOf(unbacked, parsebook.Info{}, IDs{}); got != model.FolderExactMatch {
		t.Errorf("a backed title scored %v", got)
	}
}

func TestConfidenceOf_ABookTheNameItselfSaysIsBackedWhateverTheTagCallsIt(t *testing.T) {
	resolver := Resolver{}
	info := layered(parsebook.Info{Author: "Mara Quell", Title: "Invented Tale"}, bookmeta.Meta{Title: "Quell Cycle, Book 2 - Invented Tale", Authors: []string{"Mara Quell"}})
	for _, want := range []struct {
		pick   Candidate
		backed bool
	}{
		{Candidate{Title: "Invented Tale", Author: "Mara Quell"}, true},
		{Candidate{Title: "Invented Tale (German Edition)", Author: "Mara Quell"}, true},
		{Candidate{Title: "Invented Tale", Author: "Somebody Else"}, false},
		{Candidate{Title: "Quell Cycle", Author: "Mara Quell"}, false},
	} {
		got := resolver.confidenceOf(found{ok: true, picked: want.pick, confidence: model.FolderExactMatch, unbacked: info.TitleUnbacked}, info, IDs{})
		if model.AcceptsFolderMatch(got, resolver.Threshold) != want.backed {
			t.Errorf("%+v scored %v, want placed %v", want.pick, got, want.backed)
		}
	}
}

// isbnWikidata knows one book by its ISBN only, as an item no Open Library work is recorded on.
type isbnWikidata struct {
	fakeWikidata
	asked []string
}

func (w *isbnWikidata) BookIDsByISBN(_ context.Context, isbn string) (wikidata.WorkIDs, bool, error) {
	w.asked = append(w.asked, isbn)
	return wikidata.WorkIDs{QID: "Q777"}, true, nil
}

func TestFetchFor_ABookWithoutAnOpenLibraryWorkTakesItsWikidataItemByISBN(t *testing.T) {
	bridge := &isbnWikidata{}
	service := Service{Format: Ebook, GoogleBooks: fakeGoogle{}, Wikidata: bridge}
	book, err := service.FetchFor(t.Context(), 0, IDs{ISBN: "9780000000002"}, Hint{})
	if err != nil {
		t.Fatal(err)
	}
	if book.IDs.Wikidata != "Q777" || !reflect.DeepEqual(bridge.asked, []string{"9780000000002"}) {
		t.Errorf("wikidata id = %q, asked = %v", book.IDs.Wikidata, bridge.asked)
	}
	known := &isbnWikidata{}
	service.Wikidata = known
	if book, err = service.FetchFor(t.Context(), 0, IDs{ISBN: "9780000000002", Wikidata: "Q1"}, Hint{}); err != nil || book.IDs.Wikidata != "Q1" || len(known.asked) != 0 {
		t.Errorf("an item already held is not asked again: %q, %v, %v", book.IDs.Wikidata, known.asked, err)
	}
}

// countingWikidata counts the facts it is asked for.
type countingWikidata struct {
	fakeWikidata
	asked int
}

func (w *countingWikidata) FactsOf(ctx context.Context, kind wikidata.FactKind, ids []string) (map[string]wikidata.WorkFacts, error) {
	w.asked++
	return w.fakeWikidata.FactsOf(ctx, kind, ids)
}

func TestFetchFor_AnAddSkipsWikidataAndTheEnrichingFetchAsksIt(t *testing.T) {
	bridge := &countingWikidata{}
	service := Service{Format: Ebook, OpenLibrary: &fakeOpenLibrary{}, GoogleBooks: fakeGoogle{}, Wikidata: bridge}
	added, err := service.FetchFor(media.WithFastAdd(t.Context()), 0, IDs{OpenLibrary: "OL1001W"}, Hint{})
	if err != nil || bridge.asked != 0 || added.IDs.Wikidata != "" || added.Overview == "Wikipedia's lead about the lantern keeper." {
		t.Errorf("add: asked %d, ids %+v, overview %q, %v", bridge.asked, added.IDs, added.Overview, err)
	}
	enriched, err := service.FetchFor(t.Context(), 0, IDs{OpenLibrary: "OL1001W"}, Hint{})
	if err != nil || bridge.asked != 1 || enriched.IDs.Wikidata != "Q500" || enriched.Overview != "Wikipedia's lead about the lantern keeper." {
		t.Errorf("enrich: asked %d, ids %+v, overview %q, %v", bridge.asked, enriched.IDs, enriched.Overview, err)
	}
}

// firstDownGoogle fails its first lookup by ISBN and answers by the volume id it is asked with later.
type firstDownGoogle struct {
	fakeGoogle
	asked *[]string
}

func (g firstDownGoogle) ByISBN(_ context.Context, isbn string) (googlebooks.Volume, error) {
	*g.asked = append(*g.asked, "isbn:"+isbn)
	return googlebooks.Volume{}, errors.New("timeout")
}

func (g firstDownGoogle) Volume(ctx context.Context, id string) (googlebooks.Volume, error) {
	*g.asked = append(*g.asked, "id:"+id)
	return g.fakeGoogle.Volume(ctx, id)
}

// A source asked again with an id the first round taught is no longer a failed one, and one that would be asked the very
// same question again is not.
func TestFetchFor_ASecondAnswerClearsTheFirstFailureAndNoQuestionIsRepeated(t *testing.T) {
	var asked []string
	service := Service{Format: Ebook, OpenLibrary: teachingOpenLibrary{&fakeOpenLibrary{}}, GoogleBooks: firstDownGoogle{asked: &asked}, Wikidata: fakeWikidata{},
		PriorityFor: func(int64) []string { return []string{"googlebooks", "openlibrary"} }}
	got, err := service.FetchFor(t.Context(), 7, IDs{OpenLibrary: "OL1001W", ISBN: "9780000000002"}, Hint{Title: "The Lantern Keeper", Author: "Mara Quell"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"isbn:9780000000002", "id:gb9"}; !slices.Equal(asked, want) || len(got.Failed) != 0 {
		t.Errorf("asked %v, failed %v; want %v and none", asked, got.Failed, want)
	}
	asked = nil
	service.OpenLibrary = &fakeOpenLibrary{}
	got, err = service.FetchFor(t.Context(), 7, IDs{OpenLibrary: "OL1001W", ISBN: "9780000000002"}, Hint{Title: "The Lantern Keeper", Author: "Mara Quell"})
	if err != nil || len(asked) > 2 || !slices.Equal(got.Failed, []string{"googlebooks"}) {
		t.Errorf("asked %v, failed %v, %v; want the failure kept", asked, got.Failed, err)
	}
}

// teachingOpenLibrary names the book's Google Books volume.
type teachingOpenLibrary struct{ *fakeOpenLibrary }

func (o teachingOpenLibrary) Doc(ctx context.Context, workID string) (openlibrary.Doc, error) {
	doc, err := o.fakeOpenLibrary.Doc(ctx, workID)
	doc.Google = []string{"gb9"}
	return doc, err
}

func TestFromOpenLibrary_AnAuthorsPhotoComesFromTheListTheNameIsIn(t *testing.T) {
	doc := openlibrary.Doc{Key: "/works/OL1W", Title: "A", AuthorNames: []string{"Mara Quell", "Ines Vale"}, AuthorKeys: []string{"OL1A", "OL2A"}}
	var work openlibrary.Work
	if err := json.Unmarshal([]byte(`{"key":"/works/OL1W","title":"A","authors":[{"author":{"key":"/authors/OL2A"}},{"author":{"key":"/authors/OL1A"}}]}`), &work); err != nil {
		t.Fatal(err)
	}
	got := FromOpenLibrary(work, doc)
	if len(got.Credits) != 2 || got.Credits[0].Image != openlibrary.AuthorPhotoURL("OL1A") || got.Credits[1].Image != openlibrary.AuthorPhotoURL("OL2A") {
		t.Errorf("credits = %+v, want each name with its own photo", got.Credits)
	}
	doc.AuthorKeys, doc.AuthorNames = nil, []string{"Mara Quell"}
	if got := FromOpenLibrary(work, doc); got.Credits[0].Image != "" {
		t.Errorf("photo %q of a list as long as another", got.Credits[0].Image)
	}
}
