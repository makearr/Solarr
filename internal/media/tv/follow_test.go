package tv_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/tv"
	"github.com/makearr/Solarr/internal/metadata/tmdb"
	"github.com/makearr/Solarr/internal/metadata/tvdb"
	"github.com/makearr/Solarr/internal/metadata/wikidata"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

type fakeFollowSource struct {
	person tmdb.Person
	hits   []tmdb.Hit
	people []tmdb.PersonHit
}

func (f fakeFollowSource) SearchPeople(context.Context, string) ([]tmdb.PersonHit, error) {
	return f.people, nil
}

func (fakeFollowSource) Configured() bool { return true }
func (f fakeFollowSource) Person(context.Context, int64) (tmdb.Person, error) {
	return f.person, nil
}
func (f fakeFollowSource) NewOnNetwork(context.Context, int64, string) ([]tmdb.Hit, error) {
	return f.hits, nil
}

// askedTMDB records which shows the service looked up, since the fake answers every id with the same show.
type askedTMDB struct {
	fakeTMDB
	asked *map[int64]bool
}

func (a askedTMDB) Series(ctx context.Context, id int64) (tmdb.Series, error) {
	(*a.asked)[id] = true
	return a.fakeTMDB.Series(ctx, id)
}

// followFixture is a library with one person (TMDB id 11) and TV's follow over a service that can add TMDB show 7.
type followFixture struct {
	following tv.Following
	reader    library.SeriesReader
	opened    *store.Store
	asked     map[int64]bool
	person    int64
}

func newFollowFixture(t *testing.T, source tv.FollowSource) followFixture {
	t.Helper()
	opened := newLibrary(t)
	fake := clock.NewFakeAtEpoch()
	fake.Set(addNow)
	asked := map[int64]bool{}
	service := tv.Service{
		Skyhook: fixedSkyhook{skyhookShow()}, TMDB: askedTMDB{fakeTMDB{series: sampleTMDB(), seasons: []tmdb.Season{sampleTMDBSeason()}}, &asked},
		Series: library.NewSeries(opened), Exclusions: library.NewExclusions(opened), Desired: library.NewDesired(opened), Clock: fake,
	}
	people := library.NewPeople(opened)
	person, err := people.ResolvePerson(t.Context(), addNow, library.PersonLink{Provider: "tmdb", ExternalID: "11", Person: library.PersonIdentity{Name: "A Person"}})
	if err != nil {
		t.Fatal(err)
	}
	following := tv.Following{
		People: people, Subscriptions: library.NewSubscriptions(opened), Source: source, Service: service,
		DefaultProfileID: 1, Categories: categories{}, Clock: fake,
	}
	return followFixture{following: following, reader: library.NewSeriesReader(opened), opened: opened, asked: asked, person: person}
}

// run is what the follow sweep does with one follow: add what is not held, up to the limit.
func (f followFixture) run(t *testing.T, followed media.Follow) {
	t.Helper()
	candidates, err := f.following.FollowCandidates(t.Context(), followed)
	if err != nil {
		t.Fatal(err)
	}
	added := 0
	for _, candidate := range candidates {
		if candidate.Held || added == f.following.FollowLimit(followed) {
			continue
		}
		if err := f.following.AddFollowed(t.Context(), followed, candidate); err != nil {
			t.Fatal(err)
		}
		added++
	}
}

func (f followFixture) held(t *testing.T) int {
	t.Helper()
	list, err := seriesIn(t.Context(), f.opened, 3)
	if err != nil {
		t.Fatal(err)
	}
	return len(list)
}

func recentCredit(id int64, date string, episodes int) tmdb.Credit {
	return tmdb.Credit{ID: id, MediaType: "tv", Name: "Example Show", FirstAirDate: date, EpisodeCount: episodes}
}

