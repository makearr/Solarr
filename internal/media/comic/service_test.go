package comic

import (
	"context"
	"log/slog"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/metadata/anilist"
	"github.com/makearr/Solarr/internal/metadata/comicvine"
	"github.com/makearr/Solarr/internal/metadata/mangadex"
	"github.com/makearr/Solarr/internal/metadata/metron"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/httpx"
	"github.com/makearr/Solarr/migrations"
)

type fakeComicVine struct {
	issues []comicvine.Issue
}

func (fakeComicVine) Configured() bool { return true }
func (fakeComicVine) SearchSeries(context.Context, string, int) ([]comicvine.Series, error) {
	return []comicvine.Series{{ID: 4050, Name: "Lantern Wardens", StartYear: 2019, Publisher: "Northlight", IssueCount: 3}}, nil
}
func (fakeComicVine) Series(context.Context, int) (comicvine.Series, error) {
	return comicvine.Series{ID: 4050, Name: "Lantern Wardens", StartYear: 2019, Publisher: "Northlight", IssueCount: 3, Description: "Wardens of the lantern road."}, nil
}
func (f fakeComicVine) Issues(context.Context, int, int) ([]comicvine.Issue, bool, error) {
	return f.issues, false, nil
}

type fakeMetron struct{}

func (fakeMetron) Configured() bool { return true }
func (fakeMetron) SearchSeries(context.Context, string, int) ([]metron.Series, error) {
	return []metron.Series{{ID: 77, Name: "Lantern Wardens", YearBegan: 2019, ComicVineID: 4050}}, nil
}
func (fakeMetron) Series(context.Context, int) (metron.Series, error) {
	return metron.Series{ID: 77, Name: "Lantern Wardens", YearBegan: 2019, Type: "Limited Series", Publisher: "Northlight", ComicVineID: 4050}, nil
}
func (fakeMetron) Issues(context.Context, int, int) ([]metron.Issue, bool, error) {
	return []metron.Issue{{ID: 900, Number: "2", Pages: 32, Rating: "Teen"}}, false, nil
}

var lanternIssues = []comicvine.Issue{
	{ID: 1, Number: "1", CoverDate: "2019-03-00", StoreDate: "2019-02-06"},
	{ID: 2, Number: "1.5", CoverDate: "2019-04-00"},
	{ID: 3, Number: "2", CoverDate: "2019-05-00"},
	{ID: 4, Number: "Annual 1", CoverDate: "2019-12-00"},
}

