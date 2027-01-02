package arrlink

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/cmd/solarr/adapters/adaptertest"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/arrimport"
	"github.com/makearr/Solarr/internal/importing/arrmap"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/adult"
	"github.com/makearr/Solarr/internal/media/movie"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

// addPeople is the part of a type's add the people sync uses: an unmonitored person or studio.
type addPeople struct {
	media.Adding
	people        library.People
	organisations library.Organisations
}

func (a addPeople) AddWork(ctx context.Context, request media.AddRequest) (media.AddResult, error) {
	if request.Kind == adult.KindStudio {
		_, _, err := a.organisations.Resolve(ctx, library.OrganisationLink{Kind: "studio", Name: request.Fallback.Title, Provider: request.Provider, ExternalID: request.ExternalID})
		return media.AddResult{}, err
	}
	_, err := a.people.ResolvePerson(ctx, time.Unix(1, 0), library.PersonLink{Provider: request.Provider, ExternalID: request.ExternalID,
		Person: library.PersonIdentity{Name: request.Fallback.Title}})
	return media.AddResult{}, err
}

// watchedArr is a Whisparr whose performers are the names given, monitored where marked.
type watchedArr struct {
	scriptedArr
	names []string
}

func (a *watchedArr) monitor(monitored ...string) {
	var listed []string
	a.answers = map[string]string{}
	for index, name := range a.names {
		one := fmt.Sprintf(`{"id":%d,"fullName":%q,"foreignId":"ref-%s","monitored":%t}`, index+1, name, name, slices.Contains(monitored, name))
		listed = append(listed, one)
		a.answers[fmt.Sprintf("/api/v3/performer/%d", index+1)] = one
	}
	a.answers["/api/v3/performer"] = "[" + strings.Join(listed, ",") + "]"
	a.answers["/api/v3/studio"] = `[{"id":1,"title":"Invented Studio","foreignId":"ref-studio","monitored":true}]`
	a.writes = nil
}

type peopleFixture struct {
	t        *testing.T
	sync     ArrSync
	arr      *watchedArr
	instance int64
	category int64
	clock    *clock.Fake
	people   library.People
	follows  library.Subscriptions
	hearts   library.Favorites
}

func newPeopleFixture(t *testing.T) *peopleFixture {
	t.Helper()
	cache := adaptertest.NewSettings(t)
	cipher, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	cache.EnableSecrets(cipher)
	fake := clock.NewFakeAtEpoch()
	if err := cache.SetSolarrMode(t.Context(), fake, settings.ModeArrCompanion); err != nil {
		t.Fatal(err)
	}
	category, err := cache.CreateCategory(t.Context(), adult.MediaType, "Clips", 1)
	if err != nil {
		t.Fatal(err)
	}
	instance, err := cache.CreateArrInstance(t.Context(), settings.ArrInstanceRequest{
		App: settings.ArrAppWhisparr, Name: "W", BaseURL: "http://arr.local", CategoryID: &category.ID, Enabled: true, PushMonitoring: true,
	}, secrets.Secret("k"), 1)
	if err != nil {
		t.Fatal(err)
	}
	opened := adaptertest.NewLibrary(t)
	f := &peopleFixture{t: t, instance: instance.ID, category: category.ID, clock: fake, people: library.NewPeople(opened),
		follows: library.NewSubscriptions(opened), hearts: library.NewFavorites(opened, fake),
		arr: &watchedArr{names: []string{"asked", "held", "fresh"}}}
	organisations := library.NewOrganisations(opened)
	f.sync = ArrSync{Cache: cache, Clock: fake, People: f.people, Subscriptions: f.follows, Links: library.NewArrLinks(opened), Favorites: f.hearts,
		Progress: NewArrProgress(), Imports: library.NewArrImports(opened), Lidarr: func(string, string) arrimport.LidarrClient { return lidarrOver(f.arr) },
		Importers: map[settings.ArrApp]arrmap.Importer{settings.ArrAppWhisparr: adult.WhisparrImport{
			Adding: addPeople{people: f.people, organisations: organisations}, Organisations: organisations,
			Monitors: arrmap.Monitors{People: f.people},
		}},
	}
	return f
}

func (f *peopleFixture) finishImport() {
	f.t.Helper()
	id, err := f.sync.Imports.Start(f.t.Context(), f.instance, "whisparr", 1)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := f.sync.Imports.Finish(f.t.Context(), id, library.ArrImportDone, 2, "", nil, library.ArrImportCounts{}); err != nil {
		f.t.Fatal(err)
	}
}

