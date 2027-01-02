package workcatalog_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/makearr/Solarr/cmd/solarr/adapters/adaptertest"
	"github.com/makearr/Solarr/cmd/solarr/adapters/workcatalog"
	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/movie"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/media/screen"
	"github.com/makearr/Solarr/internal/media/tv"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/paginate"
)

// A new work is suggested the library whose rule it matches most fully, a genre below the rule's matching, a library
// whose rating it exceeds left out, a library's own rules over its kind's (plan 10-libraries L5).
func TestSuggester_NamesTheLibraryAWorkBelongsIn(t *testing.T) {
	cache := adaptertest.NewSettings(t)
	opened := adaptertest.NewLibrary(t)
	people := library.NewPeople(opened)
	if err := people.SeedGenreTree(t.Context(), screen.GenreTree.Key, 1, []library.GenreTreeTag{
		{Name: "Animation", Children: []library.GenreTreeTag{{Name: "Anime"}}}, {Name: "Family"}, {Name: "Children's"}, {Name: "Drama"}, {Name: "Documentary"},
	}); err != nil {
		t.Fatal(err)
	}
	registry, err := media.NewRegistry(tv.Module{})
	if err != nil {
		t.Fatal(err)
	}
	created := map[string]int64{}
	for _, entry := range []struct{ name, kind string }{{"Series", "series"}, {"Anime", "anime"}, {"Kids", "kids"}} {
		rank := int64(10)
		if entry.name == "Series" {
			rank = 1 // ranked above Kids, so only the children's rule can put Kids first
		}
		category, err := cache.CreateCategory(t.Context(), "tv", entry.name, rank)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := cache.SetCategoryKind(t.Context(), category.ID, entry.kind); err != nil {
			t.Fatal(err)
		}
		created[entry.name] = category.ID
	}
	seven := int64(7)
	if _, err := cache.SetCategoryRatingLimit(t.Context(), created["Kids"], &seven, false); err != nil {
		t.Fatal(err)
	}
	suggester := workcatalog.Suggester{Registry: registry, Settings: cache, People: people, Works: library.NewWorks(opened)}
	// A library of a kind takes what its rules name; a plain one takes everything.
	for name, want := range map[string]bool{"Series": true, "Anime": false, "Kids": false} {
		category, _ := cache.Snapshot().Category(created[name])
		admitted, err := suggester.Admits(t.Context(), category, media.Traits{Genres: []string{"Drama"}, OriginalLanguage: "en"})
		if err != nil || admitted != want {
			t.Errorf("Admits(%s, drama) = %v (%v), want %v", name, admitted, err, want)
		}
	}
	anime, _ := cache.Snapshot().Category(created["Anime"])
	if admitted, err := suggester.Admits(t.Context(), anime, media.Traits{Genres: []string{"Animation"}, OriginalLanguage: "ja"}); err != nil || !admitted {
		t.Errorf("Admits(Anime, Japanese animation) = %v (%v), want true", admitted, err)
	}
	suggest := func(traits media.Traits) string {
		t.Helper()
		suggestion, found, err := suggester.ForCandidate(t.Context(), "tv", traits)
		if err != nil {
			t.Fatal(err)
		}
		if !found {
			return ""
		}
		for name, id := range created {
			if id == suggestion.CategoryID {
				return name + ": " + suggestion.Reason
			}
		}
		return "?"
	}

	for name, want := range map[string]struct {
		traits media.Traits
		want   string
	}{
		"animation in Japanese": {media.Traits{Genres: []string{"Animation"}, OriginalLanguage: "jpn"}, "Anime: Animation, original language ja"},
		"anime from Japan":      {media.Traits{Genres: []string{"Anime"}, OriginCountries: []string{"JP"}}, "Anime: Animation, from JP"},
		"family for the young":  {media.Traits{Genres: []string{"Family"}, Rating: "TV-Y"}, "Kids: Family"},
		"family for the older":  {media.Traits{Genres: []string{"Family"}, Rating: "TV-14"}, ""},
		"a drama":               {media.Traits{Genres: []string{"Drama"}}, ""},
	} {
		if got := suggest(want.traits); got != want.want {
			t.Errorf("%s: suggested %q, want %q", name, got, want.want)
		}
	}

	// A rule both Kids and Series hold: the work for children goes to the library limited to children's ages.
	if _, err := cache.SetCategoryRules(t.Context(), created["Series"], []settings.LibraryRule{
		{Conditions: []settings.RuleCondition{{Field: settings.RuleGenre, Value: "Family"}}},
	}); err != nil {
		t.Fatal(err)
	}
	if got := suggest(media.Traits{Genres: []string{"Family", "Children's"}}); got != "Kids: Family" {
		t.Errorf("a children's work with two libraries claiming it: %q, want Kids", got)
	}
	if _, err := cache.SetCategoryRules(t.Context(), created["Series"], nil); err != nil {
		t.Fatal(err)
	}

	if !suggester.GeneralLibraryFitsBetter(mustCategory(t, cache, created["Anime"])) || suggester.GeneralLibraryFitsBetter(mustCategory(t, cache, created["Series"])) {
		t.Error("an item no rule claims fits the library without rules better than a specialised one, never the reverse")
	}
	if _, err := cache.SetCategoryRules(t.Context(), created["Series"], []settings.LibraryRule{
		{Conditions: []settings.RuleCondition{{Field: settings.RuleGenre, Value: "Drama"}}},
	}); err != nil {
		t.Fatal(err)
	}
	if got := suggest(media.Traits{Genres: []string{"Drama"}}); got != "Series: Drama" {
		t.Errorf("a drama with Series' own rule: %q, want Series", got)
	}
}