func TestFollowingAPersonAddsTheirNewSeriesOnceAndOnlyInTheFollowedRoles(t *testing.T) {
	var person tmdb.Person
	recent := addNow.AddDate(0, 0, -10).Format("2006-01-02")
	person.CombinedCredits.Cast = []tmdb.Credit{
		recentCredit(7, recent, 1),
		recentCredit(70, "2019-03-01", 40),
		{ID: 71, MediaType: "movie", Title: "A Film", ReleaseDate: recent},
	}
	person.CombinedCredits.Crew = []tmdb.Credit{{ID: 72, MediaType: "tv", Name: "Directed", FirstAirDate: recent, Job: "Director"}}
	fixture := newFollowFixture(t, fakeFollowSource{person: person})
	filters, _ := json.Marshal(tv.FollowFilters{Monitor: "all"})
	followed := media.Follow{
		SubjectType: "person", SubjectID: fixture.person, CategoryID: 3, Roles: []string{tv.RoleActor},
		FiltersJSON: string(filters), CreatedAt: addNow.Unix(),
	}

	candidates, err := fixture.following.FollowCandidates(t.Context(), followed)
	if err != nil || len(candidates) != 1 || candidates[0].ExternalID != "7" || candidates[0].Role != tv.RoleActor || candidates[0].Held {
		t.Fatalf("candidates = %+v, %v; want only the new acting credit 7, not held", candidates, err)
	}
	fixture.run(t, followed)
	if got := fixture.held(t); got != 1 {
		t.Fatalf("series held = %d, want only the new one the person acts in", got)
	}
	if len(fixture.asked) != 1 || !fixture.asked[7] {
		t.Errorf("shows looked up = %v, want only 7: the old show, the film and the directing credit are not added", fixture.asked)
	}
	list, _ := seriesIn(t.Context(), fixture.opened, 3)
	if list[0].Counts.Monitored == 0 {
		t.Errorf("counts = %+v: the follow's monitor choice (all) should apply", list[0].Counts)
	}
	if candidates, _ := fixture.following.FollowCandidates(t.Context(), followed); len(candidates) != 1 || !candidates[0].Held {
		t.Errorf("after adding, candidates = %+v; want the show held, so a second sweep adds nothing", candidates)
	}
}

func TestFollowingTheBackCatalogueWantsRegularCastOnly(t *testing.T) {
	var person tmdb.Person
	person.CombinedCredits.Cast = []tmdb.Credit{recentCredit(7, "2019-03-01", 40), recentCredit(70, "2018-01-01", 1)}
	fixture := newFollowFixture(t, fakeFollowSource{person: person})
	fixture.run(t, media.Follow{SubjectType: "person", SubjectID: fixture.person, CategoryID: 3, BackCatalogue: true, CreatedAt: addNow.Unix()})
	if got := fixture.held(t); got != 1 || len(fixture.asked) != 1 || !fixture.asked[7] {
		t.Errorf("series held = %d, shows looked up = %v, want the long-running one and not the single-episode guest spot", got, fixture.asked)
	}
	back, forward := fixture.following.FollowLimit(media.Follow{BackCatalogue: true}), fixture.following.FollowLimit(media.Follow{})
	if back != 200 || forward != 200 {
		t.Errorf("limits = %d and %d, want one bounded batch of 200 for either", back, forward)
	}
}

type fakeTVDBCredits struct {
	credits []tvdb.PersonCredit
	asked   *tvdb.PersonRef
}

func (f fakeTVDBCredits) PersonCredits(_ context.Context, ref tvdb.PersonRef) ([]tvdb.PersonCredit, error) {
	*f.asked = ref
	return f.credits, nil
}