func comicStore(t *testing.T) *store.Store {
	t.Helper()
	directory := t.TempDir()
	opened, err := storetest.Open(t, clock.NewFakeAtEpoch(), store.Config{
		Name: "library", Path: filepath.Join(directory, "library.db"), Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	owner, err := migrations.Library()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(t.Context(), opened, directory, owner); err != nil {
		t.Fatal(err)
	}
	return opened
}

func comicService(t *testing.T, sources Sources) Service { return serviceOn(comicStore(t), sources) }

func serviceOn(opened *store.Store, sources Sources) Service {
	return Service{
		Sources: sources, Series: library.NewSeries(opened), Exclusions: library.NewExclusions(opened), Reader: library.NewSeriesReader(opened), Desired: library.NewDesired(opened),
		Clock: clock.NewFakeAtEpoch(), KindOf: func(int64) string { return KindComics }, ProfileFor: func(int64) int64 { return 1 },
		ProvidersOf: func(int64) []string { return []string{settings.ComicSourceComicVine, settings.ComicSourceMetron} },
	}
}

func TestAddingAComicsSeriesStoresItsIssuesWithComicVineNumberingAndMetronsPageCounts(t *testing.T) {
	service := comicService(t, Sources{ComicVine: fakeComicVine{issues: lanternIssues}, Metron: fakeMetron{}})
	result, err := service.Add(t.Context(), AddRequest{IDs: map[string]string{ProviderComicVine: "4050"}, CategoryID: 1, ProfileID: 1, Monitor: MonitorFirst})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Created || result.Series.IDs[ProviderMetron] != "77" || result.Series.Format != FormatSeries {
		t.Fatalf("add = %+v", result)
	}
	parts, err := service.Desired.AllParts(t.Context(), result.WorkID)
	if err != nil {
		t.Fatal(err)
	}
	type stored struct {
		Ref, Date string
		Monitored bool
	}
	var got []stored
	for _, part := range parts {
		got = append(got, stored{part.MediaRef, part.Date.String, part.Monitored != 0})
	}
	want := []stored{
		{"issue:1", "2019-02-06", true}, {"issue:1.5", "2019-04-01", false}, {"issue:2", "2019-05-01", false}, {"annual:Annual 1", "2019-12-01", false},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parts = %+v, want %+v", got, want)
	}
	if again, err := service.Add(t.Context(), AddRequest{IDs: map[string]string{ProviderMetron: "77"}, CategoryID: 1, ProfileID: 1}); err != nil || again.Created || again.WorkID != result.WorkID {
		t.Fatalf("second add = %+v, %v: the bridged id must name the held series", again, err)
	}
}

func TestARefreshAddsTheNewIssueMonitoredWhenTheSeriesIsAndKeepsTheOthers(t *testing.T) {
	cv := &fakeComicVine{issues: lanternIssues[:3]}
	service := comicService(t, Sources{ComicVine: cv})
	result, err := service.Add(t.Context(), AddRequest{IDs: map[string]string{ProviderComicVine: "4050"}, CategoryID: 1, ProfileID: 1, Monitor: MonitorNone})
	if err != nil {
		t.Fatal(err)
	}
	cv.issues = append(cv.issues[:3:3], comicvine.Issue{ID: 7, Number: "3", CoverDate: "2019-06-00"})
	service.ComicVine = cv
	if _, err := service.Refresh(t.Context(), 1, result.WorkID); err != nil {
		t.Fatal(err)
	}
	parts, _ := service.Desired.AllParts(t.Context(), result.WorkID)
	if len(parts) != 4 || parts[3].MediaRef != "issue:3" || parts[3].Monitored != 0 {
		t.Fatalf("parts after refresh = %+v: an unmonitored series' new issue stays unmonitored", parts)
	}
}

func TestAnAdultSeriesIsRefusedByAKindThatIsNotAdult(t *testing.T) {
	service := comicService(t, Sources{AniList: fakeAniList{adult: true}})
	service.KindOf = func(int64) string { return KindManga }
	service.ProvidersOf = func(int64) []string { return []string{settings.TVSourceAniList} }
	if _, err := service.Add(t.Context(), AddRequest{IDs: map[string]string{ProviderAniListManga: "5"}, CategoryID: 1, ProfileID: 1}); err == nil {
		t.Fatal("an adult series was added to a manga library")
	}
	found, err := service.Search(t.Context(), 1, "Moon", 10)
	if err != nil || len(found) != 0 {
		t.Fatalf("search = %+v, %v: an adult result must not be offered to a manga library", found, err)
	}
	service.KindOf = func(int64) string { return KindHentai }
	if found, _ = service.Search(t.Context(), 1, "Moon", 10); len(found) != 1 || found[0].Provider != ProviderAniListManga {
		t.Fatalf("hentai search = %+v", found)
	}
}

type fakeAniList struct{ adult, bare bool }

func (f fakeAniList) Manga(context.Context, int64) (anilist.Manga, error) {
	m := anilist.Manga{ID: 5, Volumes: map[bool]int{false: 3}[f.bare], IsAdult: f.adult, Format: "MANGA", Status: "FINISHED", CountryOfOrigin: "JP"}
	m.Title.English = "Moon Orchard"
	m.StartDate.Year = 2010
	return m, nil
}
func (f fakeAniList) SearchManga(ctx context.Context, _ string, _ int) ([]anilist.Manga, bool, error) {
	m, _ := f.Manga(ctx, 5)
	return []anilist.Manga{m}, false, nil
}

type fakeMangaDex struct {
	volumes []mangadex.Volume
	rating  string
}

func (fakeMangaDex) SearchManga(context.Context, string, int, []string) ([]mangadex.Manga, bool, error) {
	return []mangadex.Manga{{ID: "dex-1", Title: "Moon Orchard", Links: map[string]string{"al": "5"}}}, false, nil
}
func (f fakeMangaDex) Manga(context.Context, string) (mangadex.Manga, error) {
	return mangadex.Manga{ID: "dex-1", Title: "Moon Orchard", OriginalLanguage: "ja", ContentRating: firstNonEmpty(f.rating, "safe"), Links: map[string]string{"al": "5", "mal": "9"}}, nil
}
func (f fakeMangaDex) Aggregate(context.Context, string, string) ([]mangadex.Volume, error) {
	return f.volumes, nil
}

func TestAMangaTakesItsVolumesFromTheAggregateAndLeavesUnnumberedChaptersLoose(t *testing.T) {
	sources := Sources{AniList: fakeAniList{}, MangaDex: fakeMangaDex{volumes: []mangadex.Volume{
		{Number: "1", Chapters: []string{"1", "2"}}, {Number: "2", Chapters: []string{"3"}}, {Number: mangadex.UnnumberedVolume, Chapters: []string{"4"}},
	}}}
	service := comicService(t, sources)
	service.KindOf = func(int64) string { return KindManga }
	order := []string{settings.TVSourceAniList, settings.ComicSourceMangaDex}
	service.ProvidersOf = func(int64) []string { return order }
	series, err := service.Fetch(t.Context(), 1, map[string]string{ProviderAniListManga: "5"}, Hint{})
	if err != nil {
		t.Fatal(err)
	}
	var refs []string
	for _, part := range series.Parts {
		refs = append(refs, part.Ref())
	}
	// AniList says three volumes: the third is listed although the aggregate lacks it; the loose chapter sorts last.
	if want := []string{"volume:1", "volume:2", "volume:3", "chapter:4"}; !reflect.DeepEqual(refs, want) {
		t.Fatalf("parts = %v, want %v", refs, want)
	}
	if series.IDs[ProviderMangaDex] != "dex-1" || series.IDs[ProviderMAL] != "9" || series.OriginalLanguage != "ja" || series.Status != "ended" {
		t.Fatalf("series = %+v", series)
	}
	if got := series.Parts[0].Chapters; !reflect.DeepEqual(got, []string{"1", "2"}) {
		t.Fatalf("volume 1 chapters = %v", got)
	}

	service.MangaDex = nil
	series, err = service.Fetch(t.Context(), 1, map[string]string{ProviderAniListManga: "5"}, Hint{})
	if err != nil || len(series.Parts) != 3 || series.Parts[2].Ref() != "volume:3" {
		t.Fatalf("without an aggregate: %+v, %v", series.Parts, err)
	}
}

func TestSortKeyOrdersIssuesBeforeAnnualsAndDecimalsBetween(t *testing.T) {
	keys := []string{SortKey(PartIssue, "-1"), SortKey(PartIssue, "0"), SortKey(PartIssue, "1"), SortKey(PartIssue, "1.5"), SortKey(PartIssue, "1AU"), SortKey(PartIssue, "2"), SortKey(PartIssue, "10"), SortKey(PartAnnual, "1"), SortKey(PartChapter, "1")}
	for i := 1; i < len(keys); i++ {
		if keys[i-1] >= keys[i] {
			t.Fatalf("key %d (%s) does not sort before key %d (%s)", i-1, keys[i-1], i, keys[i])
		}
	}
}

func TestMonitorOptionsPickIssuesTheWayTheyAreNamed(t *testing.T) {
	now := time.Date(2020, 1, 10, 0, 0, 0, 0, time.UTC)
	parts := []Part{
		{Kind: PartIssue, Number: "1", Store: "2019-01-01"}, {Kind: PartIssue, Number: "2", Store: "2020-01-09"},
		{Kind: PartIssue, Number: "3", Store: "2020-02-01"}, {Kind: PartIssue, Number: "4"}, {Kind: PartChapter, Number: "9"},
	}
	for option, want := range map[MonitorOption]string{
		MonitorAll: "1234", MonitorFuture: "34", MonitorFirst: "1", MonitorLatest: "4", MonitorNone: "",
	} {
		wanted := Monitored(parts, option, now)
		got := ""
		for _, number := range []string{"1", "2", "3", "4"} {
			if wanted["issue:"+number] {
				got += number
			}
		}
		if got != want || wanted["chapter:9"] {
			t.Errorf("%s monitors %q (chapter %v), want %q and no chapter", option, got, wanted["chapter:9"], want)
		}
	}

}

func TestOnlyAPornographicMangaDexRatingMakesASeriesAdult(t *testing.T) {
	for rating, want := range map[string]bool{"safe": false, "suggestive": false, "erotica": false, "pornographic": true} {
		service := comicService(t, Sources{MangaDex: fakeMangaDex{rating: rating}})
		service.KindOf = func(int64) string { return KindManga }
		service.ProvidersOf = func(int64) []string { return []string{settings.ComicSourceMangaDex} }
		series, err := service.Fetch(t.Context(), 1, map[string]string{ProviderMangaDex: "dex-1"}, Hint{})
		if err != nil || series.Adult != want {
			t.Errorf("rating %s: adult = %v, %v, want %v", rating, series.Adult, err, want)
		}
	}
}

func TestASeriesNoProviderListsPartsOfIsStillInItsLibrary(t *testing.T) {
	service := comicService(t, Sources{AniList: fakeAniList{bare: true}})
	service.KindOf = func(int64) string { return KindManga }
	service.ProvidersOf = func(int64) []string { return []string{settings.TVSourceAniList} }
	result, err := service.Add(t.Context(), AddRequest{IDs: map[string]string{ProviderAniListManga: "5"}, CategoryID: 3, ProfileID: 1})
	if err != nil {
		t.Fatal(err)
	}
	items, err := service.Desired.AlbumItemsForWork(t.Context(), result.WorkID)
	if err != nil || len(items) != 1 || items[0].MediaRef != PartVolume || items[0].CategoryID != 3 {
		t.Fatalf("items = %+v, %v: the series must hold its volume item so a library lists it", items, err)
	}
}

func TestASeriesNoProviderListsPartsOfIsMonitoredUnlessTheChoiceWasNone(t *testing.T) {
	for option, want := range map[MonitorOption]int64{MonitorAll: 1, MonitorNone: 0} {
		service := comicService(t, Sources{AniList: fakeAniList{bare: true}})
		service.KindOf = func(int64) string { return KindManga }
		service.ProvidersOf = func(int64) []string { return []string{settings.TVSourceAniList} }
		result, err := service.Add(t.Context(), AddRequest{IDs: map[string]string{ProviderAniListManga: "5"}, CategoryID: 3, ProfileID: 1, Monitor: option})
		if err != nil {
			t.Fatal(err)
		}
		items, err := service.Desired.AlbumItemsForWork(t.Context(), result.WorkID)
		if err != nil || len(items) != 1 || items[0].Monitored != want {
			t.Errorf("%s: items = %+v, %v; want monitored %d", option, items, err, want)
		}
	}
}

func TestEnsurePartsMakesTheIssueAFileNamesAsALocalPartEvenPastAListedSeriesAndARefreshAdoptsIt(t *testing.T) {
	refs := func(service Service, workID int64) []string {
		parts, err := service.Desired.AllParts(t.Context(), workID)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, part := range parts {
			out = append(out, part.MediaRef)
		}
		return out
	}
	bare := comicService(t, Sources{AniList: fakeAniList{bare: true}})
	bare.KindOf = func(int64) string { return KindManga }
	bare.ProvidersOf = func(int64) []string { return []string{settings.TVSourceAniList} }
	added, err := bare.Add(t.Context(), AddRequest{IDs: map[string]string{ProviderAniListManga: "5"}, CategoryID: 3, ProfileID: 1})
	if err != nil {
		t.Fatal(err)
	}
	bare.EnsureParts(t.Context(), 3, added.WorkID, []library.PartKey{{MediaRef: "issue:1"}})
	if got := refs(bare, added.WorkID); !reflect.DeepEqual(got, []string{"issue:1"}) {
		t.Errorf("bare series parts = %v, want issue:1 made from the file", got)
	}

	opened := comicStore(t)
	listed := serviceOn(opened, Sources{ComicVine: fakeComicVine{issues: lanternIssues}, Metron: fakeMetron{}})
	held, err := listed.Add(t.Context(), AddRequest{IDs: map[string]string{ProviderComicVine: "4050"}, CategoryID: 1, ProfileID: 1})
	if err != nil {
		t.Fatal(err)
	}
	before := refs(listed, held.WorkID)
	listed.EnsureParts(t.Context(), 1, held.WorkID, []library.PartKey{{MediaRef: "issue:9999"}})
	after := refs(listed, held.WorkID)
	want := append(append([]string(nil), before...), "issue:9999")
	sort.Strings(want)
	sort.Strings(after)
	if !reflect.DeepEqual(after, want) {
		t.Fatalf("parts of a listed series = %v, want %v: the issue the file names is made", after, want)
	}
	local := func() int {
		var count int
		if err := opened.Read().QueryRowContext(t.Context(), "SELECT COUNT(*) FROM work_part_local").Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	if got := local(); got != 1 {
		t.Errorf("%d local parts, want the one made from the file", got)
	}
}

type countingComicVine struct {
	fakeComicVine
	searches *int
}

func (c countingComicVine) SearchSeries(ctx context.Context, q string, n int) ([]comicvine.Series, error) {
	*c.searches++
	return c.fakeComicVine.SearchSeries(ctx, q, n)
}

func TestResolver_ABatchSearchesATitleOnce(t *testing.T) {
	var searches int
	service := comicService(t, Sources{ComicVine: countingComicVine{searches: &searches}})
	service.ProvidersOf = func(int64) []string { return []string{settings.ComicSourceComicVine} }
	resolver := Resolver{Service: service, Searched: &SearchMemo{}}
	for range 3 {
		if _, err := resolver.search(t.Context(), 1, "Lantern Wardens"); err != nil {
			t.Fatal(err)
		}
	}
	if searches != 1 {
		t.Errorf("provider searched %d times for one title in one batch, want 1", searches)
	}
	resolver.Searched = nil
	_, _ = resolver.search(t.Context(), 1, "Lantern Wardens")
	if searches != 2 {
		t.Errorf("without a memo the search must reach the provider, got %d searches", searches)
	}
}

// comicVineRemovingTheWork removes the series while the providers are being asked, as a revert does under a running refresh.
type comicVineRemovingTheWork struct {
	fakeComicVine
	remove func()
}

func (c comicVineRemovingTheWork) Series(ctx context.Context, id int) (comicvine.Series, error) {
	c.remove()
	return c.fakeComicVine.Series(ctx, id)
}

func TestRefreshOfASeriesRemovedMeanwhileStoresNothing(t *testing.T) {
	opened := comicStore(t)
	service := serviceOn(opened, Sources{ComicVine: fakeComicVine{issues: lanternIssues[:3]}})
	added, err := service.Add(t.Context(), AddRequest{IDs: map[string]string{ProviderComicVine: "4050"}, CategoryID: 1, ProfileID: 1, Monitor: MonitorNone})
	if err != nil {
		t.Fatal(err)
	}
	service.ComicVine = comicVineRemovingTheWork{fakeComicVine{issues: lanternIssues[:3]}, func() {
		if _, err := opened.WriteDB().ExecContext(t.Context(), `DELETE FROM work WHERE id = ?`, added.WorkID); err != nil {
			t.Error(err)
		}
	}}
	if _, err := service.Refresh(t.Context(), 1, added.WorkID); err != nil {
		t.Fatalf("refresh of a removed series: %v, want it to end quietly", err)
	}
	var works int
	if err := opened.WriteDB().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM work`).Scan(&works); err != nil || works != 0 {
		t.Errorf("works after the refresh = %d (%v), want 0", works, err)
	}
}

// pausedComicVine refuses every search until its time.
type pausedComicVine struct {
	countingComicVine
	until time.Time
}

func (c pausedComicVine) SearchSeries(context.Context, string, int) ([]comicvine.Series, error) {
	*c.searches++
	return nil, &httpx.PausedError{Provider: "catalogue", Until: c.until}
}

func TestResolver_ASilentSourceIsAskedOnceUntilItsPauseEnds(t *testing.T) {
	var searches int
	fake := clock.NewFakeAtEpoch()
	until := fake.Now().Add(time.Hour)
	service := comicService(t, Sources{ComicVine: pausedComicVine{countingComicVine: countingComicVine{searches: &searches}, until: until}})
	service.ProvidersOf = func(int64) []string { return []string{settings.ComicSourceComicVine} }
	resolver := Resolver{Service: service, Searched: &SearchMemo{Clock: fake}}
	ask := func(want int) {
		t.Helper()
		ctx, silences := httpx.Listen(t.Context())
		_, err := resolver.search(ctx, 1, "Lantern Wardens")
		silence, silent := silences.Longest()
		if err == nil || searches != want || want == 1 && (!silent || silence != httpx.Silence{Source: "catalogue", Until: until}) {
			t.Fatalf("searches = %d, silence %+v %v, err %v", searches, silence, silent, err)
		}
	}
	ask(1)
	fake.Advance(30 * time.Minute)
	ask(1)
	fake.Advance(time.Hour)
	ask(2)
}

func TestPick_AnIssuesYearIsNotTheSeriesStart(t *testing.T) {
	run := func(id, title string, year, end, entries int) Candidate {
		return Candidate{Provider: "gcd", ID: id, Title: title, Year: year, End: end, Entries: entries, Language: "en", IDs: map[string]string{"gcd": id}}
	}
	long := run("1", "The Lantern Warden", 1963, 1998, 967)
	found := []Candidate{
		run("2", "The Lantern Warden", 1979, 1979, 1), run("3", "The Lantern Warden", 1977, 1981, 32),
		long, run("4", "The Lantern Warden", 1999, 2014, 881),
	}
	for name, tc := range map[string]struct {
		number, year int
		want         string
	}{
		"an issue of the long run":      {190, 1979, "1"},
		"a number no run had by then":   {900, 1979, ""},
		"a first issue of a named year": {1, 1979, "2"},
	} {
		got, confidence, ok := pick(found, Evidence{Series: "Lantern Warden", Year: tc.year, Numbers: []int{tc.number}}, nil)
		if tc.want == "" && ok && confidence >= 0.90 || tc.want != "" && (!ok || got.ID != tc.want || confidence < 0.90) {
			t.Errorf("%s: picked %q at %.2f (%v), want %q", name, got.ID, confidence, ok, tc.want)
		}
		if name == "an issue of the long run" {
			ranked := fitted(found, Evidence{Series: "Lantern Warden", Year: tc.year, Numbers: []int{tc.number}}, nil)
			if ranked[0].ExternalID.ExternalID != tc.want {
				t.Errorf("%s: offered %q first, want %q", name, ranked[0].ExternalID.ExternalID, tc.want)
			}
		}
	}
}

func TestPick_ASeriesBegunAfterTheFileCannotHoldIt(t *testing.T) {
	run := func(id string, year int) Candidate {
		return Candidate{Provider: "gcd", ID: id, Title: "Absolute Warden", Year: year, Language: "en", IDs: map[string]string{"gcd": id}}
	}
	found := []Candidate{run("2", 2025), run("3", 2025), run("1", 2024)}
	got, confidence, ok := pick(found, Evidence{Series: "Absolute Warden", Year: 2024, Numbers: []int{1}}, nil)
	if !ok || got.ID != "1" || confidence < 0.90 {
		t.Errorf("picked %q at %.2f (%v), want the run of the file's year, sure", got.ID, confidence, ok)
	}
	if ranked := fitted(found, Evidence{Series: "Absolute Warden", Year: 2024}, nil); ranked[0].ExternalID.ExternalID != "1" || ranked[0].Confidence <= ranked[1].Confidence {
		t.Errorf("ranked %+v, want the 2024 run ahead", ranked)
	}
}

func TestNameSplit_TwoSeriesInOneFolder(t *testing.T) {
	grouped, split := works.NameGrouper(sizedFS{}, "/in", works.NameSplit{Read: nameReading})([]string{
		"both/Lantern Warden (2024) Volume 01 Issue 001.cbr", "both/Lantern Warden (2024) Volume 01 Issue 002.cbr",
		"both/Paper Harbour (2016) Volume 04 Issue 031.cbr",
	})
	if !split || len(grouped.Groups) != 2 || len(grouped.Groups[0]) != 2 {
		t.Fatalf("grouped %+v %v, want two series", grouped, split)
	}
	if _, split := works.NameGrouper(sizedFS{}, "/in", works.NameSplit{Read: nameReading})([]string{
		"one/The Lantern Warden 190 1979.cbz", "one/Lantern Warden 191 1980.cbz", "one/Lantern Warden Annual 001.cbz", "one/002.cbz",
	}); split {
		t.Error("one series over several years was split")
	}
}

type sizedFS struct{ fsx.FS }

func (sizedFS) Stat(string) (fsx.FileInfo, error) { return fsx.FileInfo{Size: 1000}, nil }

// A hand commit of a folder of two series places only the named work's files.
func TestPlacing_OfOneSeries(t *testing.T) {
	identity := library.NewIdentity(comicStore(t))
	added, err := identity.ResolveWorksDetailed(t.Context(), time.Unix(1, 0), []library.WorkLink{{
		Provider: "test", ExternalID: "1",
		Work: library.WorkIdentity{MediaType: MediaType, CanonicalTitle: "The Paper Harbour", SortTitle: "Paper Harbour"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	p := placing{config: ImporterConfig{ImportDeps: works.ImportDeps{Identity: identity}}}
	files := []inspect.File{
		{RelPath: "x/Lantern Warden 001.cbz"}, {RelPath: "x/Paper Harbour 031.cbz"}, {RelPath: "x/002.cbz"},
	}
	var got []string
	for _, file := range p.ofOneSeries(t.Context(), files, added[0].WorkID) {
		got = append(got, file.RelPath)
	}
	if want := []string{"x/Paper Harbour 031.cbz", "x/002.cbz"}; !slices.Equal(got, want) {
		t.Errorf("placed %q, want %q", got, want)
	}
}

func TestPick_ALowNumberYearsOnIsNotTheOldRun(t *testing.T) {
	long := Candidate{Provider: "gcd", ID: "1", Title: "Lantern Warden", Year: 1963, End: 1998, Entries: 967, Language: "en", IDs: map[string]string{"gcd": "1"}}
	if got, confidence, ok := pick([]Candidate{long}, Evidence{Series: "Lantern Warden", Year: 1979, Numbers: []int{2}}, nil); ok && confidence >= 0.90 {
		t.Errorf("picked %q at %.2f for a second issue sixteen years on", got.ID, confidence)
	}
}
