package movie_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/statistics"
	"github.com/makearr/Solarr/internal/db/statistics/statisticstest"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/identify/listfile"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/media/movie"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/migrations"
)

type fakeIndexer struct {
	byFunction map[string][]indexer.RawItem
	requests   []indexer.SearchRequest
}

func (f *fakeIndexer) Search(_ context.Context, request indexer.SearchRequest) ([]indexer.RawItem, error) {
	f.requests = append(f.requests, request)
	return f.byFunction[request.Function], nil
}

func settingsCache(t *testing.T) *settings.Cache {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "backups"), 0o755); err != nil {
		t.Fatal(err)
	}
	opened, err := storetest.Open(t, clock.NewFakeAtEpoch(), store.Config{Name: "settings", Path: filepath.Join(dir, "settings.db"), Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	owner, err := migrations.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(t.Context(), opened, filepath.Join(dir, "backups"), owner); err != nil {
		t.Fatal(err)
	}
	cache, err := settings.NewCache(t.Context(), opened)
	if err != nil {
		t.Fatal(err)
	}
	return cache
}

func movieProfile(t *testing.T, cache *settings.Cache, name string) int64 {
	t.Helper()
	for _, profile := range cache.Snapshot().QualityProfiles() {
		if profile.MediaType == movie.MediaType && profile.Name == name {
			return profile.ID
		}
	}
	t.Fatalf("no shipped movie profile %q", name)
	return 0
}

func atAddNow() clock.Clock {
	fake := clock.NewFakeAtEpoch()
	fake.Set(addNow)
	return fake
}

func TestSearchJudgesOnlyReleasesOfTheMovieAndAsksByIDFirst(t *testing.T) {
	cache := settingsCache(t)
	service, opened := newService(t, fakeTMDB{configured: true, movie: theExample()}, nil)
	added, err := service.Add(t.Context(), movie.AddRequest{IDs: movie.IDs{TMDB: 603}, CategoryID: 5, ProfileID: movieProfile(t, cache, "Movie HD 1080p"), Monitor: movie.MonitorMovieOnly})
	if err != nil {
		t.Fatal(err)
	}
	pinProfile(t, opened, added.WorkID, movieProfile(t, cache, "Movie HD 1080p"))
	raw := func(title, guid string, size int64) indexer.RawItem {
		return indexer.RawItem{Title: title, GUID: guid, Link: "https://example.test/" + guid, SizeBytes: size}
	}
	fake := &fakeIndexer{byFunction: map[string][]indexer.RawItem{"movie": {
		raw("The.Example.Film.1999.1080p.BluRay.x264-GRP", "right", 9e9),
		raw("The.Example.Sequel.2003.1080p.BluRay.x264-GRP", "sequel", 9e9),
		raw("The.Example.Film.1995.1080p.BluRay.x264-GRP", "wrong-year", 9e9),
		raw("The.Example.Film.1999.480p.DVDRip.x264-GRP", "small", 7e8),
	}}}
	search := movie.Search{
		Reader: library.NewSeriesReader(opened),
		Deps:   works.Deps{Desired: library.NewDesired(opened), Candidates: statistics.NewCandidates(statisticstest.Open(t)), Settings: cache, Clock: atAddNow()},
	}
	result, err := search.SearchItem(t.Context(), added.ItemID, []judge.Conn{{ID: 1, Name: "test", Impl: "newznab", Client: fake}}, addNow)
	if err != nil {
		t.Fatal(err)
	}
	if result.TierUsed == nil || *result.TierUsed != 0 || len(result.Decisions) != 2 {
		t.Fatalf("tier %v, decisions %d: only the film's own two releases are judged", result.TierUsed, len(result.Decisions))
	}
	if first := result.Decisions[0]; first.ReleaseCandidate.GUID != "right" || first.Decision.Outcome != "ACCEPT" {
		t.Errorf("first = %s %s, want the 1080p bluray accepted", first.ReleaseCandidate.GUID, first.Decision.Outcome)
	}
	if second := result.Decisions[1]; second.ReleaseCandidate.GUID != "small" || second.Decision.Outcome != "REJECT" {
		t.Errorf("second = %s %s, want the DVDRip rejected by the profile's resolution gate", second.ReleaseCandidate.GUID, second.Decision.Outcome)
	}
	if len(fake.requests) == 0 || fake.requests[0].Function != "movie" || fake.requests[0].Extra["imdbid"] != "0000001" {
		t.Errorf("the id query goes first: %+v", fake.requests)
	}
}

func TestSearchWidensToTextWhenTheIDQueryFindsNothing(t *testing.T) {
	cache := settingsCache(t)
	service, opened := newService(t, fakeTMDB{configured: true, movie: theExample()}, nil)
	added, _ := service.Add(t.Context(), movie.AddRequest{IDs: movie.IDs{TMDB: 603}, CategoryID: 5, ProfileID: movieProfile(t, cache, "Movie Any"), Monitor: movie.MonitorMovieOnly})
	pinProfile(t, opened, added.WorkID, movieProfile(t, cache, "Movie Any"))
	fake := &fakeIndexer{byFunction: map[string][]indexer.RawItem{"search": {
		{Title: "The Example Film 1999 720p BluRay x264-GRP", GUID: "g", Link: "https://example.test/g"},
	}}}
	search := movie.Search{
		Reader: library.NewSeriesReader(opened),
		Deps:   works.Deps{Desired: library.NewDesired(opened), Candidates: statistics.NewCandidates(statisticstest.Open(t)), Settings: cache, Clock: atAddNow()},
	}
	result, err := search.SearchItem(t.Context(), added.ItemID, []judge.Conn{{ID: 1, Impl: "newznab", Client: fake}}, addNow)
	if err != nil {
		t.Fatal(err)
	}
	if result.TierUsed == nil || *result.TierUsed != 1 || len(result.Decisions) != 1 {
		t.Fatalf("tier %v, decisions %d; want the text tier with the year", result.TierUsed, len(result.Decisions))
	}
	last := fake.requests[len(fake.requests)-1]
	if last.Query != "The Example Film 1999" {
		t.Errorf("last query = %q, want the title with its year", last.Query)
	}
}

type failingIndexer struct{}

func (failingIndexer) Search(context.Context, indexer.SearchRequest) ([]indexer.RawItem, error) {
	return nil, errors.New("connection refused")
}

// A search no indexer answered must not count as "searched, found nothing" (SRCH-6).
func TestSearchOutageKeepsTheCountAndAnEmptyAnswerRaisesIt(t *testing.T) {
	cache := settingsCache(t)
	service, opened := newService(t, fakeTMDB{configured: true, movie: theExample()}, nil)
	added, err := service.Add(t.Context(), movie.AddRequest{IDs: movie.IDs{TMDB: 603}, CategoryID: 5, ProfileID: movieProfile(t, cache, "Movie Any"), Monitor: movie.MonitorMovieOnly})
	if err != nil {
		t.Fatal(err)
	}
	pinProfile(t, opened, added.WorkID, movieProfile(t, cache, "Movie Any"))
	search := movie.Search{
		Reader: library.NewSeriesReader(opened),
		Deps:   works.Deps{Desired: library.NewDesired(opened), Candidates: statistics.NewCandidates(statisticstest.Open(t)), Settings: cache, Clock: atAddNow()},
	}
	hunt := library.NewHunt(opened)
	count := func() int64 {
		entry, _, err := hunt.Entry(t.Context(), added.ItemID)
		if err != nil {
			t.Fatal(err)
		}
		return entry.SearchCount
	}
	for _, conns := range [][]judge.Conn{{{ID: 1, Impl: "newznab", Client: failingIndexer{}}}, nil} {
		if _, err := search.SearchItem(t.Context(), added.ItemID, conns, addNow); err != nil {
			t.Fatal(err)
		}
		if got := count(); got != 0 {
			t.Fatalf("search_count = %d after a search nobody answered, want 0", got)
		}
	}
	empty := &fakeIndexer{}
	if _, err := search.SearchItem(t.Context(), added.ItemID, []judge.Conn{{ID: 1, Impl: "newznab", Client: empty}}, addNow); err != nil {
		t.Fatal(err)
	}
	if got := count(); got != 1 {
		t.Fatalf("search_count = %d after an empty answer, want 1", got)
	}
}

// The indexer's own ids outrank the title (IDX-1): the film under a translated title is found, a namesake is not.
func TestSearchTrustsTheIDsAnIndexerAttached(t *testing.T) {
	cache := settingsCache(t)
	service, opened := newService(t, fakeTMDB{configured: true, movie: theExample()}, nil)
	added, err := service.Add(t.Context(), movie.AddRequest{IDs: movie.IDs{TMDB: 603}, CategoryID: 5, ProfileID: movieProfile(t, cache, "Movie Any"), Monitor: movie.MonitorMovieOnly})
	if err != nil {
		t.Fatal(err)
	}
	pinProfile(t, opened, added.WorkID, movieProfile(t, cache, "Movie Any"))
	raw := func(title, guid, imdb string) indexer.RawItem {
		return indexer.RawItem{Title: title, GUID: guid, Link: "https://example.test/" + guid, SizeBytes: 9e9, IDs: map[string]string{"imdb": imdb}}
	}
	fake := &fakeIndexer{byFunction: map[string][]indexer.RawItem{"movie": {
		raw("Translated.Name.1999.1080p.BluRay.x264-GRP", "tagged", "tt0000001"),
		raw("The.Example.Film.1999.1080p.BluRay.x264-GRP", "namesake", "tt7777777"),
	}}}
	search := movie.Search{
		Reader: library.NewSeriesReader(opened),
		Deps:   works.Deps{Desired: library.NewDesired(opened), Candidates: statistics.NewCandidates(statisticstest.Open(t)), Settings: cache, Clock: atAddNow()},
	}
	result, err := search.SearchItem(t.Context(), added.ItemID, []judge.Conn{{ID: 1, Impl: "newznab", Client: fake}}, addNow)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Decisions) != 1 || result.Decisions[0].ReleaseCandidate.GUID != "tagged" {
		t.Fatalf("decisions = %+v, want only the release tagged with the film's id", result.Decisions)
	}
}

