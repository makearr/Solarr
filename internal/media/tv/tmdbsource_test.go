package tv_test

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media/tv"
	"github.com/makearr/Solarr/internal/metadata/anilist"
	"github.com/makearr/Solarr/internal/metadata/skyhook"
	"github.com/makearr/Solarr/internal/metadata/tmdb"
	"github.com/makearr/Solarr/internal/metadata/tvmaze"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/migrations"
)

func sampleTMDB() tmdb.Series {
	var series tmdb.Series
	series.ID, series.Name, series.OriginalName, series.Overview = 7, "Example Show", "Beispiel", "Richer plot."
	series.FirstAirDate, series.Status, series.OriginCountry = "2020-01-05", "Returning Series", []string{"US"}
	series.Genres = []tmdb.Genre{{ID: 1, Name: "Drama"}, {ID: 2, Name: "Crime"}}
	series.Networks = []tmdb.Network{{ID: 9, Name: "Example Net", OriginCountry: "US", LogoPath: "/n.png"}, {ID: 10, Name: "Stream Co"}}
	series.CreatedBy = []tmdb.Creator{{ID: 5, Name: "A Creator"}}
	series.PosterPath, series.BackdropPath = "/p.jpg", "/b.jpg"
	series.ExternalIDs.TVDB, series.ExternalIDs.IMDb = 1234, "tt0000042"
	series.AggregateCredits.Cast = []tmdb.CastMember{{ID: 11, Name: "A Person", Order: 0, TotalEpisodeCount: 8, Roles: []tmdb.Role{{Character: "A Role", EpisodeCount: 8}}}}
	series.AggregateCredits.Crew = []tmdb.CrewMember{
		{ID: 12, Name: "B Person", Jobs: []tmdb.Job{{Job: "Executive Producer"}, {Job: "Gaffer"}}},
	}
	series.ContentRatings.Results = []struct {
		Country string `json:"iso_3166_1"`
		Rating  string `json:"rating"`
	}{{Country: "US", Rating: "TV-14"}}
	series.Seasons = []tmdb.SeasonSummary{{SeasonNumber: 1, PosterPath: "/s1.jpg"}}
	return series
}

func sampleTMDBSeason() tmdb.Season {
	return tmdb.Season{SeasonNumber: 1, Episodes: []tmdb.Episode{{
		SeasonNumber: 1, EpisodeNumber: 1, AirDate: "2020-01-05",
		GuestStars: []tmdb.GuestStar{{ID: 21, Name: "G Star", Character: "A Guest", Order: 500}},
		Crew:       []tmdb.EpisodeCrew{{ID: 22, Name: "D Rector", Job: "Director"}, {ID: 23, Name: "Cam Era", Job: "Camera Operator"}},
	}}}
}

func TestFromTMDBCarriesCreditsNetworksAndNoEpisodeList(t *testing.T) {
	series := tv.FromTMDB(sampleTMDB(), []tmdb.Season{sampleTMDBSeason()}, "")
	if len(series.Episodes) != 0 {
		t.Errorf("episodes = %d: TMDB's order is not the numbering basis", len(series.Episodes))
	}
	if series.IDs.TMDB != 7 || series.IDs.TVDB != 1234 || series.Status != tv.StatusContinuing || series.OriginalCountry != "us" || series.ContentRating != "TV-14" {
		t.Errorf("series = %+v", series)
	}
	roles := map[string]int{}
	for _, credit := range series.Credits {
		roles[credit.Role]++
	}
	want := map[string]int{tv.RoleCreator: 1, tv.RoleActor: 1, tv.RoleExecutiveProducer: 1, tv.RoleGuestStar: 1, tv.RoleDirector: 1}
	for role, count := range want {
		if roles[role] != count {
			t.Errorf("%s credits = %d, want %d (all: %v)", role, roles[role], count, roles)
		}
	}
	if len(series.Credits) != 5 || len(series.Networks) != 2 || series.Network != "Example Net" {
		t.Errorf("credits = %d, networks = %+v: jobs outside the vocabulary are not stored", len(series.Credits), series.Networks)
	}
}