// A library's check names its works that belong elsewhere and the kind of library its works ask for that is missing.
func TestSuggester_ChecksALibrary(t *testing.T) {
	cache := adaptertest.NewSettings(t)
	opened := adaptertest.NewLibrary(t)
	people := library.NewPeople(opened)
	if err := people.SeedGenreTree(t.Context(), screen.GenreTree.Key, 1, []library.GenreTreeTag{{Name: "Animation"}, {Name: "Documentary"}}); err != nil {
		t.Fatal(err)
	}
	registry, err := media.NewRegistry(tv.Module{})
	if err != nil {
		t.Fatal(err)
	}
	series, _ := cache.CreateCategory(t.Context(), "tv", "Series", 10)
	anime, _ := cache.CreateCategory(t.Context(), "tv", "Anime", 10)
	if _, err := cache.SetCategoryKind(t.Context(), anime.ID, "anime"); err != nil {
		t.Fatal(err)
	}
	works := library.NewWorks(opened)
	for _, entry := range []struct {
		title, language, genre string
	}{{"Cartoon", "ja", "Animation"}, {"Nature", "en", "Documentary"}} {
		write := library.SeriesWrite{
			Work: library.WorkIdentity{MediaType: "tv", CanonicalTitle: entry.title, SortTitle: entry.title}, OriginalLanguage: entry.language,
			IDs: []library.ExternalIDWrite{{Provider: "tvdb", ExternalID: entry.title}}, Genres: []string{entry.genre}, GenreSource: "tmdb", GenreTree: "screen",
		}
		result, err := library.NewSeries(opened).Upsert(t.Context(), clock.NewFakeAtEpoch().Now(), write)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := library.NewDesired(opened).EnsureSeasonItem(t.Context(), library.SeasonRequest{WorkID: result.WorkID, MediaRef: "s01", CategoryID: series.ID, ProfileID: 1}); err != nil {
			t.Fatal(err)
		}
	}
	check, err := workcatalog.Suggester{Registry: registry, Settings: cache, People: people, Works: works}.Check(t.Context(), series.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(check.Misplaced) != 1 || check.Misplaced[0].Title != "Cartoon" || check.Misplaced[0].Suggestion.CategoryID != anime.ID {
		t.Errorf("misplaced = %+v, want the cartoon toward Anime", check.Misplaced)
	}
	if want := []apiserver.MissingKind{{MediaType: "tv", Kind: "documentary", Label: "Documentary", Works: 1}}; !reflect.DeepEqual(check.MissingKinds, want) {
		t.Errorf("missing kinds = %+v, want %+v", check.MissingKinds, want)
	}

	suggester := workcatalog.Suggester{Registry: registry, Settings: cache, People: people, Works: works, Now: func() int64 { return 5 }}
	decided := check.Misplaced[0].WorkID
	if err := suggester.Keep(t.Context(), []int64{decided}); err != nil {
		t.Fatal(err)
	}
	if kept, err := suggester.Check(t.Context(), series.ID); err != nil || len(kept.Misplaced) != 0 {
		t.Errorf("after Keep here: misplaced = %+v, %v; want none", kept.Misplaced, err)
	}
	if listed, err := suggester.Kept(t.Context(), series.ID, paginate.Cursor{}, 10); err != nil || len(listed) != 1 || listed[0].WorkID != decided || listed[0].KeptAt != 5 {
		t.Errorf("decisions = %+v, %v", listed, err)
	}
	if err := suggester.Unkeep(t.Context(), []int64{decided}); err != nil {
		t.Fatal(err)
	}
	if back, err := suggester.Check(t.Context(), series.ID); err != nil || len(back.Misplaced) != 1 {
		t.Errorf("after taking it back: misplaced = %+v, %v; want it listed again", back.Misplaced, err)
	}
}

// Keyword, genre and no-match rules (a Holiday, a Classical and an Unmatched library) place an import and are listed
// by a library's check; a work already held stays where it is.
func TestSuggester_RoutesByKeywordGenreAndNoMatch(t *testing.T) {
	cache := adaptertest.NewSettings(t)
	opened := adaptertest.NewLibrary(t)
	people := library.NewPeople(opened)
	if err := people.SeedGenreTree(t.Context(), music.GenreTree.Key, 1, []library.GenreTreeTag{{Name: "Classical", Children: []library.GenreTreeTag{{Name: "Baroque"}}}}); err != nil {
		t.Fatal(err)
	}
	registry, err := media.NewRegistry(music.Module{})
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]int64{}
	for rank, entry := range []struct {
		name  string
		rules []settings.LibraryRule
	}{
		{"Albums", nil},
		{"Classics", []settings.LibraryRule{{Conditions: []settings.RuleCondition{{Field: settings.RuleGenre, Value: "Classical"}}}}},
		{"Holiday", []settings.LibraryRule{{Conditions: []settings.RuleCondition{{Field: settings.RuleKeyword, Value: "Frost Fair"}}}}},
		{"Unsorted", []settings.LibraryRule{{Conditions: []settings.RuleCondition{{Field: settings.RuleUnmatched}}}}},
	} {
		category, err := cache.CreateCategory(t.Context(), "music", entry.name, int64(rank+1))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := cache.SetCategoryRules(t.Context(), category.ID, entry.rules); err != nil {
			t.Fatal(err)
		}
		ids[entry.name] = category.ID
	}
	works := library.NewWorks(opened)
	suggester := workcatalog.Suggester{Registry: registry, Settings: cache, People: people, Works: works, Identity: library.NewIdentity(opened)}
	for name, want := range map[string]struct {
		facts batch.Facts
		want  string
	}{
		"a genre below the rule's":  {batch.Facts{Title: "Suites", Genres: []string{"baroque"}}, "Classics"},
		"the words in the title":    {batch.Facts{Title: "At the Frost Fair!"}, "Holiday"},
		"the words in the artist":   {batch.Facts{Title: "Songs", Artist: "The Frost Fair Band"}, "Holiday"},
		"the words inside another":  {batch.Facts{Title: "Frost Fairground"}, ""},
		"nothing any rule asks for": {batch.Facts{Title: "Songs", Genres: []string{"Rock"}}, ""},
	} {
		got, err := suggester.RouteImport(t.Context(), "music", want.facts)
		if err != nil || got != ids[want.want] {
			t.Errorf("%s: library %d, %v; want %q (%d)", name, got, err, want.want, ids[want.want])
		}
	}

	for _, entry := range []struct{ title, provider string }{{"Frost Fair Carols", "test"}, {"Loose Tapes", "local:album"}} {
		write := library.SeriesWrite{
			Work: library.WorkIdentity{MediaType: "music", CanonicalTitle: entry.title, SortTitle: entry.title},
			IDs:  []library.ExternalIDWrite{{Provider: entry.provider, ExternalID: entry.title}},
		}
		result, err := library.NewSeries(opened).Upsert(t.Context(), clock.NewFakeAtEpoch().Now(), write)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := library.NewDesired(opened).EnsureSeasonItem(t.Context(), library.SeasonRequest{WorkID: result.WorkID, MediaRef: "s01", CategoryID: ids["Albums"], ProfileID: 1}); err != nil {
			t.Fatal(err)
		}
	}
	// Held in Albums, so another copy of it goes there although Holiday's rule fits its name.
	held := batch.Facts{Title: "Frost Fair Carols", External: &model.ExternalID{Provider: "test", ExternalID: "Frost Fair Carols"}}
	if got, err := suggester.RouteImport(t.Context(), "music", held); err != nil || got != ids["Albums"] {
		t.Errorf("a held work: library %d, %v; want Albums", got, err)
	}
	check, err := suggester.Check(t.Context(), ids["Albums"])
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, work := range check.Misplaced {
		got[work.Title] = work.Suggestion.Name + ": " + work.Suggestion.Reason
	}
	want := map[string]string{"Frost Fair Carols": "Holiday: named Frost Fair", "Loose Tapes": "Unsorted: no metadata match"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("misplaced = %v, want %v", got, want)
	}
}