// pass runs one people sync a minute later and answers what was written to the app.
func (f *peopleFixture) pass() string {
	f.t.Helper()
	f.clock.Advance(time.Minute)
	instance, err := f.sync.Cache.GetArrInstance(f.t.Context(), f.instance)
	if err != nil {
		f.t.Fatal(err)
	}
	f.arr.writes = nil
	if _, err := f.sync.syncPeople(f.t.Context(), instance, 0); err != nil {
		f.t.Fatal(err)
	}
	f.clock.Advance(time.Minute)
	return f.arr.joined()
}

func (f *peopleFixture) person(name string) library.Subject {
	f.t.Helper()
	id, err := f.people.ResolvePerson(f.t.Context(), f.clock.Now(), library.PersonLink{Provider: "stashdb:performer", ExternalID: "ref-" + name,
		Person: library.PersonIdentity{Name: name}})
	if err != nil {
		f.t.Fatal(err)
	}
	return library.Subject{Type: "person", ID: id}
}

func (f *peopleFixture) follow(name string) {
	f.t.Helper()
	if _, err := f.follows.Follow(f.t.Context(), f.clock.Now(), f.person(name), 0, library.FollowRequest{CategoryID: f.category, MediaType: adult.MediaType}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *peopleFixture) unfollow(name string) {
	f.t.Helper()
	if err := f.follows.Unfollow(f.t.Context(), f.person(name), 0, f.category); err != nil {
		f.t.Fatal(err)
	}
}

func (f *peopleFixture) followed(name string) bool {
	f.t.Helper()
	followed, err := f.follows.Followed(f.t.Context(), f.person(name))
	if err != nil {
		f.t.Fatal(err)
	}
	return followed
}

func TestPeopleSync_AFirstPassFollowsWhatTheAppMonitorsAndSendsNothing(t *testing.T) {
	f := newPeopleFixture(t)
	f.follow("held") // followed here before the first pass, not monitored at the app
	f.arr.monitor("asked")
	if wrote := f.pass(); wrote != "" {
		t.Fatalf("the first pass wrote %s", wrote)
	}
	if _, held, err := f.people.FindByExternalID(t.Context(), "stashdb:performer", "ref-fresh"); err != nil || held {
		t.Errorf("an unmonitored performer the library lacks was added: %t, %v", held, err)
	}
	if !f.followed("asked") || f.followed("fresh") {
		t.Errorf("followed asked %t, fresh %t; want only asked", f.followed("asked"), f.followed("fresh"))
	}
	hearts, err := f.hearts.IDs(t.Context(), 0, library.FavoritePerson)
	if err != nil || !slices.Equal(hearts, []int64{f.person("asked").ID}) {
		t.Errorf("favorites = %v, %v", hearts, err)
	}
	// An older follow stays unsent on later passes too.
	if wrote := f.pass(); wrote != "" {
		t.Fatalf("the second pass wrote %s", wrote)
	}
	// Newly monitored at the app: it arrives.
	f.arr.monitor("asked", "fresh")
	if f.pass(); !f.followed("fresh") {
		t.Fatal("a performer monitored since the last pass did not arrive")
	}
}

func TestPeopleSync_FollowsMadeHereAreSentAndUnmonitoringEndsOnlyItsOwnFollow(t *testing.T) {
	f := newPeopleFixture(t)
	f.arr.monitor()
	f.person("fresh")
	f.pass()
	f.follow("fresh")
	if wrote := f.pass(); !strings.Contains(wrote, "PUT /api/v3/performer/3") || !strings.Contains(wrote, `"monitored":true`) {
		t.Fatalf("a new follow wrote %q", wrote)
	}
	f.arr.monitor("fresh")
	f.unfollow("fresh")
	if wrote := f.pass(); !strings.Contains(wrote, "PUT /api/v3/performer/3") || !strings.Contains(wrote, `"monitored":false`) {
		t.Fatalf("an unfollow wrote %q", wrote)
	}

	// The sync's own follow ends with the app's monitoring; one made here does not, and is not sent back.
	f.follow("held")
	f.arr.monitor("asked", "held")
	f.pass()
	f.arr.monitor()
	if wrote := f.pass(); wrote != "" || f.followed("asked") || !f.followed("held") {
		t.Fatalf("wrote %q, followed asked %t, held %t", wrote, f.followed("asked"), f.followed("held"))
	}
}

func TestPeopleSync_SafeModeAndTheSwitchSendNothing(t *testing.T) {
	f := newPeopleFixture(t)
	f.arr.monitor()
	f.person("fresh")
	f.pass()
	f.follow("fresh")
	f.sync.SafeMode = true
	f.arr.monitor("asked")
	// The scheduled job itself, as a safe instance runs it: people are read, nothing goes out.
	f.finishImport()
	if err := f.sync.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if wrote := f.arr.joined(); wrote != "" || !f.followed("asked") {
		t.Fatalf("safe mode wrote %q, followed asked %t", wrote, f.followed("asked"))
	}
	if err := f.sync.Cache.SetArrInstanceSyncPeople(t.Context(), f.instance, false, 2); err != nil {
		t.Fatal(err)
	}
	f.sync.SafeMode = false
	f.arr.monitor("asked", "held")
	if wrote := f.pass(); wrote != "" || f.followed("held") {
		t.Fatalf("switched off wrote %q, followed held %t", wrote, f.followed("held"))
	}
	// Switched on again, the follow made meanwhile goes out.
	if err := f.sync.Cache.SetArrInstanceSyncPeople(t.Context(), f.instance, true, 3); err != nil {
		t.Fatal(err)
	}
	if wrote := f.pass(); !strings.Contains(wrote, "PUT /api/v3/performer/3") {
		t.Fatalf("switched on again wrote %q", wrote)
	}
}

func TestPeopleSync_ASecondConnectionIsNotSentAnothersFollows(t *testing.T) {
	f := newPeopleFixture(t)
	first := f.instance
	second, err := f.sync.Cache.CreateArrInstance(t.Context(), settings.ArrInstanceRequest{
		App: settings.ArrAppWhisparr, Name: "W5", BaseURL: "http://arr.local", CategoryID: &f.category, Enabled: true, PushMonitoring: true,
	}, secrets.Secret("k"), 1)
	if err != nil {
		t.Fatal(err)
	}
	f.arr.monitor()
	f.person("asked")
	f.instance = second.ID
	f.pass()
	f.instance = first
	f.arr.monitor("asked")
	f.pass()
	f.instance = second.ID
	f.arr.monitor()
	if wrote := f.pass(); wrote != "" {
		t.Fatalf("the other connection was sent %s", wrote)
	}
	// While the other one monitors the performer, the first unmonitoring does not end the follow.
	f.arr.monitor("asked")
	f.pass()
	f.instance = first
	f.arr.monitor()
	if wrote := f.pass(); wrote != "" || !f.followed("asked") {
		t.Fatalf("unmonitored at one of two: wrote %q, followed %t", wrote, f.followed("asked"))
	}
}

func TestPeopleSync_ARadarrPersonListIsFollowedAndEndsWithTheList(t *testing.T) {
	cache := adaptertest.NewSettings(t)
	cipher, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	cache.EnableSecrets(cipher)
	category, err := cache.CreateCategory(t.Context(), movie.MediaType, "Films", 1)
	if err != nil {
		t.Fatal(err)
	}
	instance, err := cache.CreateArrInstance(t.Context(), settings.ArrInstanceRequest{
		App: settings.ArrAppRadarr, Name: "R", BaseURL: "http://arr.local", CategoryID: &category.ID, Enabled: true,
	}, secrets.Secret("k"), 1)
	if err != nil {
		t.Fatal(err)
	}
	opened := adaptertest.NewLibrary(t)
	fake := clock.NewFakeAtEpoch()
	people, follows := library.NewPeople(opened), library.NewSubscriptions(opened)
	id, err := people.ResolvePerson(t.Context(), fake.Now(), library.PersonLink{Provider: "tmdb", ExternalID: "7", Person: library.PersonIdentity{Name: "Ines Invented"}})
	if err != nil {
		t.Fatal(err)
	}
	arr := &scriptedArr{answers: map[string]string{"/api/v3/importlist": `[{"name":"her films","implementation":"TMDbPersonImport","enabled":true,
		"fields":[{"name":"personId","value":"7"},{"name":"personCast","value":false},{"name":"personCastDirector","value":true}]}]`}}
	sync := ArrSync{Cache: cache, Clock: fake, People: people, Subscriptions: follows, Links: library.NewArrLinks(opened),
		Lidarr:    func(string, string) arrimport.LidarrClient { return lidarrOver(arr) },
		Importers: map[settings.ArrApp]arrmap.Importer{settings.ArrAppRadarr: movie.RadarrImport{Monitors: arrmap.Monitors{People: people, Clock: fake}}},
	}
	subject := library.Subject{Type: "person", ID: id}
	if _, err := sync.syncPeople(t.Context(), instance, 0); err != nil {
		t.Fatal(err)
	}
	made, err := follows.FollowsOf(t.Context(), subject, 0)
	if err != nil || len(made) != 1 || !made[0].MonitorBackCatalogue || !slices.Equal(made[0].Roles, []string{movie.RoleDirector}) || made[0].CategoryID != category.ID {
		t.Fatalf("follows = %+v, %v", made, err)
	}
	arr.answers["/api/v3/importlist"] = `[]`
	if _, err := sync.syncPeople(t.Context(), instance, 0); err != nil {
		t.Fatal(err)
	}
	if followed, err := follows.Followed(t.Context(), subject); err != nil || followed || len(arr.writes) != 0 {
		t.Errorf("after the list went: followed %t, writes %v, %v", followed, arr.writes, err)
	}
}