func TestSearchReadsAMistypedTitleOnlyWhenNothingElseIsEligibleAndTheLibraryAllowsIt(t *testing.T) {
	cache := settingsCache(t)
	service, opened := newService(t, fakeTMDB{configured: true, movie: theExample()}, nil)
	films, err := cache.CreateCategory(t.Context(), movie.MediaType, "Films", 10)
	if err != nil {
		t.Fatal(err)
	}
	added, _ := service.Add(t.Context(), movie.AddRequest{IDs: movie.IDs{TMDB: 603}, CategoryID: films.ID, ProfileID: movieProfile(t, cache, "Movie Any"), Monitor: movie.MonitorMovieOnly})
	pinProfile(t, opened, added.WorkID, movieProfile(t, cache, "Movie Any"))
	search := movie.Search{
		Reader: library.NewSeriesReader(opened),
		Deps:   works.Deps{Desired: library.NewDesired(opened), Candidates: statistics.NewCandidates(statisticstest.Open(t)), Settings: cache, Clock: atAddNow()},
	}
	raw := func(title, guid string) indexer.RawItem {
		return indexer.RawItem{Title: title, GUID: guid, Link: "https://example.test/" + guid}
	}
	mistyped := raw("The.Exbmple.Film.1999.720p.BluRay.x264-GRP", "typo")
	ask := func(found ...indexer.RawItem) []string {
		fake := &fakeIndexer{byFunction: map[string][]indexer.RawItem{"search": found}}
		result, err := search.SearchItem(t.Context(), added.ItemID, []judge.Conn{{ID: 1, Impl: "newznab", Client: fake}}, addNow)
		if err != nil {
			t.Fatal(err)
		}
		var guids []string
		for _, decision := range result.Decisions {
			guid := decision.ReleaseCandidate.GUID
			if strings.Contains(decision.Decision.ComponentsJSON, "fuzzy-match") {
				guid += " (fuzzy)"
			}
			guids = append(guids, guid)
		}
		return guids
	}
	if got := ask(mistyped); !slices.Equal(got, []string{"typo (fuzzy)"}) {
		t.Errorf("only a mistyped release: %v", got)
	}
	if got := ask(mistyped, raw("The.Example.Film.1999.720p.BluRay.x264-GRP", "exact")); !slices.Equal(got, []string{"exact"}) {
		t.Errorf("beside an exact one: %v", got)
	}
	if got := ask(raw("The.Exbmple.Film.1990.720p.BluRay.x264-GRP", "year")); len(got) != 0 {
		t.Errorf("another year: %v", got)
	}
	settings.RegisterLibrarySettings(movie.Module{}.LibrarySettings()...)
	if err := cache.SetLibrarySettings(t.Context(), films.ID, map[string]json.RawMessage{settings.FuzzySearchKey.Def().Key: json.RawMessage("false")}); err != nil {
		t.Fatal(err)
	}
	if got := ask(mistyped); len(got) != 0 {
		t.Errorf("with the fuzzy search off: %v", got)
	}
}

