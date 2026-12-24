package importlist_test

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/anilist"
	"github.com/makearr/Solarr/internal/metadata/listenbrainz"
	"github.com/makearr/Solarr/internal/metadata/mdblist"
	"github.com/makearr/Solarr/internal/metadata/openlibrary"
	"github.com/makearr/Solarr/internal/metadata/stashbox"
	"github.com/makearr/Solarr/internal/metadata/tmdb"
	"github.com/makearr/Solarr/internal/platform/config"
	"github.com/makearr/Solarr/internal/service/importlist"
)

type seasonCall struct {
	Season     string
	Year, Page int
}

type fakeAniList struct {
	pages   [][]anilist.Media
	listed  []anilist.ListedMedia
	err     error
	seasons []seasonCall
}

func (f *fakeAniList) Season(_ context.Context, season string, year, page int) ([]anilist.Media, bool, error) {
	f.seasons = append(f.seasons, seasonCall{season, year, page})
	if f.err != nil || page > len(f.pages) {
		return nil, false, f.err
	}
	return f.pages[page-1], true, nil
}

func (f *fakeAniList) UserList(context.Context, string) ([]anilist.ListedMedia, error) {
	return f.listed, f.err
}

type fakeTMDB struct {
	pages     []tmdb.ListPage
	err       error
	requested []string
}

func (f *fakeTMDB) page(path string, page int) (tmdb.ListPage, error) {
	f.requested = append(f.requested, path)
	if f.err != nil {
		return tmdb.ListPage{}, f.err
	}
	return f.pages[page-1], nil
}

func (f *fakeTMDB) List(_ context.Context, id string, page int) (tmdb.ListPage, error) {
	return f.page("list/"+id, page)
}

func fall2026() importlist.Season { return importlist.Season{Name: anilist.SeasonFall, Year: 2026} }

func animeEntry(id, mal int64, english, romaji, format string) anilist.Media {
	var entry anilist.Media
	entry.ID, entry.IDMal, entry.Format, entry.SeasonYear = id, mal, format, 2027
	entry.Title.English, entry.Title.Romaji = english, romaji
	return entry
}