type fixedSkyhook struct{ series skyhook.Series }

func (f fixedSkyhook) Series(context.Context, int64) (skyhook.Series, error) { return f.series, nil }
func (f fixedSkyhook) Search(context.Context, string) ([]skyhook.Series, error) {
	return nil, nil
}

type fakeTMDB struct {
	series  tmdb.Series
	seasons []tmdb.Season
	hits    []tmdb.Hit
	// byLanguage is the season SeasonIn answers for a language.
	byLanguage map[string]tmdb.Season
}

func (f fakeTMDB) Configured() bool { return true }
func (f fakeTMDB) Series(context.Context, int64) (tmdb.Series, error) {
	return f.series, nil
}
func (f fakeTMDB) SeasonIn(_ context.Context, _ int64, number int, language string) (tmdb.Season, error) {
	if season, found := f.byLanguage[language]; found && season.SeasonNumber == number {
		return season, nil
	}
	return tmdb.Season{}, tmdb.ErrNotFound
}
func (f fakeTMDB) Seasons(_ context.Context, _ int64, numbers []int) (map[int]tmdb.Season, error) {
	found := map[int]tmdb.Season{}
	for _, season := range f.seasons {
		if slices.Contains(numbers, season.SeasonNumber) {
			found[season.SeasonNumber] = season
		}
	}
	return found, nil
}
func (f fakeTMDB) FindByTVDB(context.Context, int64) (tmdb.Hit, error) {
	return tmdb.Hit{ID: f.series.ID}, nil
}
func (f fakeTMDB) SeriesTitles(context.Context, int64) ([]string, error) {
	return nil, nil
}
func (f fakeTMDB) Search(context.Context, string, int) ([]tmdb.Hit, error) {
	return f.hits, nil
}
func (f fakeTMDB) FindByIMDb(context.Context, string) (tmdb.Hit, error) {
	return tmdb.Hit{}, tmdb.ErrNotFound
}

func skyhookShow() skyhook.Series {
	return skyhook.Series{TVDBID: 1234, Title: "Example Show (US)", Overview: "Plain plot.", Genres: []string{"Drama"}, FirstAired: "2020-01-05",
		Episodes: []skyhook.Episode{{SeasonNumber: 1, EpisodeNumber: 1, Title: "Pilot", AirDate: "2020-01-05"}, {SeasonNumber: 1, EpisodeNumber: 2, Title: "Two", AirDate: "2020-01-12"}}}
}

func TestFetchKeepsTheNumberingBasisIdentityAndTakesTMDBForTheRest(t *testing.T) {
	season := sampleTMDBSeason()
	season.Episodes = append(season.Episodes, tmdb.Episode{SeasonNumber: 1, EpisodeNumber: 2, AirDate: "2019-12-31",
		GuestStars: []tmdb.GuestStar{{ID: 31, Name: "Wrong Date", Character: "X"}}})
	season.Episodes = append(season.Episodes, tmdb.Episode{SeasonNumber: 1, EpisodeNumber: 9, GuestStars: []tmdb.GuestStar{{ID: 32, Name: "No Such Episode"}}})
	service := tv.Service{
		Skyhook: fixedSkyhook{skyhookShow()}, TMDB: fakeTMDB{series: sampleTMDB(), seasons: []tmdb.Season{season}},
		Priority: func() []string { return []string{"tmdb", "skyhook"} },
	}

	series, err := service.Fetch(t.Context(), tv.IDs{TVDB: 1234})
	if err != nil {
		t.Fatal(err)
	}
	if series.Title != "Example Show (US)" || len(series.Episodes) != 2 || series.Episodes[0].Title != "Pilot" {
		t.Errorf("title = %q, episodes = %d: identity and numbering stay with Skyhook", series.Title, len(series.Episodes))
	}
	if series.Overview != "Richer plot." || len(series.Genres) != 2 || series.Images[0].Source != "tmdb" || series.IDs.TMDB != 7 {
		t.Errorf("overview = %q, genres = %v, images = %+v, ids = %+v", series.Overview, series.Genres, series.Images, series.IDs)
	}
	guests := 0
	for _, credit := range series.Credits {
		if credit.Role == tv.RoleGuestStar {
			guests++
			if credit.TMDBID != 21 {
				t.Errorf("guest star %d kept: its episode aired on another date or does not exist under the basis", credit.TMDBID)
			}
		}
	}
	if guests != 1 {
		t.Errorf("guest stars = %d, want only the one whose episode matches", guests)
	}
}