func mustCategory(t *testing.T, cache *settings.Cache, id int64) settings.Category {
	t.Helper()
	category, found := cache.Snapshot().Category(id)
	if !found {
		t.Fatalf("category %d missing", id)
	}
	return category
}

// A library of anime series is offered the movie type when a general movie library holds a film its rules claim.
func TestSuggester_SuggestsAFurtherTypeFromWorksElsewhere(t *testing.T) {
	cache := adaptertest.NewSettings(t)
	opened := adaptertest.NewLibrary(t)
	people := library.NewPeople(opened)
	if err := people.SeedGenreTree(t.Context(), screen.GenreTree.Key, 1, []library.GenreTreeTag{{Name: "Animation"}, {Name: "Drama"}}); err != nil {
		t.Fatal(err)
	}
	registry, err := media.NewRegistry(tv.Module{}, movie.Module{})
	if err != nil {
		t.Fatal(err)
	}
	anime, _ := cache.CreateCategory(t.Context(), "tv", "Anime", 10)
	if _, err := cache.SetCategoryKind(t.Context(), anime.ID, "anime"); err != nil {
		t.Fatal(err)
	}
	films, _ := cache.CreateCategory(t.Context(), "movie", "Films", 20)
	if _, err := cache.SetCategoryKind(t.Context(), films.ID, "movies"); err != nil {
		t.Fatal(err)
	}
	for _, entry := range []struct{ title, language, genre string }{{"Cartoon Film", "ja", "Animation"}, {"Plain Film", "en", "Drama"}} {
		write := library.SeriesWrite{
			Work: library.WorkIdentity{MediaType: "movie", CanonicalTitle: entry.title, SortTitle: entry.title}, OriginalLanguage: entry.language,
			IDs: []library.ExternalIDWrite{{Provider: "tmdb", ExternalID: entry.title}}, Genres: []string{entry.genre}, GenreSource: "tmdb", GenreTree: "screen",
		}
		result, err := library.NewSeries(opened).Upsert(t.Context(), clock.NewFakeAtEpoch().Now(), write)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := library.NewDesired(opened).EnsureSeasonItem(t.Context(), library.SeasonRequest{WorkID: result.WorkID, MediaRef: "s01", CategoryID: films.ID, ProfileID: 1}); err != nil {
			t.Fatal(err)
		}
	}
	suggester := workcatalog.Suggester{Registry: registry, Settings: cache, People: people, Works: library.NewWorks(opened)}

	got, err := suggester.SuggestTypes(t.Context(), anime.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := []apiserver.TypeSuggestion{{MediaType: "movie", Kind: "anime", FromLibrary: "Films", Works: 1}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("suggested = %+v, want %+v", got, want)
	}
	if _, err := cache.AddLibraryType(t.Context(), anime.ID, "movie", ""); err != nil {
		t.Fatal(err)
	}
	if got, _ := suggester.SuggestTypes(t.Context(), anime.ID); len(got) != 0 {
		t.Errorf("after adding the type, suggested = %+v, want none", got)
	}
}

// Files waiting in a library's own folders that suit another type better than the library's own are counted for that type.
func TestSuggester_SuggestsATypeFromFilesWaitingInItsOwnFolders(t *testing.T) {
	cache := adaptertest.NewSettings(t)
	opened := adaptertest.NewLibrary(t)
	registry, err := media.NewRegistry(tv.Module{}, movie.Module{})
	if err != nil {
		t.Fatal(err)
	}
	anime, _ := cache.CreateCategory(t.Context(), "tv", "Anime", 10)
	if _, err := cache.SetCategoryKind(t.Context(), anime.ID, "anime"); err != nil {
		t.Fatal(err)
	}
	root, err := cache.CreateRootFolder(t.Context(), "/media/anime", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := cache.AttachRootFolder(t.Context(), settings.CategoryRoot{CategoryID: anime.ID, RootFolderID: root.ID, AcceptsNew: true}); err != nil {
		t.Fatal(err)
	}
	physical := library.NewPhysical(opened)
	var entries []library.QueueEntry
	for _, rel := range []string{"Films/Odd.Film.2019.mkv", "Show/Show.S01E01.mkv"} {
		registered, err := physical.RegisterBatch(t.Context(), root.ID, []library.PhysicalFile{{RelPath: rel, SizeBytes: 5, QuickHash: rel, FirstSeenAt: clock.NewFakeAtEpoch().Now()}})
		if err != nil {
			t.Fatal(err)
		}
		entries = append(entries, library.QueueEntry{MediaObjectID: registered[0].MediaObjectID, RootFolderID: root.ID, RelPath: rel, At: 10})
	}
	queue := library.NewUnidentified(opened)
	if err := queue.Record(t.Context(), entries); err != nil {
		t.Fatal(err)
	}
	fit := func(mediaType, rel string) float64 {
		episode := strings.Contains(rel, ".S01E")
		switch {
		case mediaType == "tv" && episode:
			return 0.9
		case mediaType == "tv":
			return 0.1
		case mediaType == "movie" && !episode:
			return 0.6
		}
		return 0.3
	}
	suggester := workcatalog.Suggester{Registry: registry, Settings: cache, People: library.NewPeople(opened), Works: library.NewWorks(opened), Unidentified: queue, FitFile: fit}

	got, err := suggester.SuggestTypes(t.Context(), anime.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := []apiserver.TypeSuggestion{{MediaType: "movie", Kind: "anime", Files: 1}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("suggested = %+v, want %+v", got, want)
	}
}