func entries(t *testing.T, catalogue importlist.Catalogue, listType media.ListType, options importlist.Options) []media.ListEntry {
	t.Helper()
	kind, ok := catalogue.Kind(listType)
	if !ok {
		t.Fatalf("no kind %s", listType)
	}
	found, err := kind.Source.Entries(t.Context(), options)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestTheNextSeasonIsReadPageByPageWithinTheBound(t *testing.T) {
	page := []anilist.Media{animeEntry(41, 9, "", "Rei Example", "TV")}
	client := &fakeAniList{pages: [][]anilist.Media{page, page, page, page, page}}
	catalogue := importlist.NewCatalogue(client, &fakeTMDB{}, fall2026)
	found := entries(t, catalogue, media.ListAniListSeason, importlist.Options{"season": "next"})
	want := []seasonCall{{"WINTER", 2027, 1}, {"WINTER", 2027, 2}, {"WINTER", 2027, 3}}
	if !reflect.DeepEqual(client.seasons, want) || len(found) != 3 {
		t.Errorf("asked %+v, found %d; want the following winter, three pages at most", client.seasons, len(found))
	}
	wantEntry := media.ListEntry{Title: "Rei Example", Year: 2027, Form: "TV", AltTitles: []string{"Rei Example"},
		IDs: []media.ProviderID{{Provider: "anilist", ExternalID: "41"}, {Provider: "mal", ExternalID: "9"}}}
	if !reflect.DeepEqual(found[0], wantEntry) {
		t.Errorf("entry = %+v, want %+v", found[0], wantEntry)
	}
}

func TestANamedSeasonTakesItsYear(t *testing.T) {
	client := &fakeAniList{}
	catalogue := importlist.NewCatalogue(client, &fakeTMDB{}, fall2026)
	entries(t, catalogue, media.ListAniListSeason, importlist.Options{"season": "SPRING", "year": "2019"})
	if want := []seasonCall{{"SPRING", 2019, 1}}; !reflect.DeepEqual(client.seasons, want) {
		t.Errorf("asked %+v, want %+v", client.seasons, want)
	}
}

func TestSeasonOfFollowsAniListsQuarters(t *testing.T) {
	cases := map[time.Month]importlist.Season{
		time.January: {Name: "WINTER", Year: 2026}, time.April: {Name: "SPRING", Year: 2026},
		time.September: {Name: "SUMMER", Year: 2026}, time.December: {Name: "FALL", Year: 2026},
	}
	for month, want := range cases {
		if got := importlist.SeasonOf(time.Date(2026, month, 15, 0, 0, 0, 0, time.UTC)); got != want {
			t.Errorf("%s: %+v, want %+v", month, got, want)
		}
	}
}

func TestAUserListKeepsTheChosenStatuses(t *testing.T) {
	client := &fakeAniList{listed: []anilist.ListedMedia{
		{Status: "COMPLETED", Media: animeEntry(1, 0, "Done", "", "TV")},
		{Status: "PLANNING", Media: animeEntry(2, 0, "Planned", "", "TV")},
		{Status: "CURRENT", Media: animeEntry(3, 0, "Watching", "", "TV")},
	}}
	catalogue := importlist.NewCatalogue(client, &fakeTMDB{}, fall2026)
	titles := func(found []media.ListEntry) []string {
		var out []string
		for _, entry := range found {
			out = append(out, entry.Title)
		}
		return out
	}
	if got := titles(entries(t, catalogue, media.ListAniListUser, importlist.Options{"username": "x"})); !reflect.DeepEqual(got, []string{"Planned", "Watching"}) {
		t.Errorf("default statuses kept %q", got)
	}
	if got := titles(entries(t, catalogue, media.ListAniListUser, importlist.Options{"username": "x", "statuses": "COMPLETED"})); !reflect.DeepEqual(got, []string{"Done"}) {
		t.Errorf("completed kept %q", got)
	}
	client.err = anilist.ErrUnknownUser
	kind, _ := catalogue.Kind(media.ListAniListUser)
	if _, err := kind.Source.Entries(t.Context(), importlist.Options{"username": "x"}); !errors.Is(err, importlist.ErrListNotFound) {
		t.Errorf("unknown user: err = %v", err)
	}
}

func TestATMDBListIsReadToItsLastPageWithItsFilmsMarked(t *testing.T) {
	client := &fakeTMDB{pages: []tmdb.ListPage{
		{TotalPages: 2, Items: []tmdb.ListItem{{ID: 1399, MediaType: "tv", Name: "Example Show", FirstAirDate: "2011-04-17", PosterPath: "/p.jpg"}}},
		{TotalPages: 2, Items: []tmdb.ListItem{{ID: 550, MediaType: "movie", Title: "Example Film", ReleaseDate: "1999-10-15"}}},
	}}
	catalogue := importlist.NewCatalogue(&fakeAniList{}, client, fall2026)
	found := entries(t, catalogue, media.ListTMDBList, importlist.Options{"list": "https://www.themoviedb.org/list/8-my-shows"})
	want := []media.ListEntry{
		{Title: "Example Show", Year: 2011, Form: "tv", IDs: []media.ProviderID{{Provider: "tmdb", ExternalID: "1399"}}, PosterURL: tmdb.ImageURL("/p.jpg")},
		{Title: "Example Film", Year: 1999, Form: "movie", IDs: []media.ProviderID{{Provider: "tmdb", ExternalID: "550"}}},
	}
	if !reflect.DeepEqual(found, want) || !reflect.DeepEqual(client.requested, []string{"list/8", "list/8"}) {
		t.Errorf("found %+v, requested %q", found, client.requested)
	}
}

func TestTMDBListIDReadsTheNumberNeverAnotherSite(t *testing.T) {
	cases := map[string]string{
		"8": "8", "\t8\n": "8", "https://www.themoviedb.org/list/8": "8", "https://www.themoviedb.org/list/8-shows?page=2": "8",
		"http://themoviedb.org/list/12/": "12", "https://evil.example/list/8": "", "https://www.themoviedb.org.evil/list/8": "",
		"-3": "", "list": "",
	}
	for value, want := range cases {
		got, ok := importlist.TMDBListID(value)
		if got != want || ok != (want != "") {
			t.Errorf("%q: %q, %v; want %q", value, got, ok, want)
		}
	}
}

func TestValidateChecksTheTypeAndItsSettings(t *testing.T) {
	catalogue := importlist.NewCatalogue(&fakeAniList{}, &fakeTMDB{}, fall2026)
	tvTypes := []media.ListType{media.ListAniListUser, media.ListTMDBList, media.ListAniListSeason}
	cases := []struct {
		name     string
		listType media.ListType
		options  importlist.Options
		want     config.Problems
	}{
		{"fine", media.ListAniListUser, importlist.Options{"username": "x", "statuses": "CURRENT,COMPLETED"}, nil},
		{"not taken by the library", media.ListStashFavourites, nil,
			config.Problems{{Path: "type", Value: "stashbox_favourites", Expectation: "a list type this library takes"}}},
		{"missing and unknown settings", media.ListAniListUser, importlist.Options{"statuses": "WATCHED", "colour": "red"}, config.Problems{
			{Path: "options.colour", Expectation: "a setting of AniList user list"},
			{Path: "options.statuses", Value: "WATCHED", Expectation: "one of the choices offered"},
			{Path: "options.username", Expectation: "not empty"},
		}},
		{"spaces between statuses", media.ListAniListUser, importlist.Options{"username": "x", "statuses": "CURRENT, COMPLETED"}, nil},
		{"two seasons and half a year", media.ListAniListSeason, importlist.Options{"season": "current,next", "year": "2024abc"}, config.Problems{
			{Path: "options.season", Value: "current,next", Expectation: "one of the choices offered"},
			{Path: "options.year", Value: "2024abc", Expectation: "a year"},
		}},
		{"a link to another site", media.ListTMDBList, importlist.Options{"list": "https://evil.example/list/8"}, config.Problems{
			{Path: "options.list", Value: "https://evil.example/list/8", Expectation: "a TMDB list number or its themoviedb.org link"},
		}},
	}
	for _, c := range cases {
		if got := catalogue.Validate(tvTypes, c.listType, c.options); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: problems = %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestOptionsEncodeAlikeForEqualSettings(t *testing.T) {
	a := importlist.EncodeOptions(importlist.Options{"username": " x ", "statuses": "", "season": "next"})
	b := importlist.EncodeOptions(importlist.Options{"season": "next", "username": "x"})
	if a != b || a != `{"season":"next","username":"x"}` {
		t.Errorf("encoded %q and %q", a, b)
	}
	decoded, err := importlist.DecodeOptions(a)
	if err != nil || !reflect.DeepEqual(decoded, importlist.Options{"season": "next", "username": "x"}) {
		t.Errorf("decoded %+v, err = %v", decoded, err)
	}
	if empty, err := importlist.DecodeOptions(""); err != nil || len(empty) != 0 {
		t.Errorf("empty decoded %+v, err = %v", empty, err)
	}
}

type fakeStash struct {
	scenes     []stashbox.Scene
	configured bool
	asked      []string
}

func (f *fakeStash) Configured() bool { return f.configured }

func (f *fakeStash) FavouriteScenes(_ context.Context, favourite string, page, perPage int) ([]stashbox.Scene, error) {
	f.asked = append(f.asked, favourite+":"+strconv.Itoa(page))
	start := (page - 1) * perPage
	if start >= len(f.scenes) {
		return nil, nil
	}
	return f.scenes[start:min(start+perPage, len(f.scenes))], nil
}

func TestStashFavouritesReadsTheNewestScenesOfTheFavouriteKindAndStopsAtTheCount(t *testing.T) {
	scenes := make([]stashbox.Scene, 120)
	for i := range scenes {
		scenes[i] = stashbox.Scene{ID: "s" + strconv.Itoa(i), Title: "Scene " + strconv.Itoa(i), ReleaseDate: "2026-01-02"}
	}
	server := &fakeStash{scenes: scenes, configured: true}
	catalogue := importlist.NewCatalogue(&fakeAniList{}, &fakeTMDB{}, fall2026).WithStash(map[string]importlist.StashServer{"stashdb": server})
	kind, _ := catalogue.Kind(media.ListStashFavourites)
	entries, err := kind.Source.Entries(t.Context(), importlist.Options{"favourites": "STUDIO", "newest": "100"})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 100 || entries[0].Key() != (media.ProviderID{Provider: "stashdb", ExternalID: "s0"}) || entries[0].Year != 2026 || entries[0].Form != "scene" {
		t.Errorf("entries = %d, first = %+v", len(entries), entries[0])
	}
	if want := []string{"STUDIO:1", "STUDIO:2"}; !reflect.DeepEqual(server.asked, want) {
		t.Errorf("asked %v, want %v", server.asked, want)
	}
}

func TestStashFavouritesWithoutAKeyIsAnErrorNotAnEmptyList(t *testing.T) {
	catalogue := importlist.NewCatalogue(&fakeAniList{}, &fakeTMDB{}, fall2026).WithStash(map[string]importlist.StashServer{"stashdb": &fakeStash{}})
	kind, _ := catalogue.Kind(media.ListStashFavourites)
	_, err := kind.Source.Entries(t.Context(), importlist.Options{})
	if !errors.Is(err, importlist.ErrNeedsStashKey) || importlist.FailureOf(err) != importlist.FailureNeedsKey {
		t.Errorf("err = %v (%s), want ErrNeedsStashKey recorded as a missing key", err, importlist.FailureOf(err))
	}
}

type fakeMDBList struct {
	pages [][]mdblist.ListItem
	films []mdblist.ListItem
	err   error
	asked []int
}

func (f *fakeMDBList) ListItems(_ context.Context, _ string, offset, _ int) (mdblist.ListPage, error) {
	f.asked = append(f.asked, offset)
	if f.err != nil {
		return mdblist.ListPage{}, f.err
	}
	index := offset / 100
	page := mdblist.ListPage{Shows: f.pages[index], Movies: f.films}
	page.Pagination.HasMore = index+1 < len(f.pages)
	return page, nil
}

func TestMDBListRef(t *testing.T) {
	for in, want := range map[string]string{
		"2194": "2194", "someone/shows": "someone/shows", "https://mdblist.com/lists/someone/shows/": "someone/shows",
		"https://mdblist.com/lists/someone/shows?sort=x": "someone/shows",
	} {
		if got, ok := importlist.MDBListRef(in); !ok || got != want {
			t.Errorf("MDBListRef(%q) = %q, %v, want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "nonsense", "https://example.com/lists/a/b", "a/b/c"} {
		if got, ok := importlist.MDBListRef(in); ok {
			t.Errorf("MDBListRef(%q) = %q, want a refusal", in, got)
		}
	}
}

func TestMDBListReadsEveryPageAndNamesShowsByTheIDsATVLibraryAddsBy(t *testing.T) {
	client := &fakeMDBList{pages: [][]mdblist.ListItem{
		{{Title: "One", Year: 2020, IDs: mdblist.ListIDs{MDBList: "a", TMDB: 5, TVDB: 9}}},
		{{Title: "Two", IDs: mdblist.ListIDs{MDBList: "b", TMDB: 6}}},
	}}
	got, err := importlist.MDBList{Client: client}.Entries(t.Context(), importlist.Options{"mdblist": "someone/shows"})
	if err != nil {
		t.Fatal(err)
	}
	want := []media.ListEntry{
		{Title: "One", Year: 2020, Form: "tv", IDs: []media.ProviderID{{Provider: "mdblist", ExternalID: "a"}, {Provider: "tvdb", ExternalID: "9"}, {Provider: "tmdb", ExternalID: "5"}}},
		{Title: "Two", Form: "tv", IDs: []media.ProviderID{{Provider: "mdblist", ExternalID: "b"}, {Provider: "tmdb", ExternalID: "6"}}},
	}
	if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(client.asked, []int{0, 100}) {
		t.Errorf("entries = %+v asked %v, want %+v asked [0 100]", got, client.asked, want)
	}
	_, err = importlist.MDBList{Client: &fakeMDBList{err: mdblist.ErrNoKey}}.Entries(t.Context(), importlist.Options{"mdblist": "7"})
	if !errors.Is(err, importlist.ErrNeedsMDBListKey) {
		t.Errorf("without a key = %v, want ErrNeedsMDBListKey", err)
	}
	_, err = importlist.MDBList{Client: &fakeMDBList{err: mdblist.ErrNotFound}}.Entries(t.Context(), importlist.Options{"mdblist": "7"})
	if !errors.Is(err, importlist.ErrListNotFound) {
		t.Errorf("a missing list = %v, want ErrListNotFound", err)
	}
}

func TestMDBListNamesFilmsByTheirTMDBID(t *testing.T) {
	client := &fakeMDBList{pages: [][]mdblist.ListItem{nil}, films: []mdblist.ListItem{{Title: "Film", Year: 1999, IDs: mdblist.ListIDs{MDBList: "f", TMDB: 7, TVDB: 8}}}}
	got, err := importlist.MDBList{Client: client}.Entries(t.Context(), importlist.Options{"mdblist": "someone/films"})
	if err != nil {
		t.Fatal(err)
	}
	want := []media.ListEntry{{Title: "Film", Year: 1999, Form: "movie", IDs: []media.ProviderID{{Provider: "mdblist", ExternalID: "f"}, {Provider: "tmdb", ExternalID: "7"}}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("entries = %+v, want %+v", got, want)
	}
}

type fakeListenBrainz struct {
	rows []listenbrainz.ChartReleaseGroup
	err  error
	user string
	span string
}

func (f *fakeListenBrainz) UserReleaseGroups(_ context.Context, user, period string, _, _ int) ([]listenbrainz.ChartReleaseGroup, error) {
	f.user, f.span = user, period
	return f.rows, f.err
}

func TestListenBrainzTopNamesAlbumsByTheirReleaseGroupAndDefaultsToAllTime(t *testing.T) {
	client := &fakeListenBrainz{rows: []listenbrainz.ChartReleaseGroup{{MBID: "rg-1", Title: "One"}, {Title: "No id"}}}
	got, err := importlist.ListenBrainzTop{Client: client}.Entries(t.Context(), importlist.Options{"user": " zela "})
	if err != nil {
		t.Fatal(err)
	}
	want := []media.ListEntry{{Title: "One", Form: "release-group", IDs: []media.ProviderID{{Provider: "musicbrainz:release-group", ExternalID: "rg-1"}}}}
	if !reflect.DeepEqual(got, want) || client.user != "zela" || client.span != "all_time" {
		t.Errorf("entries = %+v for %q over %q, want %+v for zela over all_time", got, client.user, client.span, want)
	}
	_, err = importlist.ListenBrainzTop{Client: &fakeListenBrainz{err: listenbrainz.ErrNotFound}}.Entries(t.Context(), importlist.Options{"user": "nobody"})
	if !errors.Is(err, importlist.ErrListNotFound) {
		t.Errorf("an unknown user = %v, want ErrListNotFound", err)
	}
}

type fakeOpenLibrary struct {
	seeds []openlibrary.Seed
	path  string
}

func (f *fakeOpenLibrary) ListSeeds(_ context.Context, path string, _ int) ([]openlibrary.Seed, error) {
	f.path = path
	return f.seeds, nil
}

func TestOpenLibraryListReadsTheWorksOfAListByItsLink(t *testing.T) {
	client := &fakeOpenLibrary{seeds: []openlibrary.Seed{{URL: "/works/OL1W", Title: "Book"}, {URL: "/authors/OL2A", Title: "Author"}, {URL: "/books/OL3M", Title: "Edition"}}}
	got, err := importlist.OpenLibraryList{Client: client}.Entries(t.Context(), importlist.Options{"openlibrary": "https://openlibrary.org/people/zela_m/lists/OL55L/"})
	if err != nil {
		t.Fatal(err)
	}
	want := []media.ListEntry{{Title: "Book", Form: "work", IDs: []media.ProviderID{{Provider: "openlibrary", ExternalID: "OL1W"}}}}
	if !reflect.DeepEqual(got, want) || client.path != "/people/zela_m/lists/OL55L" {
		t.Errorf("entries = %+v from %q, want %+v from the list path", got, client.path, want)
	}
	for _, link := range []string{"", "https://example.com/people/a/lists/OL1L", "https://openlibrary.org/works/OL1W"} {
		if _, ok := importlist.OpenLibraryListPath(link); ok {
			t.Errorf("OpenLibraryListPath(%q) accepted", link)
		}
	}
}

// Items MDBList gives no id of its own are still items of their own.
func TestMDBListItemsWithoutItsIDAreKnownByTheNext(t *testing.T) {
	client := &fakeMDBList{pages: [][]mdblist.ListItem{{{Title: "One", IDs: mdblist.ListIDs{TVDB: 9}}, {Title: "Two", IDs: mdblist.ListIDs{TVDB: 10}}}}}
	entries, err := importlist.MDBList{Client: client}.Entries(t.Context(), importlist.Options{"mdblist": "42"})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Key() != (media.ProviderID{Provider: "tvdb", ExternalID: "9"}) || entries[1].Key().ExternalID != "10" {
		t.Errorf("entries = %+v", entries)
	}
}