func TestFetchWithoutATMDBKeyStaysOnTheOtherSources(t *testing.T) {
	service := tv.Service{Skyhook: fixedSkyhook{skyhookShow()}}
	series, err := service.Fetch(t.Context(), tv.IDs{TVDB: 1234})
	if err != nil || series.Overview != "Plain plot." || len(series.Credits) != 0 {
		t.Errorf("series = %+v, err = %v", series, err)
	}
}

func TestFetchFromATMDBIDFindsTheTVDBIDForSkyhook(t *testing.T) {
	service := tv.Service{Skyhook: fixedSkyhook{skyhookShow()}, TMDB: fakeTMDB{series: sampleTMDB(), seasons: []tmdb.Season{sampleTMDBSeason()}}}
	series, err := service.Fetch(t.Context(), tv.IDs{TMDB: 7})
	if err != nil {
		t.Fatal(err)
	}
	if series.IDs.TVDB != 1234 || len(series.Episodes) != 2 || series.IDs.TMDB != 7 {
		t.Errorf("ids = %+v, episodes = %d: the TVDB id comes from TMDB's external ids and Skyhook then lists the episodes", series.IDs, len(series.Episodes))
	}
}

type fakeAnime struct{ entries map[int64]anilist.Media }

func (f fakeAnime) Media(_ context.Context, id int64) (anilist.Media, error) {
	if entry, ok := f.entries[id]; ok {
		return entry, nil
	}
	return anilist.Media{}, anilist.ErrNotFound
}

func TestFetchAddsTheTitlesAnimeIsReleasedUnder(t *testing.T) {
	show := skyhookShow()
	show.AniListIDs = []int64{11, 12, 99}
	var first, second anilist.Media
	first.Title.Romaji, first.Title.English, first.Synonyms, first.BannerImage = "Shingeki Example", "Example Titan", []string{"ExT"}, "https://example.test/b.jpg"
	second.Title.Romaji = "Shingeki Example 2"
	service := tv.Service{Skyhook: fixedSkyhook{show}, AniList: fakeAnime{entries: map[int64]anilist.Media{11: first, 12: second}}}

	series, err := service.Fetch(t.Context(), tv.IDs{TVDB: 1234})
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, alias := range series.Aliases {
		have[alias] = true
	}
	for _, want := range []string{"Shingeki Example", "Example Titan", "ExT", "Shingeki Example 2"} {
		if !have[want] {
			t.Errorf("aliases = %v, missing %q (an unknown AniList id is skipped, not fatal)", series.Aliases, want)
		}
	}
	banner := false
	for _, image := range series.Images {
		banner = banner || (image.Kind == "banner" && image.Source == "anilist")
	}
	if !banner {
		t.Errorf("images = %+v, want AniList's banner", series.Images)
	}
	if series.Title != "Example Show (US)" {
		t.Errorf("title = %q: AniList adds aliases, never the identity", series.Title)
	}
}

func TestASeriesWithoutAniListIDsIsNotAskedOfAniList(t *testing.T) {
	service := tv.Service{Skyhook: fixedSkyhook{skyhookShow()}, AniList: fakeAnime{}}
	if _, err := service.Fetch(t.Context(), tv.IDs{TVDB: 1234}); err != nil {
		t.Fatal(err)
	}
}