func TestFollowingAPersonUnionsTheSeriesTheTVDBListsBesideTMDBs(t *testing.T) {
	var person tmdb.Person
	person.ID = 11
	person.Name = "A Person"
	person.ExternalIDs.IMDb = "nm0000011"
	person.CombinedCredits.Cast = []tmdb.Credit{recentCredit(70, "2019-03-01", 40)}
	fixture := newFollowFixture(t, fakeFollowSource{person: person})
	var asked tvdb.PersonRef
	fixture.following.TVDB = fakeTVDBCredits{asked: &asked, credits: []tvdb.PersonCredit{
		{SeriesID: 900, Title: "Example Show", Year: 2019, Role: "Actor", Entries: 1},
		{SeriesID: 1234, Title: "Second Show", Year: 2015, Role: "Actor", Entries: 1},
		{SeriesID: 902, Title: "One Guest Spot", Year: 2010, Role: "Guest Star", Entries: 1},
		{SeriesID: 903, Title: "Many Guest Spots", Year: 2011, Role: "Guest Star", Entries: 5},
		{SeriesID: 904, Title: "Directed Show", Year: 2012, Role: "Director", Entries: 2},
	}}
	followed := media.Follow{SubjectType: "person", SubjectID: fixture.person, CategoryID: 3, Roles: []string{tv.RoleActor}, BackCatalogue: true, CreatedAt: addNow.Unix()}
	candidates, err := fixture.following.FollowCandidates(t.Context(), followed)
	if err != nil {
		t.Fatal(err)
	}
	var got [][3]string
	for _, candidate := range candidates {
		got = append(got, [3]string{candidate.Provider, candidate.ExternalID, candidate.Also["tvdb"]})
	}
	want := [][3]string{{"tmdb", "70", "900"}, {"tvdb", "1234", ""}, {"tvdb", "903", ""}}
	if !reflect.DeepEqual(got, want) || asked != (tvdb.PersonRef{IMDb: "nm0000011", TMDB: 11, Name: "A Person"}) {
		t.Errorf("candidates = %v, asked = %+v; want %v: the same show once, TheTVDB-only series added, a single guest spot and other roles left out", got, asked, want)
	}
	if err := fixture.following.AddFollowed(t.Context(), followed, candidates[1]); err != nil {
		t.Fatal(err)
	}
	if got := fixture.held(t); got != 1 {
		t.Errorf("series held = %d, want the TheTVDB-only series added", got)
	}
	if again, _ := fixture.following.FollowCandidates(t.Context(), followed); !again[1].Held || again[0].Held {
		t.Errorf("after adding, held = %v %v, want the TheTVDB series held by its TheTVDB id", again[0].Held, again[1].Held)
	}
}

type fakeCast struct{ series []wikidata.PersonSeries }

func (f fakeCast) PersonSeries(_ context.Context, qid string) ([]wikidata.PersonSeries, error) {
	if qid != "Q11" {
		return nil, nil
	}
	return f.series, nil
}

func TestFollowingAPersonAlsoListsTheSeriesWikidataHoldsTheirCastOf(t *testing.T) {
	var person tmdb.Person
	person.ID = 11
	person.ExternalIDs.Wikidata = "Q11"
	person.CombinedCredits.Cast = []tmdb.Credit{recentCredit(70, "2019-03-01", 40)}
	fixture := newFollowFixture(t, fakeFollowSource{person: person})
	fixture.following.Wikidata = fakeCast{series: []wikidata.PersonSeries{
		{Title: "Example Show", Year: 2019, TMDB: 70, TVDB: 900},
		{Title: "Third Show", Year: 2001, TMDB: 71},
		{Title: "Fourth Show", Year: 1999, TVDB: 72},
	}}
	followed := media.Follow{SubjectType: "person", SubjectID: fixture.person, CategoryID: 3, Roles: []string{tv.RoleActor}, BackCatalogue: true, CreatedAt: addNow.Unix()}
	candidates, err := fixture.following.FollowCandidates(t.Context(), followed)
	if err != nil {
		t.Fatal(err)
	}
	var got [][3]string
	for _, candidate := range candidates {
		got = append(got, [3]string{candidate.Provider, candidate.ExternalID, candidate.Also["tvdb"]})
	}
	want := [][3]string{{"tmdb", "70", "900"}, {"tmdb", "71", ""}, {"tvdb", "72", ""}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("candidates = %v, want %v: the series TMDB lists once, Wikidata's two others added", got, want)
	}
	followed.Roles = []string{tv.RoleDirector}
	if directed, _ := fixture.following.FollowCandidates(t.Context(), followed); len(directed) != 0 {
		t.Errorf("a directing follow listed %d series from the cast", len(directed))
	}
}