func TestSearchRefusesAListedNameAndTakesWhatTheProfileAccepts(t *testing.T) {
	cache := settingsCache(t)
	lists, err := cache.NameLists(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, list := range lists {
		if list.Purpose == settings.PurposeBlock && list.Kind == settings.NameListOwn {
			for _, word := range []string{"zzbad", "example"} {
				if _, err := cache.SaveBlockEntry(t.Context(), list.ID, 0, listfile.Block{Value: word}); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	service, opened := newService(t, fakeTMDB{configured: true, movie: theExample()}, nil)
	added, err := service.Add(t.Context(), movie.AddRequest{IDs: movie.IDs{TMDB: 603}, CategoryID: 5, ProfileID: movieProfile(t, cache, "Movie HD 1080p"), Monitor: movie.MonitorMovieOnly})
	if err != nil {
		t.Fatal(err)
	}
	pinProfile(t, opened, added.WorkID, movieProfile(t, cache, "Movie HD 1080p"))
	fake := &fakeIndexer{byFunction: map[string][]indexer.RawItem{"movie": {
		{Title: "The.Example.Film.1999.1080p.BluRay.x264-GRP", GUID: "clean", Link: "https://example.test/1", SizeBytes: 9e9},
		{Title: "The.Example.Film.1999.ZZBAD.1080p.BluRay.x264-GRP", GUID: "listed", Link: "https://example.test/2", SizeBytes: 9e9},
	}}}
	search := movie.Search{
		Reader: library.NewSeriesReader(opened),
		Deps:   works.Deps{Desired: library.NewDesired(opened), Candidates: statistics.NewCandidates(statisticstest.Open(t)), Settings: cache, Clock: atAddNow()},
	}
	result, err := search.SearchItem(t.Context(), added.ItemID, []judge.Conn{{ID: 1, Name: "test", Impl: "newznab", Client: fake}}, addNow)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, decision := range result.Decisions {
		got[decision.ReleaseCandidate.GUID] = decision.Decision.Outcome
		var refusals []model.Rejection
		if err := json.Unmarshal([]byte(decision.Decision.RejectionsJSON), &refusals); err != nil {
			t.Fatal(err)
		}
		for _, refusal := range refusals {
			got[decision.ReleaseCandidate.GUID] += " " + refusal.Rule + ":" + refusal.Got
		}
	}
	if want := map[string]string{"clean": "ACCEPT", "listed": "REJECT blocked:zzbad"}; !maps.Equal(got, want) {
		t.Errorf("decisions %v, want %v", got, want)
	}
}