func TestSearchAddsTMDBShowsTheTVDBDoesNotListAndDropsTheOnesItDoes(t *testing.T) {
	hits := []tmdb.Hit{
		{ID: 7, Name: "Example Show", FirstAirDate: "2020-01-05", Overview: "Same show, found twice."},
		{ID: 8, Name: "Announced Show", FirstAirDate: "2027-02-01", Overview: "Only TMDB has it.", PosterPath: "/p.jpg"},
	}
	service := tv.Service{Skyhook: searchSkyhook{series: skyhookShow()}, TMDB: fakeTMDB{hits: hits}}
	found, err := service.Search(t.Context(), "show", 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 2 || found[0].TVDBID != 1234 || found[1].TMDBID != 8 || found[1].TVDBID != 0 || found[1].Poster != "https://image.tmdb.org/t/p/original/p.jpg" {
		t.Errorf("found = %+v, want the Skyhook show then the TMDB-only one", found)
	}
}

func TestSearchFilesTMDBsOriginalNameByTheSeriesID(t *testing.T) {
	show := skyhookShow()
	show.TMDBID = 7
	hits := []tmdb.Hit{{ID: 7, Name: "Another Wording", OriginalName: "Beispielsendung", FirstAirDate: "2019-01-05"}}
	service := tv.Service{Skyhook: searchSkyhook{series: show}, TMDB: fakeTMDB{hits: hits}}
	found, err := service.Search(t.Context(), "show", 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || !slices.Equal(found[0].AltTitles, []string{"Beispielsendung"}) {
		t.Errorf("found = %+v, want one series with TMDB's original name", found)
	}
}

func TestSearchWithOnlyTMDBStillAnswers(t *testing.T) {
	service := tv.Service{TMDB: fakeTMDB{hits: []tmdb.Hit{{ID: 8, Name: "Announced Show"}}}}
	found, err := service.Search(t.Context(), "show", 0, 10)
	if err != nil || len(found) != 1 || found[0].TMDBID != 8 {
		t.Errorf("found = %+v, err = %v", found, err)
	}
}

func TestAShowOnlyTMDBListsTakesTMDBsEpisodesAsItsBasis(t *testing.T) {
	only := sampleTMDB()
	only.ExternalIDs.TVDB = 0
	season := sampleTMDBSeason()
	season.Episodes = append(season.Episodes, tmdb.Episode{ID: 5, SeasonNumber: 1, EpisodeNumber: 2, Name: "Two", AirDate: "2020-01-12"})
	service := tv.Service{TMDB: fakeTMDB{series: only, seasons: []tmdb.Season{season}}}

	series, err := service.Fetch(t.Context(), tv.IDs{TMDB: 7})
	if err != nil {
		t.Fatal(err)
	}
	if len(series.Episodes) != 2 || series.Basis != "tmdb:default" || series.Episodes[1].IDs[tv.ProviderTMDB] != 5 {
		t.Errorf("episodes = %+v, basis = %q: TMDB's list is the basis when nothing else has one", series.Episodes, series.Basis)
	}
	if len(series.Credits) == 0 {
		t.Error("the credits were lost on the way")
	}
}

func TestFetchTakesTextFromTheSourceTheOrderRanksFirstAndNoneForOneLeftOut(t *testing.T) {
	build := func(order []string) tv.Series {
		service := tv.Service{
			Skyhook: fixedSkyhook{skyhookShow()}, TMDB: fakeTMDB{series: sampleTMDB(), seasons: []tmdb.Season{sampleTMDBSeason()}},
			Priority: func() []string { return order },
		}
		series, err := service.Fetch(t.Context(), tv.IDs{TVDB: 1234})
		if err != nil {
			t.Fatal(err)
		}
		return series
	}
	if got := build(nil).Overview; got != "Plain plot." {
		t.Errorf("default order: overview = %q, want Skyhook's, the open source first", got)
	}
	if got := build([]string{"tmdb", "skyhook"}).Overview; got != "Richer plot." {
		t.Errorf("TMDB first: overview = %q", got)
	}
	left := build([]string{"skyhook"})
	for _, image := range left.Images {
		if image.Source == "tmdb" {
			t.Errorf("a source left out of the order still supplied artwork: %+v", left.Images)
		}
	}
}

// overlap records how many sources are being asked at one moment.
type overlap struct {
	mu        sync.Mutex
	now, most int
}

func (o *overlap) ask() {
	o.mu.Lock()
	o.now++
	o.most = max(o.most, o.now)
	o.mu.Unlock()
	time.Sleep(100 * time.Millisecond)
	o.mu.Lock()
	o.now--
	o.mu.Unlock()
}

type slowTMDB struct {
	fakeTMDB
	seen *overlap
}

func (s slowTMDB) Series(ctx context.Context, id int64) (tmdb.Series, error) {
	s.seen.ask()
	return s.fakeTMDB.Series(ctx, id)
}

type slowTVmaze struct {
	fakeTVmaze
	seen *overlap
}

func (s slowTVmaze) LookupTVDB(ctx context.Context, id int64) (tvmaze.Show, error) {
	s.seen.ask()
	return s.fakeTVmaze.LookupTVDB(ctx, id)
}

func (s slowTVmaze) Show(ctx context.Context, id int64) (tvmaze.Show, error) {
	s.seen.ask()
	return s.fakeTVmaze.Show(ctx, id)
}

// TMDB and TVmaze each have their own rate bucket, so a fetch asks them at once: the series takes the slower one's
// time, not both added up (revision 2, R3.5).
func TestFetch_AsksTheSourcesWithTheirOwnBucketsAtOnce(t *testing.T) {
	seen := &overlap{}
	service := tv.Service{
		Skyhook: fixedSkyhook{skyhookShow()},
		TMDB:    slowTMDB{fakeTMDB{series: sampleTMDB(), seasons: []tmdb.Season{sampleTMDBSeason()}}, seen},
		TVmaze:  slowTVmaze{fakeTVmaze{show: tvmaze.Show{ID: 42, Name: "Example Show"}}, seen},
	}
	if _, err := service.Fetch(t.Context(), tv.IDs{TVDB: 1234}); err != nil {
		t.Fatal(err)
	}
	if seen.most != 2 {
		t.Errorf("at most %d of TMDB and TVmaze were asked at once, want both", seen.most)
	}
}

func TestAltTitlesAreAddedInTheProfilesLanguagesWhenTheAirDatesAgree(t *testing.T) {
	german := tmdb.Season{SeasonNumber: 1, Episodes: []tmdb.Episode{
		{SeasonNumber: 1, EpisodeNumber: 1, Name: "Der Pilot", AirDate: "2020-01-05"},
		{SeasonNumber: 1, EpisodeNumber: 2, Name: "Anderes Datum", AirDate: "2019-12-31"},
	}}
	service := tv.Service{
		TMDB:              fakeTMDB{byLanguage: map[string]tmdb.Season{"de": german}},
		AltTitleLanguages: func(int64) []string { return []string{"de"} },
	}
	series := tv.Series{IDs: tv.IDs{TMDB: 7}, Episodes: []tv.Episode{
		{Season: 1, Number: 1, Title: "Pilot", AirDate: "2020-01-05"}, {Season: 1, Number: 2, Title: "Two", AirDate: "2020-01-12"},
	}}
	service.AddAltTitles(t.Context(), &series, 1, false)
	if got := series.Episodes[0].AltTitles; len(got) != 1 || got[0] != (tv.AltTitle{Language: "de", Title: "Der Pilot"}) {
		t.Errorf("episode 1 alt titles = %v, want the German one", got)
	}
	if got := series.Episodes[1].AltTitles; len(got) != 0 {
		t.Errorf("episode 2 alt titles = %v, want none: its air date disagrees", got)
	}
}

type countingSeasons struct {
	fakeTMDB
	asked *int
}

func (c countingSeasons) SeasonIn(ctx context.Context, id int64, number int, language string) (tmdb.Season, error) {
	*c.asked++
	return c.fakeTMDB.SeasonIn(ctx, id, number, language)
}

func TestASeasonTitleTMDBDoesNotHaveIsNotAskedAgainForADay(t *testing.T) {
	fake := clock.NewFakeAtEpoch()
	directory := t.TempDir()
	jobStore, err := storetest.Open(t, fake, store.Config{Name: "jobs", Path: filepath.Join(directory, "jobs.db"), Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = jobStore.Close() })
	owner, err := migrations.Jobs()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(directory, "backups"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(t.Context(), jobStore, filepath.Join(directory, "backups"), owner); err != nil {
		t.Fatal(err)
	}
	asked := 0
	service := tv.Service{
		TMDB:              countingSeasons{fakeTMDB{}, &asked},
		AltTitleLanguages: func(int64) []string { return []string{"de"} },
		Patience:          jobs.NewPatience(jobs.NewItemRetries(jobStore), fake),
	}
	series := tv.Series{IDs: tv.IDs{TMDB: 7}, Episodes: []tv.Episode{{Season: 1, Number: 1, Title: "Pilot", AirDate: "2020-01-05"}}}
	service.AddAltTitles(t.Context(), &series, 1, false)
	service.AddAltTitles(t.Context(), &series, 1, false)
	if asked != 1 {
		t.Fatalf("TMDB was asked %d times for a title it lacks, want once", asked)
	}
	fake.Advance(25 * time.Hour)
	service.AddAltTitles(t.Context(), &series, 1, false)
	if asked != 2 {
		t.Errorf("TMDB was asked %d times a day later, want twice in all", asked)
	}
}

type listedSkyhook struct {
	fixedSkyhook
	hits []skyhook.Series
}

func (l listedSkyhook) Search(context.Context, string) ([]skyhook.Series, error) { return l.hits, nil }

func TestSearchKeepsTheAskedForShowOnAShortPage(t *testing.T) {
	var held []skyhook.Series
	var onlyTMDB []tmdb.Hit
	for id := range int64(8) {
		held = append(held, skyhook.Series{TVDBID: id + 1, Title: fmt.Sprintf("Example Show %d", id+1)})
		onlyTMDB = append(onlyTMDB, tmdb.Hit{ID: id + 101, Name: fmt.Sprintf("Example Special %d", id+1)})
	}
	tests := []struct {
		name          string
		held          []skyhook.Series
		limit         int
		tvdb, tmdbHit int
	}{
		{"a page of five", held, 5, 3, 2},
		{"a page of three", held, 3, 2, 1},
		{"a single result", held, 1, 1, 0},
		{"a full page", held, 20, 8, 5},
		{"one show held", held[:1], 5, 1, 4},
		{"no show held", nil, 5, 0, 5},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			service := tv.Service{Skyhook: listedSkyhook{hits: test.held}, TMDB: fakeTMDB{hits: onlyTMDB}}
			found, err := service.Search(t.Context(), "example", 0, test.limit)
			if err != nil {
				t.Fatal(err)
			}
			tvdb, tmdbHits := 0, 0
			for _, candidate := range found {
				if candidate.TVDBID != 0 {
					tvdb++
				} else {
					tmdbHits++
				}
			}
			if tvdb != test.tvdb || tmdbHits != test.tmdbHit {
				t.Errorf("found %d from TheTVDB and %d only TMDB lists, want %d and %d", tvdb, tmdbHits, test.tvdb, test.tmdbHit)
			}
		})
	}
}