func TestFollowingAPersonTMDBDoesNotKnowGoesByTheirWikidataItem(t *testing.T) {
	fixture := newFollowFixture(t, fakeFollowSource{})
	other, err := library.NewPeople(fixture.opened).ResolvePerson(t.Context(), addNow, library.PersonLink{Provider: "wikidata", ExternalID: "Q11", Person: library.PersonIdentity{Name: "Someone Else"}})
	if err != nil {
		t.Fatal(err)
	}
	fixture.following.Wikidata = fakeCast{series: []wikidata.PersonSeries{{Title: "Third Show", Year: 2001, TMDB: 71}}}
	followed := media.Follow{SubjectType: "person", SubjectID: other, CategoryID: 3, BackCatalogue: true, CreatedAt: addNow.Unix()}
	candidates, err := fixture.following.FollowCandidates(t.Context(), followed)
	if err != nil || len(candidates) != 1 || candidates[0].ExternalID != "71" {
		t.Fatalf("candidates = %+v, %v; want the one series the item's cast lists", candidates, err)
	}
	// The fixture's own person has a TMDB id no source can list and no item: nothing to follow by is a refusal, not an empty follow.
	nobody, err := library.NewPeople(fixture.opened).ResolvePerson(t.Context(), addNow, library.PersonLink{Provider: "musicbrainz:artist", ExternalID: "m9", Person: library.PersonIdentity{Name: "No Ids"}})
	if err != nil {
		t.Fatal(err)
	}
	followed.SubjectID = nobody
	if _, err := fixture.following.FollowCandidates(t.Context(), followed); !errors.Is(err, tv.ErrNoPersonID) {
		t.Errorf("err = %v, want tv.ErrNoPersonID", err)
	}
}

func TestFollowingANetworkAddsWhatTMDBListsAsNew(t *testing.T) {
	fixture := newFollowFixture(t, fakeFollowSource{hits: []tmdb.Hit{{ID: 7, Name: "Example Show", FirstAirDate: "2026-09-20"}}})
	seed := library.SeriesWrite{
		Work: library.WorkIdentity{MediaType: "tv", CanonicalTitle: "Seed", SortTitle: "seed"}, IDs: []library.ExternalIDWrite{{Provider: "tvdb", ExternalID: "999"}},
		Network: "Net", MoreNetworks: []library.SeriesNetworkWrite{{Name: "Net", Provider: "tmdb", ExternalID: "9"}},
	}
	result, err := library.NewSeries(fixture.opened).Upsert(t.Context(), addNow, seed)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := library.NewDesired(fixture.opened).EnsureSeasonItem(t.Context(), library.SeasonRequest{WorkID: result.WorkID, MediaRef: "s01", CategoryID: 3, ProfileID: 1}); err != nil {
		t.Fatal(err)
	}
	var network int64
	if err := fixture.opened.Read().QueryRowContext(t.Context(), `SELECT id FROM organisation WHERE name = 'Net'`).Scan(&network); err != nil {
		t.Fatal(err)
	}
	fixture.run(t, media.Follow{SubjectType: "organisation", SubjectID: network, CategoryID: 3, CreatedAt: addNow.Unix()})
	if got := fixture.held(t); got != 2 {
		t.Errorf("series held = %d, want the seed and the one the network listed as new", got)
	}
}

func TestFollowingTVWithoutATMDBKeyCannotFollow(t *testing.T) {
	fixture := newFollowFixture(t, nil)
	_, err := fixture.following.FollowCandidates(t.Context(), media.Follow{SubjectType: "person", SubjectID: fixture.person, CategoryID: 3})
	if !errors.Is(err, media.ErrNoFollowSource) {
		t.Errorf("err = %v, want media.ErrNoFollowSource", err)
	}
}

type fakeBridgeSource struct{ wikidata map[int64]string }

func (fakeBridgeSource) Configured() bool { return true }
func (f fakeBridgeSource) Person(_ context.Context, id int64) (tmdb.Person, error) {
	var person tmdb.Person
	person.ExternalIDs.Wikidata = f.wikidata[id]
	return person, nil
}

