package settings_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
)

func TestDiscoverIsOffWithDefaultsUntilSaved(t *testing.T) {
	cache, _ := newCache(t)
	movies, _ := cache.CreateCategory(t.Context(), "movie", "Movies", 10)
	if got := cache.Snapshot().DiscoverGlobal(); !reflect.DeepEqual(got, settings.DiscoverGlobal{ClassicAgeYears: 25, MinRating: 7, MinVotes: 1000, AutoAddPerDay: 5, AutoAddSearch: true}) {
		t.Errorf("global = %+v", got)
	}
	got, err := cache.LibraryDiscover(t.Context(), movies.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := settings.LibraryDiscover{
		CategoryID: movies.ID, Name: "Movies", MediaType: "movie", TotalAmount: 60, ClassicAgeYears: 25, MinRating: 7, MinVotes: 1000, AutoAddPerDay: 5, AutoAddSearch: true,
		Types: []settings.DiscoverTypeSetting{
			{Type: "highest_rated", Enabled: true, Amount: 20}, {Type: "trending", Enabled: true, Amount: 20}, {Type: "upcoming", Enabled: true, Amount: 20},
			{Type: "classics", Enabled: true, Amount: 20}, {Type: "collections", Enabled: true, Amount: 20},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("library = %+v\nwant %+v", got, want)
	}
}

func TestDiscoverRoundTripsAndFollowsTheCategoryOnDelete(t *testing.T) {
	cache, cl := newCache(t)
	series, _ := cache.CreateCategory(t.Context(), "tv", "Series", 10)
	global := settings.DiscoverGlobal{ClassicAgeYears: 25, MinRating: 7, MinVotes: 1000, AutoAddPerDay: 5, Enabled: true, ExcludeGenres: []string{"Reality", "Reality", " "}, ExcludeNetworks: []string{"Example Network"}}
	if err := cache.SetDiscoverGlobal(t.Context(), cl, global); err != nil {
		t.Fatal(err)
	}
	if got, want := cache.Snapshot().DiscoverGlobal(), (settings.DiscoverGlobal{ClassicAgeYears: 25, MinRating: 7, MinVotes: 1000, AutoAddPerDay: 5, Enabled: true, ExcludeGenres: []string{"Reality"}, ExcludeNetworks: []string{"Example Network"}}); !reflect.DeepEqual(got, want) {
		t.Errorf("global = %+v, want %+v", got, want)
	}
	want := settings.LibraryDiscover{
		CategoryID: series.ID, Name: "Series", MediaType: "tv", Enabled: true, TotalAmount: 40, ClassicAgeYears: 30, MinRating: 7.5, MinVotes: 500, AutoAddPerDay: 2, AutoAdd: true, AutoAddSearch: true,
		OriginalLanguages: []string{"en", "ja"}, LanguagesSet: true, ExcludeGenres: []string{"Talk"}, ExcludeNetworks: []string{"Example Cable"}, DisabledKinds: []string{"performer"},
		Types: []settings.DiscoverTypeSetting{
			{Type: "highest_rated", Enabled: true, Amount: 30}, {Type: "trending", Enabled: false, Amount: 20}, {Type: "upcoming", Enabled: true, Amount: 20},
			{Type: "classics", Enabled: true, Amount: 20}, {Type: "collections", Enabled: true, Amount: 20},
		},
	}
	if err := cache.SetLibraryDiscover(t.Context(), want); err != nil {
		t.Fatal(err)
	}
	got, err := cache.LibraryDiscover(t.Context(), series.ID)
	// Classic age and the auto-add gates are the instance-wide ones, whatever the library row holds.
	want.ClassicAgeYears, want.MinRating, want.MinVotes, want.AutoAddPerDay, want.AutoAddSearch = 25, 7, 1000, 5, false
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("library = %+v, %v\nwant %+v", got, err, want)
	}
	if err := cache.DeleteCategory(t.Context(), series.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := cache.LibraryDiscover(t.Context(), series.ID); !errors.Is(err, settings.ErrNotFound) {
		t.Errorf("after delete err = %v", err)
	}
	rows, err := cache.LibraryDiscovers(t.Context())
	if err != nil || len(rows) != 0 {
		t.Errorf("libraries after delete = %+v, %v", rows, err)
	}
}

func TestDiscoverRefusesValuesOutsideTheirBounds(t *testing.T) {
	cache, _ := newCache(t)
	movies, _ := cache.CreateCategory(t.Context(), "movie", "Movies", 10)
	base, _ := cache.LibraryDiscover(t.Context(), movies.ID)
	bad := []func(*settings.LibraryDiscover){
		func(d *settings.LibraryDiscover) { d.TotalAmount = 0 },
		func(d *settings.LibraryDiscover) { d.ClassicAgeYears = 151 },
		func(d *settings.LibraryDiscover) { d.MinRating = 10.5 },
		func(d *settings.LibraryDiscover) { d.MinVotes = -1 },
		func(d *settings.LibraryDiscover) { d.AutoAddPerDay = 101 },
		func(d *settings.LibraryDiscover) { d.Types[0].Amount = 201 },
		func(d *settings.LibraryDiscover) { d.Types[0].Type = "popular" },
	}
	for index, change := range bad {
		candidate := base
		candidate.Types = append([]settings.DiscoverTypeSetting{}, base.Types...)
		change(&candidate)
		if err := cache.SetLibraryDiscover(t.Context(), candidate); err == nil {
			t.Errorf("case %d accepted: %+v", index, candidate)
		}
	}
	if err := cache.SetLibraryDiscover(t.Context(), settings.LibraryDiscover{CategoryID: 999, TotalAmount: 10, ClassicAgeYears: 1}); !errors.Is(err, settings.ErrNotFound) {
		t.Errorf("unknown library err = %v", err)
	}
}

func TestDiscoverTravelsThroughTheConfigurationExport(t *testing.T) {
	source, cl := newCache(t)
	series, _ := source.CreateCategory(t.Context(), "tv", "Series", 10)
	if err := source.SetDiscoverGlobal(t.Context(), cl, settings.DiscoverGlobal{ClassicAgeYears: 25, MinRating: 7, MinVotes: 1000, AutoAddPerDay: 5, Enabled: true, ExcludeGenres: []string{"Reality"}}); err != nil {
		t.Fatal(err)
	}
	saved, _ := source.LibraryDiscover(t.Context(), series.ID)
	saved.Enabled, saved.TotalAmount, saved.AutoAdd = true, 33, true
	if err := source.SetLibraryDiscover(t.Context(), saved); err != nil {
		t.Fatal(err)
	}
	document := source.Export()
	if err := source.ExportDiscover(t.Context(), &document); err != nil {
		t.Fatal(err)
	}

	target, targetClock := newCache(t)
	copied, _ := target.CreateCategory(t.Context(), "tv", "Series", 10)
	if err := target.ImportDiscover(t.Context(), targetClock, document); err != nil {
		t.Fatal(err)
	}
	got, _ := target.LibraryDiscover(t.Context(), copied.ID)
	saved.CategoryID = copied.ID
	if !reflect.DeepEqual(got, saved) {
		t.Errorf("library = %+v\nwant %+v", got, saved)
	}
	if got, want := target.Snapshot().DiscoverGlobal(), (settings.DiscoverGlobal{ClassicAgeYears: 25, MinRating: 7, MinVotes: 1000, AutoAddPerDay: 5, Enabled: true, ExcludeGenres: []string{"Reality"}, ExcludeNetworks: []string{}}); !reflect.DeepEqual(got, want) {
		t.Errorf("global = %+v, want %+v", got, want)
	}
}

func TestFirstSwitchOnEnablesEveryLibraryOnlyOnce(t *testing.T) {
	cache, cl := newCache(t)
	movies, _ := cache.CreateCategory(t.Context(), "movie", "Movies", 10)
	series, _ := cache.CreateCategory(t.Context(), "tv", "Series", 20)
	enabled := func(id int64) bool {
		one, err := cache.LibraryDiscover(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		return one.Enabled
	}
	if enabled(movies.ID) || enabled(series.ID) {
		t.Fatal("a library starts with Discover off")
	}
	if err := cache.SetDiscoverGlobal(t.Context(), cl, settings.DiscoverGlobal{ClassicAgeYears: 25, MinRating: 7, MinVotes: 1000, AutoAddPerDay: 5, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if !enabled(movies.ID) || !enabled(series.ID) {
		t.Fatal("the first switch-on enables every library")
	}
	off, _ := cache.LibraryDiscover(t.Context(), series.ID)
	off.Enabled = false
	if err := cache.SetLibraryDiscover(t.Context(), off); err != nil {
		t.Fatal(err)
	}
	if err := cache.SetDiscoverEnabled(t.Context(), cl, false); err != nil {
		t.Fatal(err)
	}
	if err := cache.SetDiscoverEnabled(t.Context(), cl, true); err != nil {
		t.Fatal(err)
	}
	if err := cache.SetDiscoverGlobal(t.Context(), cl, settings.DiscoverGlobal{ClassicAgeYears: 25, MinRating: 7, MinVotes: 1000, AutoAddPerDay: 5, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if !enabled(movies.ID) || enabled(series.ID) {
		t.Fatal("a library switched off stays off after later switch-ons")
	}
}

func TestADiscoverRowThatAddsByItselfIsKeptBoundedAndGoesWithItsLibrary(t *testing.T) {
	cache, _ := newCache(t)
	movies, _ := cache.CreateCategory(t.Context(), "movie", "Movies", 10)
	row := settings.DiscoverAutoRow{CategoryID: movies.ID, Name: " Gems ", RowKey: "own:a", FilterJSON: `{"min_rating":8}`, PerDay: 2, MinRating: 7, Search: true}
	id, err := cache.SaveDiscoverAutoRow(t.Context(), row)
	if err != nil {
		t.Fatal(err)
	}
	row.ID, row.Name, row.PerDay, row.Search = id, "Better", 3, false
	if _, err := cache.SaveDiscoverAutoRow(t.Context(), row); err != nil {
		t.Fatal(err)
	}
	if got, err := cache.DiscoverAutoRows(t.Context()); err != nil || !reflect.DeepEqual(got, []settings.DiscoverAutoRow{row}) {
		t.Errorf("rows = %+v, %v", got, err)
	}
	for index, change := range []func(*settings.DiscoverAutoRow){
		func(r *settings.DiscoverAutoRow) { r.Name = " " },
		func(r *settings.DiscoverAutoRow) { r.PerDay = 0 },
		func(r *settings.DiscoverAutoRow) { r.PerDay = 101 },
		func(r *settings.DiscoverAutoRow) { r.MinRating = 10.5 },
		func(r *settings.DiscoverAutoRow) { r.MinRating = -1 },
		func(r *settings.DiscoverAutoRow) { r.CategoryID = 999 },
		func(r *settings.DiscoverAutoRow) { r.ID = 999 },
	} {
		bad := row
		change(&bad)
		if _, err := cache.SaveDiscoverAutoRow(t.Context(), bad); err == nil {
			t.Errorf("case %d accepted: %+v", index, bad)
		}
	}
	row.ID = 0
	for range 19 {
		if _, err := cache.SaveDiscoverAutoRow(t.Context(), row); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := cache.SaveDiscoverAutoRow(t.Context(), row); err == nil {
		t.Error("a twenty-first row of one library was accepted")
	}
	if err := cache.DeleteDiscoverAutoRow(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if got, _ := cache.DiscoverAutoRows(t.Context()); len(got) != 19 {
		t.Errorf("after a delete %d rows", len(got))
	}
}