func TestBridgeSweepLinksTheActorWhoSharesAMusicArtistsNameAndMergesOnTheSameItem(t *testing.T) {
	opened := newLibrary(t)
	people := library.NewPeople(opened)
	artist, err := people.ResolvePerson(t.Context(), addNow, library.PersonLink{Provider: "musicbrainz:artist", ExternalID: "m1", Person: library.PersonIdentity{Name: "Vutu Doci"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := people.ResolvePerson(t.Context(), addNow, library.PersonLink{Provider: "tmdb", ExternalID: "11", Person: library.PersonIdentity{Name: "Vutu Doci"}}); err != nil {
		t.Fatal(err)
	}
	_, err = people.ResolvePerson(t.Context(), addNow, library.PersonLink{Provider: "tmdb", ExternalID: "12", Person: library.PersonIdentity{Name: "Other Name"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := people.LinkWikidata(t.Context(), artist, "Q7"); err != nil {
		t.Fatal(err)
	}
	job := tv.NewBridgeJob(tv.BridgeConfig{People: people, Source: fakeBridgeSource{wikidata: map[int64]string{11: "Q7", 12: "Q8"}}})

	if err := job.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if id, found, _ := people.FindByExternalID(t.Context(), "tmdb", "11"); !found || id != artist {
		t.Errorf("tmdb 11 -> %d, found %v; want the actor folded into artist %d", id, found, artist)
	}
	if _, found, _ := people.FindByExternalID(t.Context(), "wikidata", "Q8"); found {
		t.Errorf("the stranger shares no artist's name and must not be asked about")
	}
}

type fakeArtistIDs map[string]string

// ArtistPeople reads an entry keyed by artist id as "item tmdb-person".
func (f fakeArtistIDs) ArtistPeople(_ context.Context, ids []string) (map[string]wikidata.ArtistItem, error) {
	answers := map[string]wikidata.ArtistItem{}
	for _, id := range ids {
		if value, found := f[id]; found {
			qid, person, _ := strings.Cut(value, " ")
			answers[id] = wikidata.ArtistItem{QID: qid, TMDBPerson: person}
		}
	}
	return answers, nil
}

func (f fakeArtistIDs) MusicBrainzArtists(_ context.Context, qids []string) (map[string]string, error) {
	answers := map[string]string{}
	for _, qid := range qids {
		if id, found := f[qid]; found {
			answers[qid] = id
		}
	}
	return answers, nil
}

func TestBridgeSweepMergesAnActorIntoTheArtistWikidataSaysTheyAre(t *testing.T) {
	opened := newLibrary(t)
	people := library.NewPeople(opened)
	artist, err := people.ResolvePerson(t.Context(), addNow, library.PersonLink{Provider: "musicbrainz:artist", ExternalID: "m1", Person: library.PersonIdentity{Name: "Vutu Doci"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := people.ResolvePerson(t.Context(), addNow, library.PersonLink{Provider: "tmdb", ExternalID: "11", Person: library.PersonIdentity{Name: "Vutu Doci"}}); err != nil {
		t.Fatal(err)
	}
	job := tv.NewBridgeJob(tv.BridgeConfig{
		People: people, Source: fakeBridgeSource{wikidata: map[int64]string{11: "Q9"}}, Wikidata: fakeArtistIDs{"Q9": "m1"},
	})

	if err := job.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if id, found, _ := people.FindByExternalID(t.Context(), "tmdb", "11"); !found || id != artist {
		t.Errorf("tmdb 11 -> %d, found %v; want it folded into the artist %d although the artist carried no item", id, found, artist)
	}
}

func TestBridgeSweepAsksFromTheArtistForAPersonWhoseTMDBPageNamesNoItem(t *testing.T) {
	opened := newLibrary(t)
	people := library.NewPeople(opened)
	artist, err := people.ResolvePerson(t.Context(), addNow, library.PersonLink{Provider: "musicbrainz:artist", ExternalID: "m1", Person: library.PersonIdentity{Name: "Vutu Doci"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"11", "12"} {
		name := map[string]string{"11": "Vutu-Doci", "12": "Other Name"}[id]
		if _, err := people.ResolvePerson(t.Context(), addNow, library.PersonLink{Provider: "tmdb", ExternalID: id, Person: library.PersonIdentity{Name: name}}); err != nil {
			t.Fatal(err)
		}
	}
	job := tv.NewBridgeJob(tv.BridgeConfig{
		People: people, Source: fakeBridgeSource{}, Wikidata: fakeArtistIDs{"m1": "Q5 11"},
	})
	if err := job.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if id, found, _ := people.FindByExternalID(t.Context(), "tmdb", "11"); !found || id != artist {
		t.Errorf("tmdb 11 -> %d, found %v; want it folded into the artist %d", id, found, artist)
	}
	if id, _, _ := people.FindByExternalID(t.Context(), "tmdb", "12"); id == artist {
		t.Error("a person Wikidata did not name was folded in")
	}
}

type failingArtistIDs struct{}

func (failingArtistIDs) ArtistPeople(context.Context, []string) (map[string]wikidata.ArtistItem, error) {
	return nil, errors.New("down")
}

func (failingArtistIDs) MusicBrainzArtists(context.Context, []string) (map[string]string, error) {
	return nil, errors.New("down")
}

func TestBridgeSweepCountsOnlyAnAnsweredLookupAsAsked(t *testing.T) {
	for name, tc := range map[string]struct {
		source tv.ArtistIDSource
		asked  bool
	}{"down": {failingArtistIDs{}, false}, "answered": {fakeArtistIDs{}, true}} {
		t.Run(name, func(t *testing.T) {
			opened := newLibrary(t)
			people := library.NewPeople(opened)
			add := func(n int, performer string) (person int64) {
				id := strconv.Itoa(n)
				if _, err := people.ResolvePerson(t.Context(), addNow, library.PersonLink{Provider: "musicbrainz:artist", ExternalID: "m" + id, Person: library.PersonIdentity{Name: performer}}); err != nil {
					t.Fatal(err)
				}
				// Spelled apart, or the two are one person at write time.
				person, err := people.ResolvePerson(t.Context(), addNow, library.PersonLink{Provider: "tmdb", ExternalID: id, Person: library.PersonIdentity{Name: strings.ReplaceAll(performer, " ", "-")}})
				if err != nil {
					t.Fatal(err)
				}
				return person
			}
			add(1, "Vutu Doci")
			add(2, "Kelo Vosa")
			job := tv.NewBridgeJob(tv.BridgeConfig{People: people, Source: fakeBridgeSource{wikidata: map[int64]string{1: "Q1", 2: "Q2"}}, Wikidata: tc.source})
			if err := job.Run(t.Context(), jobs.Job{}); err != nil {
				t.Fatal(err)
			}
			// Someone added since: next in line only where the two before it were recorded as asked.
			third := add(3, "Mira Tal")
			if _, err := people.LinkWikidata(t.Context(), third, "Q3"); err != nil {
				t.Fatal(err)
			}
			linked, _, err := people.BridgeLinked(t.Context(), 1)
			if err != nil {
				t.Fatal(err)
			}
			if _, isThird := linked[third]; isThird != tc.asked {
				t.Errorf("linked next = %v, third first = %v, want %v", linked, isThird, tc.asked)
			}
			artists, _, err := people.BridgeArtists(t.Context(), 1)
			if err != nil {
				t.Fatal(err)
			}
			want := "m1"
			if tc.asked {
				want = "m3"
			}
			if !slices.Equal(artists, []string{want}) {
				t.Errorf("artists next = %v, want %s", artists, want)
			}
		})
	}
}

// A person TMDB's id is not known for is found there by exactly their name, and not guessed between namesakes.
func TestFollowingAPersonWithoutATMDBIDFindsThemByName(t *testing.T) {
	var person tmdb.Person
	recent := addNow.AddDate(0, 0, -10).Format("2006-01-02")
	person.CombinedCredits.Cast = []tmdb.Credit{recentCredit(7, recent, 1)}
	for name, tc := range map[string]struct {
		hits []tmdb.PersonHit
		want int
	}{
		"one of that name":  {[]tmdb.PersonHit{{ID: 31, Name: "Local Actor"}, {ID: 32, Name: "Local Actors"}}, 1},
		"two of that name":  {[]tmdb.PersonHit{{ID: 31, Name: "Local Actor"}, {ID: 33, Name: "Local Actor"}}, 0},
		"none of that name": {[]tmdb.PersonHit{{ID: 32, Name: "Someone Else"}}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			fixture := newFollowFixture(t, fakeFollowSource{person: person, people: tc.hits})
			people := library.NewPeople(fixture.opened)
			local, err := people.ResolvePerson(t.Context(), addNow, library.PersonLink{Provider: "local", ExternalID: "x", Person: library.PersonIdentity{Name: "Local Actor"}})
			if err != nil {
				t.Fatal(err)
			}
			followed := media.Follow{SubjectType: "person", SubjectID: local, CategoryID: 3, Roles: []string{tv.RoleActor}, CreatedAt: addNow.Unix()}
			candidates, err := fixture.following.FollowCandidates(t.Context(), followed)
			if tc.want == 0 {
				if !errors.Is(err, tv.ErrNoPersonID) {
					t.Fatalf("candidates = %+v, %v; want the refusal for a namesake not to be guessed between", candidates, err)
				}
				return
			}
			if err != nil || len(candidates) != tc.want {
				t.Fatalf("candidates = %+v, %v; want %d", candidates, err, tc.want)
			}
		})
	}
}

// TMDB alone knows the day a series started and how many episodes someone was in; what it left out by them stays out.
func TestFollowingAPersonKeepsOutWhatTMDBsDatesAndPartsLeftOut(t *testing.T) {
	var person tmdb.Person
	person.ID = 11
	person.ExternalIDs.Wikidata = "Q11"
	person.CombinedCredits.Cast = []tmdb.Credit{recentCredit(70, "2026-03-01", 40), recentCredit(71, "2026-12-01", 2)}
	fixture := newFollowFixture(t, fakeFollowSource{person: person})
	fixture.following.Wikidata = fakeCast{series: []wikidata.PersonSeries{
		{Title: "Renamed Show", Year: 2026, TMDB: 70},
		{Title: "Example Show", Year: 2026, TVDB: 900},
		{Title: "Undated Show", TVDB: 901},
		{Title: "New Show", Year: 2026, TVDB: 902},
	}}
	for name, test := range map[string]struct {
		back bool
		want []string
	}{
		"only new ones":  {false, []string{"71", "902"}},
		"back catalogue": {true, []string{"70", "901", "902"}},
	} {
		followed := media.Follow{SubjectType: "person", SubjectID: fixture.person, CategoryID: 3, Roles: []string{tv.RoleActor}, BackCatalogue: test.back, CreatedAt: addNow.Unix()}
		candidates, err := fixture.following.FollowCandidates(t.Context(), followed)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, candidate := range candidates {
			got = append(got, candidate.ExternalID)
		}
		slices.Sort(got)
		if !slices.Equal(got, test.want) {
			t.Errorf("%s: candidates = %v, want %v", name, got, test.want)
		}
	}
}

// brokenBridgeSource answers every person with one failure and counts what was asked.
type brokenBridgeSource struct {
	err   error
	asked *int
}

func (brokenBridgeSource) Configured() bool { return true }
func (b brokenBridgeSource) Person(context.Context, int64) (tmdb.Person, error) {
	*b.asked++
	return tmdb.Person{}, b.err
}

func TestBridgeSweepSettlesAPersonTMDBDroppedAndStopsWhenItIsOutOfReach(t *testing.T) {
	for name, test := range map[string]struct {
		err           error
		first, second int
	}{
		"gone":         {tmdb.ErrNotFound, 2, 0},
		"out of reach": {httpx.ErrCircuitOpen, 1, 1},
		"one failure":  {errors.New("bad answer"), 2, 2},
	} {
		people := library.NewPeople(newLibrary(t))
		for n, performer := range []string{"Vutu Doci", "Kelo Vosa"} {
			for _, link := range []library.PersonLink{
				{Provider: "musicbrainz:artist", ExternalID: "m" + strconv.Itoa(n), Person: library.PersonIdentity{Name: performer}},
				{Provider: "tmdb", ExternalID: strconv.Itoa(n + 1), Person: library.PersonIdentity{Name: strings.ReplaceAll(performer, " ", "-")}},
			} {
				if _, err := people.ResolvePerson(t.Context(), addNow, link); err != nil {
					t.Fatal(err)
				}
			}
		}
		asked := 0
		job := tv.NewBridgeJob(tv.BridgeConfig{People: people, Source: brokenBridgeSource{test.err, &asked}})
		for run, want := range []int{test.first, test.second} {
			asked = 0
			if err := job.Run(t.Context(), jobs.Job{}); err != nil {
				t.Fatal(err)
			}
			if asked != want {
				t.Errorf("%s: sweep %d asked TMDB %d times, want %d", name, run+1, asked, want)
			}
		}
	}
}
