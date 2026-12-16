package adult

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parseadult"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/stashbox"
	"github.com/makearr/Solarr/internal/metadata/theporndb"
	"github.com/makearr/Solarr/internal/metadata/whisparr"
	"github.com/makearr/Solarr/internal/metadata/wikidata"
	"github.com/makearr/Solarr/internal/platform/clock"
)

type fakeServer struct {
	sharingPrints map[string][]stashbox.Scene
	scenes        []stashbox.Scene
	asked         []string
	byPrints      map[string]stashbox.Scene
	// printCalls is how many files each fingerprint query named.
	printCalls []int
}

func (*fakeServer) Configured() bool { return true }

func (f *fakeServer) SearchScenes(_ context.Context, term string, _ int) ([]stashbox.Scene, error) {
	f.asked = append(f.asked, "search:"+term)
	return f.scenes, nil
}

// ScenesOnDate answers the scenes held under that day, as the real filter does.
func (f *fakeServer) ScenesOnDate(_ context.Context, title, date string, _ int) ([]stashbox.Scene, error) {
	f.asked = append(f.asked, "on:"+date+":"+title)
	return f.heldOn(date), nil
}

func (f *fakeServer) heldOn(date string) []stashbox.Scene {
	var out []stashbox.Scene
	for _, scene := range f.scenes {
		if scene.ReleaseDate == date {
			out = append(out, scene)
		}
	}
	return out
}

func (f *fakeServer) ScenesOnDates(_ context.Context, queries []stashbox.DayQuery, _ int) ([][]stashbox.Scene, error) {
	f.asked = append(f.asked, "batch:"+strconv.Itoa(len(queries)))
	lists := make([][]stashbox.Scene, len(queries))
	for i, asked := range queries {
		lists[i] = f.heldOn(asked.Date)
	}
	return lists, nil
}

func (f *fakeServer) FindScene(_ context.Context, id string) (stashbox.Scene, error) {
	f.asked = append(f.asked, "find:"+id)
	for _, scene := range f.scenes {
		if scene.ID == id {
			return scene, nil
		}
	}
	return stashbox.Scene{}, stashbox.ErrNotFound
}

func (f *fakeServer) ScenesByFingerprint(_ context.Context, files [][]stashbox.Fingerprint) ([][]stashbox.Scene, error) {
	f.printCalls = append(f.printCalls, len(files))
	out := make([][]stashbox.Scene, len(files))
	for i, file := range files {
		if scene, ok := f.byPrints[file[0].Hash]; ok {
			out[i] = append([]stashbox.Scene{scene}, f.sharingPrints[file[0].Hash]...)
		}
	}
	return out, nil
}

func (*fakeServer) FindPerformer(context.Context, string) (stashbox.Performer, error) {
	return stashbox.Performer{}, stashbox.ErrNotFound
}

func (f *fakeServer) SearchPerformers(context.Context, string, int) ([]stashbox.Performer, error) {
	return nil, nil
}

func (f *fakeServer) FindStudio(context.Context, string) (stashbox.Studio, error) {
	return stashbox.Studio{}, stashbox.ErrNotFound
}

func (f *fakeServer) ScenesOf(_ context.Context, filter stashbox.SceneFilter, _, _ int) ([]stashbox.Scene, error) {
	f.asked = append(f.asked, "of:"+filter.PerformerID+filter.StudioID)
	return f.scenes, nil
}

type fakeWhisparr struct {
	scenes   []whisparr.Scene
	sites    []whisparr.Site
	pages    []whisparr.ItemPage
	javPages []whisparr.ItemPage
	// prints answers a fingerprint lookup by source.
	prints map[string][]whisparr.FingerprintResult
}

func (f fakeWhisparr) LookupFingerprints(_ context.Context, source string, _ []whisparr.FileFingerprint) ([]whisparr.FingerprintResult, error) {
	return f.prints[source], nil
}

func (f fakeWhisparr) SearchScenes(context.Context, string) ([]whisparr.Scene, error) {
	return f.scenes, nil
}

func (f fakeWhisparr) SearchSites(context.Context, string) ([]whisparr.Site, error) {
	return f.sites, nil
}

func (f fakeWhisparr) CatalogPage(_ context.Context, _ whisparr.Source, _ whisparr.Subject, _, cursor string) (whisparr.ItemPage, error) {
	return f.page(f.pages, cursor)
}

func (f fakeWhisparr) JavPage(_ context.Context, _ whisparr.Subject, _, cursor string) (whisparr.ItemPage, error) {
	return f.page(f.javPages, cursor)
}

// page answers the page a cursor names: "" the first, "n" the nth.
func (f fakeWhisparr) page(pages []whisparr.ItemPage, cursor string) (whisparr.ItemPage, error) {
	at, _ := strconv.Atoi(cursor)
	if at >= len(pages) {
		return whisparr.ItemPage{}, nil
	}
	return pages[at], nil
}

func stashScene() stashbox.Scene {
	return stashbox.Scene{
		ID: "sb-1", Title: "Class Two", Details: "A lesson.", ReleaseDate: "2020-05-14", Duration: 600, Code: "E1",
		Studio:     &stashbox.Studio{ID: "st-1", Name: "Night Studio", Parent: &stashbox.Studio{ID: "st-0", Name: "Night Network"}},
		Tags:       []stashbox.Tag{{Name: "Teacher"}},
		Performers: []stashbox.Appearance{{As: "Kiky", Performer: stashbox.Performer{ID: "p-1", Name: "Ada Vale", Gender: "FEMALE"}}},
	}
}

func whisparrScene() whisparr.Scene {
	return whisparr.Scene{
		Title: "Class Two", ReleaseDate: "2020-05-14", Duration: 10, ForeignGUID: "tp-1", Genres: []string{"Teacher", "Blowjob"},
		Credits: []whisparr.Credit{{Name: "Kiky", ForeignGUID: "tp-p1", Gender: "Female"}},
	}
}

func TestFetchForTakesTheFirstSourcesFieldsAndFillsWhatItLacksFromTheNext(t *testing.T) {
	service := Service{
		Whisparr: fakeWhisparr{scenes: []whisparr.Scene{whisparrScene()}},
		Servers:  map[string]Server{ProviderStashDB: &fakeServer{scenes: []stashbox.Scene{stashScene()}}},
		Sources:  []string{"wikidata", "whisparr", ProviderStashDB},
	}
	scene, err := service.FetchFor(t.Context(), 0, IDs{}, Hint{Title: "Class Two", Date: "2020-05-14"})
	if err != nil {
		t.Fatal(err)
	}
	if scene.IDs != (IDs{StashDB: "sb-1", ThePornDB: "tp-1"}) {
		t.Errorf("ids = %+v, want both servers' ids", scene.IDs)
	}
	if scene.Studio != "Night Studio" || scene.Network != "Night Network" || scene.Overview != "A lesson." || scene.Code != "E1" {
		t.Errorf("scene = %+v, want what only StashDB holds filled in", scene)
	}
	if want := []string{"Kiky"}; !reflect.DeepEqual(scene.Performers(), want) {
		t.Errorf("performers = %v, want Whisparr's credits only (%v)", scene.Performers(), want)
	}
	if want := []string{"Teacher", "Blowjob"}; !reflect.DeepEqual(scene.Tags, want) {
		t.Errorf("tags = %v, want %v", scene.Tags, want)
	}
}

// Whisparr's server names a scene's site by number only; the studio the file sits under tells which site that is.
func TestFetchForNamesWhisparrsSiteByTheNumberFoundUnderTheFilesStudio(t *testing.T) {
	scene := whisparrScene()
	scene.SiteID = 7
	service := Service{
		Whisparr: fakeWhisparr{scenes: []whisparr.Scene{scene}, sites: []whisparr.Site{{ForeignID: 3, Title: "Other Studio"}, {ForeignID: 7, Title: "Night Studio", Network: "Night Network"}}},
		Sources:  []string{sourceWhisparr},
	}
	got, err := service.FetchFor(t.Context(), 0, IDs{}, Hint{Title: "Class Two", Studio: "night studio", Date: "2020-05-14"})
	if err != nil || got.Studio != "Night Studio" || got.Network != "Night Network" {
		t.Errorf("scene = %q of %q, %v; want Night Studio of Night Network", got.Studio, got.Network, err)
	}
}

func TestFetchForRefusesAnotherScenesAnswer(t *testing.T) {
	other := stashScene()
	other.Title, other.ReleaseDate = "Another Night", "2019-01-01"
	service := Service{Servers: map[string]Server{ProviderStashDB: &fakeServer{scenes: []stashbox.Scene{other}}}, Sources: []string{ProviderStashDB}}
	if _, err := service.FetchFor(t.Context(), 0, IDs{}, Hint{Title: "Class Two", Date: "2020-05-14"}); !errors.Is(err, ErrNoSource) {
		t.Errorf("err = %v, want ErrNoSource", err)
	}
}

func TestByFingerprintTakesAServersOnlyScene(t *testing.T) {
	server := &fakeServer{byPrints: map[string]stashbox.Scene{"abc": stashScene()}}
	service := Service{Servers: map[string]Server{ProviderStashDB: server}, Sources: []string{ProviderStashDB}}
	scene, found := sceneOfHash(service.ByFingerprints(t.Context(), 0, []string{"abc"})["abc"], parseadult.Info{}, nil)
	if !found || scene.IDs.StashDB != "sb-1" {
		t.Errorf("found = %v, scene = %+v", found, scene)
	}
	if _, found := service.ByFingerprints(t.Context(), 0, []string{"zzz"})["zzz"]; found {
		t.Error("an unknown hash identified a scene")
	}
}

func TestPickCandidateTakesTheOneSceneOfThatTitleAndDay(t *testing.T) {
	candidates := []Candidate{
		{IDs: IDs{StashDB: "a"}, Title: "Class Two", Date: "2019-02-02"},
		{IDs: IDs{StashDB: "b"}, Title: "Class Two", Date: "2020-05-14"},
		{IDs: IDs{StashDB: "c"}, Title: "Something Else", Date: "2020-05-14"},
	}
	pick, _, ok := pickCandidate(candidates, parseadult.Info{Title: "Class Two", Date: "2020-05-14"})
	if !ok || pick.IDs.StashDB != "b" {
		t.Errorf("pick = %+v, %v; want b", pick, ok)
	}
	if _, _, ok := pickCandidate(candidates[:1], parseadult.Info{Title: "Class Two", Date: "2020-05-14"}); ok {
		t.Error("a scene of another day was taken")
	}
	twice := []Candidate{{IDs: IDs{StashDB: "x"}, Title: "Class Two", Date: "2020-05-14"}, {IDs: IDs{ThePornDB: "y"}, Title: "Class Two", Date: "2020-05-14"}}
	if pick, _, ok := pickCandidate(twice, parseadult.Info{Title: "Class Two", Date: "2020-05-14"}); !ok || pick.IDs.StashDB != "x" {
		t.Errorf("one scene listed twice: pick = %+v, %v; want the first", pick, ok)
	}
	two := []Candidate{{Title: "Class Two"}, {Title: "Class Two"}}
	if _, _, ok := pickCandidate(two, parseadult.Info{Title: "Class Two"}); ok {
		t.Error("two equal hits with no day to tell them apart were guessed")
	}
	suffixed, _, ok := pickCandidate([]Candidate{{IDs: IDs{StashDB: "d"}, Title: "Class Two", Date: "2020-05-14"}}, parseadult.Info{Title: "Class Two - Scene 3", Date: "2020-05-14"})
	if !ok || suffixed.IDs.StashDB != "d" {
		t.Errorf("a scene number after the title kept the scene from matching: %+v, %v", suffixed, ok)
	}
}

func TestToWriteStoresStudioPerformersAndTheReleaseDay(t *testing.T) {
	scene := FromStashBox(ProviderStashDB, stashScene())
	write := ToWrite(scene, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	if write.Network != "Night Studio" || write.OrganisationKind != "studio" || len(write.MoreNetworks) != 2 ||
		write.MoreNetworks[0].ExternalID != "st-1" || write.MoreNetworks[0].Provider != "stashdb:studio" || write.MoreNetworks[1].Name != "Night Network" || write.MoreNetworks[1].ExternalID != "st-0" {
		t.Errorf("studio = %q (%s), more = %+v", write.Network, write.OrganisationKind, write.MoreNetworks)
	}
	if len(write.Credits) != 1 || write.Credits[0].Provider != "stashdb:performer" || write.Credits[0].ExternalID != "p-1" || write.Credits[0].Role != RolePerformer || write.Credits[0].Character != "Kiky" {
		t.Errorf("credits = %+v", write.Credits)
	}
	if len(write.Dates) != 1 || write.Dates[0].Date != "2020-05-14" || *write.RuntimeMs != 600_000 {
		t.Errorf("dates = %+v, runtime = %v", write.Dates, write.RuntimeMs)
	}
	future := FromStashBox(ProviderStashDB, stashScene())
	future.Date = "2030-01-01"
	if future.StatusOn(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) != StatusAnnounced {
		t.Error("a scene dated in the future is announced")
	}
}

func TestNamingRendersTheStudioFolderAndTheSceneBelowIt(t *testing.T) {
	facts := FileNaming{Studio: "Night Studio", Title: "Class Two", Date: "2020-05-14", Performers: []string{"Ada Vale", "Bo Lane"}}
	got, _, err := NamingFor(nil).RenderScene(facts, "x.mp4")
	if want := "Night Studio/Class Two (2020-05-14)/[Night Studio] Class Two (2020-05-14).mp4"; err != nil || got != want {
		t.Errorf("default = %q, %v; want %q", got, err, want)
	}
	facts.Network = "Night Network"
	got, _, err = NamingFor(nil).RenderScene(facts, "x.mp4")
	if want := "Night Network/Night Studio/Class Two (2020-05-14)/[Night Studio] Class Two (2020-05-14).mp4"; err != nil || got != want {
		t.Errorf("with a network = %q, %v; want %q", got, err, want)
	}
	facts.Network = ""
	profile := DefaultNamingProfile()
	profile.Formats = map[string]string{SlotStudioFolder: "{Studio Name}", SlotStandardScene: "{Studio Name} - {Release Date} - {Performer Names} - {Scene Title}"}
	preset := NamingFor(&profile)
	got, _, err = preset.RenderScene(facts, "x.mp4")
	if want := "Night Studio/Night Studio - 2020-05-14 - Ada Vale, Bo Lane - Class Two.mp4"; err != nil || got != want {
		t.Errorf("with performers = %q, %v; want %q", got, err, want)
	}
	unknown, _, _ := NamingFor(nil).RenderScene(FileNaming{Title: "Lone"}, "x.mp4")
	if want := "Unknown Studio/Lone/[Unknown Studio] Lone.mp4"; unknown != want {
		t.Errorf("no studio = %q, want %q", unknown, want)
	}
}

func TestPerformerDetailsGivesTheColumnsAndThePageFacts(t *testing.T) {
	identity, extras := PerformerDetails(stashbox.Performer{
		Name: "Ada Vale", Gender: "TRANSGENDER_FEMALE", Country: "CZ", BirthDate: "1990-04-03", Aliases: []string{"Kiky"}, Ethnicity: "CAUCASIAN",
		HairColor: "BLACK", Height: 165, BandSize: 34, CupSize: "D", WaistSize: 24, CareerStartYear: 2005, BreastType: "NATURAL",
		Tattoos:    []stashbox.BodyModification{{Location: "Left wrist", Description: "script"}},
		URLs:       []stashbox.Link{{URL: "https://www.example.org/ada", Type: "INSTAGRAM"}, {URL: "https://www.site.test/a"}},
		Images:     []stashbox.Image{{URL: "https://img/1"}, {URL: "https://img/2"}},
		SceneCount: 7,
	})
	if identity.Gender != "Trans woman" || identity.Country != "CZ" || identity.Born != "1990-04-03" || identity.ImageURL != "https://img/1" || identity.Kind != "Performer" {
		t.Errorf("identity = %+v", identity)
	}
	want := []library.PersonFact{
		{Label: "Ethnicity", Value: "Caucasian"}, {Label: "Hair colour", Value: "Black"}, {Label: "Height", Value: "165 cm"},
		{Label: "Measurements", Value: "34D-24-?"}, {Label: "Breasts", Value: "Natural"}, {Label: "Career", Value: "2005 - present"},
		{Label: "Tattoos", Value: "Left wrist: script"}, {Label: "Scenes on the server", Value: "7"},
	}
	if !reflect.DeepEqual(extras.Facts, want) {
		t.Errorf("facts = %+v, want %+v", extras.Facts, want)
	}
	if len(extras.Links) != 2 || extras.Links[0].Label != "Instagram" || extras.Links[1].Label != "site.test" || len(extras.Images) != 2 {
		t.Errorf("links = %+v, images = %v", extras.Links, extras.Images)
	}
}

type fakeIDs struct{ ids map[string]string }

func (f fakeIDs) ExternalIDFor(_ context.Context, _ int64, provider string) (string, bool, error) {
	id, ok := f.ids[provider]
	return id, ok, nil
}

func (fakeIDs) Name(context.Context, int64) (string, error) { return "Ada Vale", nil }

func (f fakeIDs) OrganisationExternalID(_ context.Context, _ int64, provider string) (string, bool, error) {
	return f.ExternalIDFor(context.Background(), 0, provider)
}

func TestFollowListsTheWholeCatalogAndKeepsOldScenesUnmonitoredUnlessItAsksForTheBackCatalogue(t *testing.T) {
	old, fresh, future := stashScene(), stashScene(), stashScene()
	old.ID, old.ReleaseDate = "old", "2015-01-01"
	fresh.ID, fresh.ReleaseDate = "fresh", "2026-10-30"
	future.ID, future.ReleaseDate = "future", "2027-01-01"
	server := &fakeServer{scenes: []stashbox.Scene{future, fresh, old}}
	following := Following{
		Service: Service{Servers: map[string]Server{ProviderStashDB: server}},
		People:  fakeIDs{ids: map[string]string{"stashdb:performer": "p-1"}},
		Now:     func() time.Time { return time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC) },
		Held:    func(context.Context, IDs) (int64, bool) { return 0, false },
	}
	follow := media.Follow{SubjectType: "person", SubjectID: 1, CreatedAt: time.Date(2026, 10, 25, 0, 0, 0, 0, time.UTC).Unix()}
	got, err := following.FollowCandidates(t.Context(), follow)
	if err != nil || len(got) != 2 || got[0].ExternalID != "fresh" || got[0].Unmonitored || got[1].ExternalID != "old" || !got[1].Unmonitored || got[0].Role != RolePerformer {
		t.Fatalf("catalog = %+v, %v; want fresh monitored and old kept unmonitored, the unreleased one left out", got, err)
	}
	if want := []string{"of:p-1"}; !reflect.DeepEqual(server.asked, want) {
		t.Errorf("asked %v, want %v", server.asked, want)
	}
	follow.BackCatalogue = true
	got, _ = following.FollowCandidates(t.Context(), follow)
	if len(got) != 2 || got[0].Unmonitored || got[1].Unmonitored {
		t.Errorf("back catalogue = %+v, want both monitored", got)
	}
	if limit := following.FollowLimit(follow); limit != followBatch {
		t.Errorf("limit = %d", limit)
	}
}

func TestWalkUnitesEverySourceIntoOneCatalogWithLanes(t *testing.T) {
	both := stashScene()
	both.ID, both.Title, both.ReleaseDate = "sb-shared", "Shared Night", "2020-05-14"
	stashOnly := stashScene()
	stashOnly.ID, stashOnly.Title, stashOnly.ReleaseDate = "sb-only", "Stash Only", "2021-01-01"
	whisparrItems := whisparr.ItemPage{Total: 4, Items: []whisparr.Item{
		{ItemType: "Scene", Title: "Shared Night", ReleaseDate: "2020-05-14", ForeignIDs: whisparr.ForeignIDs{StashID: "sb-shared", TpdbID: "tp-shared"}},
		{ItemType: "Scene", Title: "Tpdb Only", ReleaseDate: "2019-02-02", ForeignIDs: whisparr.ForeignIDs{TpdbID: "tp-only"}},
		{ItemType: "Scene", Title: "Undated Night", ReleaseDate: "1970-01-01", ForeignIDs: whisparr.ForeignIDs{TpdbID: "tp-undated"}},
	}}
	javItems := whisparr.ItemPage{Items: []whisparr.Item{{ItemType: "Jav", Title: "Code Title", Code: "ABC-123", ForeignIDs: whisparr.ForeignIDs{TpdbID: "jav-1"}}}}
	film := theporndb.Movie{ID: "m-1", Title: "Big Film", Date: "2017-03-13", Type: "Movie"}
	sameScene := theporndb.Movie{ID: "tp-only", Title: "Tpdb Only", Date: "2019-02-02", Type: "Scene"}
	service := Service{
		Servers:  map[string]Server{ProviderStashDB: &fakeServer{scenes: []stashbox.Scene{both, stashOnly}}},
		Whisparr: fakeWhisparr{pages: []whisparr.ItemPage{whisparrItems}, javPages: []whisparr.ItemPage{javItems}},
		Movies:   fakeMovies{lists: map[theporndb.Kind][]theporndb.Movie{theporndb.KindMovies: {film}, theporndb.KindScenes: {sameScene}}},
	}
	walked := SubjectCatalog{Service: service}.Walk(t.Context(), CatalogSubject{Performer: true, IDs: map[string]string{ProviderStashDB: "p-1", ProviderThePornDB: "tp-p"}})
	if !walked.Complete {
		t.Errorf("walk incomplete")
	}
	titles := map[string]Lane{}
	for _, entry := range walked.Entries {
		titles[entry.Scene.Title] = entry.Lane
	}
	want := map[string]Lane{"Shared Night": LaneScenes, "Stash Only": LaneScenes, "Tpdb Only": LaneScenes, "Undated Night": LaneScenes, "Code Title": LaneJav, "Big Film": LaneMovies}
	if !reflect.DeepEqual(titles, want) || len(walked.Entries) != 6 {
		t.Errorf("entries = %v (%d), want %v", titles, len(walked.Entries), want)
	}
	for _, entry := range walked.Entries {
		if entry.Scene.Title == "Shared Night" && (entry.Scene.IDs.StashDB != "sb-shared" || entry.Scene.IDs.ThePornDB != "tp-shared") {
			t.Errorf("the shared scene carries %+v, want both servers' ids", entry.Scene.IDs)
		}
		if entry.Scene.Title == "Undated Night" && entry.Scene.Date != "" {
			t.Errorf("placeholder day kept: %q", entry.Scene.Date)
		}
	}
	if counts := walked.Counts(); counts[LaneScenes] != 4 || counts[LaneMovies] != 1 || counts[LaneJav] != 1 {
		t.Errorf("counts = %v", counts)
	}
}

func TestUnionMatchesByStudioDayAndTitleWhenNoIdIsShared(t *testing.T) {
	first := CatalogEntry{Lane: LaneScenes, Scene: Scene{IDs: IDs{StashDB: "a"}, Title: "Night Class!", Date: "2020-05-14", Studio: "Night Studio"}}
	second := CatalogEntry{Lane: LaneScenes, Scene: Scene{IDs: IDs{ThePornDB: "b"}, Title: "night class", Date: "2020-05-14", Studio: "night studio"}}
	other := CatalogEntry{Lane: LaneScenes, Scene: Scene{IDs: IDs{ThePornDB: "c"}, Title: "night class", Date: "2020-05-15", Studio: "night studio"}}
	got := UnionEntries([]CatalogEntry{first, second, other})
	if len(got) != 2 || got[0].Scene.IDs != (IDs{StashDB: "a", ThePornDB: "b"}) || got[1].Scene.IDs.ThePornDB != "c" {
		t.Errorf("union = %+v", got)
	}
}

type performerServer struct{ *fakeServer }

func (performerServer) FindPerformer(_ context.Context, id string) (stashbox.Performer, error) {
	return stashbox.Performer{
		ID: id, Name: "Ada Vale", Gender: "FEMALE", Height: 170,
		URLs: []stashbox.Link{{URL: "https://www.wikidata.org/wiki/Q42"}},
	}, nil
}

type peopleRecorder struct {
	identity  library.PersonIdentity
	extras    library.PersonExtras
	biography string
	refreshed []int64
}

func (r *peopleRecorder) DueForDetails(context.Context, string, string, time.Time, int) ([]int64, error) {
	return []int64{7}, nil
}

func (r *peopleRecorder) ExternalIDFor(_ context.Context, _ int64, provider string) (string, bool, error) {
	return "p-1", provider == "stashdb:performer", nil
}

func (r *peopleRecorder) BackfillDetails(_ context.Context, _ int64, identity library.PersonIdentity) error {
	r.identity = identity
	return nil
}

func (r *peopleRecorder) SetExtras(_ context.Context, _ int64, extras library.PersonExtras) error {
	r.extras = extras
	return nil
}

func (r *peopleRecorder) SetBiography(_ context.Context, _ int64, biography string) error {
	r.biography = biography
	return nil
}

func (r *peopleRecorder) RecordRefresh(_ context.Context, personID, _ int64) error {
	r.refreshed = append(r.refreshed, personID)
	return nil
}

type fakeWikidata struct{}

func (fakeWikidata) Biography(_ context.Context, qid string) (wikidata.Biography, error) {
	return wikidata.Biography{Extract: "Wikipedia's lead for " + qid}, nil
}

func TestThePerformersSweepFillsThePageAndTakesTheBiographyFromTheLinkedWikidataItem(t *testing.T) {
	people := &peopleRecorder{}
	sweep := Performers{
		Service:  Service{Servers: map[string]Server{ProviderStashDB: performerServer{&fakeServer{}}}},
		People:   people,
		Wikidata: fakeWikidata{},
		Clock:    clock.NewFakeAtEpoch(),
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	if err := sweep.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if people.identity.Name != "Ada Vale" || people.identity.Gender != "Female" || len(people.extras.Facts) != 1 || people.extras.Facts[0].Value != "170 cm" {
		t.Errorf("identity = %+v, extras = %+v", people.identity, people.extras)
	}
	if people.biography != "Wikipedia's lead for Q42" {
		t.Errorf("biography = %q", people.biography)
	}
	if !reflect.DeepEqual(people.refreshed, []int64{7}) {
		t.Errorf("refreshed = %v", people.refreshed)
	}
}

type fakePeopleStore struct {
	resolved    []library.PersonLink
	subscribed  []library.SubscriptionRequest
	backfilled  []library.PersonIdentity
	extrasKept  []library.PersonExtras
	heldPersons map[string]int64
}

func (f *fakePeopleStore) FindByExternalID(_ context.Context, provider, id string) (int64, bool, error) {
	person, held := f.heldPersons[provider+"|"+id]
	return person, held, nil
}

func (f *fakePeopleStore) ResolvePerson(_ context.Context, _ time.Time, link library.PersonLink) (int64, error) {
	f.resolved = append(f.resolved, link)
	return 42, nil
}

func (f *fakePeopleStore) BackfillDetails(_ context.Context, _ int64, identity library.PersonIdentity) error {
	f.backfilled = append(f.backfilled, identity)
	return nil
}

func (f *fakePeopleStore) SetExtras(_ context.Context, _ int64, extras library.PersonExtras) error {
	f.extrasKept = append(f.extrasKept, extras)
	return nil
}

func (f *fakePeopleStore) Subscribe(_ context.Context, _ time.Time, _, _ int64, request library.SubscriptionRequest) (int64, error) {
	f.subscribed = append(f.subscribed, request)
	return 7, nil
}

type searchingServer struct{ performerServer }

func (searchingServer) SearchPerformers(context.Context, string, int) ([]stashbox.Performer, error) {
	return []stashbox.Performer{{ID: "p-1", Name: "Ada Vale", Country: "CZ", BirthDate: "1990-04-03", SceneCount: 12}, {ID: "p-2", Name: "Ada Old", MergedIntoID: "p-1"}}, nil
}

func TestAddingAPerformerMakesThePersonWithTheirDetailsAndFollowsThemWhenMonitored(t *testing.T) {
	people := &fakePeopleStore{heldPersons: map[string]int64{"stashdb:performer|p-1": 9}}
	service := Service{Servers: map[string]Server{ProviderStashDB: searchingServer{performerServer{&fakeServer{}}}}, Sources: []string{ProviderStashDB}}
	adds := PerformerAdds{People: people, Now: func() time.Time { return time.Unix(100, 0) }}
	found, err := adds.Lookup(t.Context(), service, media.AddLookup{CategoryID: 1, Kind: KindPerformer, Query: "ada", Limit: 5})
	if err != nil || len(found) != 1 {
		t.Fatalf("found = %+v, %v; want the one performer a merged duplicate does not add", found, err)
	}
	if got := found[0]; got.Provider != "stashdb:performer" || got.Title != "Ada Vale" || got.Subtitle != "CZ - 12 scenes" || got.Year != 1990 || got.LibraryID != 9 {
		t.Errorf("candidate = %+v", got)
	}
	result, err := adds.Add(t.Context(), service, 1, media.AddRequest{Kind: KindPerformer, Provider: "stashdb:performer", ExternalID: "p-1", Monitored: true, UserID: 3})
	if err != nil || result.PersonID != 42 || result.Kind != KindPerformer {
		t.Fatalf("result = %+v, %v", result, err)
	}
	if len(people.resolved) != 1 || people.resolved[0].Provider != "stashdb:performer" || people.resolved[0].ExternalID != "p-1" || len(people.extrasKept) != 1 {
		t.Errorf("resolved = %+v, extras = %+v", people.resolved, people.extrasKept)
	}
	if len(people.subscribed) != 1 || !people.subscribed[0].MonitorBackCatalogue || people.subscribed[0].CategoryID != 1 || people.subscribed[0].Roles[0] != RolePerformer {
		t.Errorf("subscribed = %+v", people.subscribed)
	}
	if _, err := adds.Add(t.Context(), service, 1, media.AddRequest{Kind: KindPerformer, Provider: "tmdb", ExternalID: "1"}); !errors.Is(err, media.ErrInvalidAdd) {
		t.Errorf("a provider that is no performer's: err = %v", err)
	}
}

// A pull from an *Arr names each performer and studio itself: the server is not asked (here it knows none of them), the
// follow is made, and the details are left for the performers sweep.
func TestAnArrPullLinksAPerformerAndAStudioWithoutAskingTheServer(t *testing.T) {
	people := &fakePeopleStore{}
	service := Service{Servers: map[string]Server{ProviderStashDB: &fakeServer{}}, Sources: []string{ProviderStashDB}}
	adds := PerformerAdds{People: people, Now: func() time.Time { return time.Unix(100, 0) }}
	request := media.AddRequest{Kind: KindPerformer, Provider: "stashdb:performer", ExternalID: "p-9", Monitored: true, Fallback: &media.Fallback{Title: " Ada Vale "}}
	if result, err := adds.Add(t.Context(), service, 1, request); err != nil || result.PersonID != 42 {
		t.Fatalf("result = %+v, %v; want the performer linked although the server knows nobody", result, err)
	}
	wantLink := library.PersonLink{Provider: "stashdb:performer", ExternalID: "p-9", Person: library.PersonIdentity{Name: "Ada Vale", Kind: "Performer"}}
	if !reflect.DeepEqual(people.resolved, []library.PersonLink{wantLink}) || len(people.backfilled) != 0 || len(people.extrasKept) != 0 || len(people.subscribed) != 1 {
		t.Errorf("resolved = %+v, backfilled = %+v, extras = %+v, subscribed = %+v", people.resolved, people.backfilled, people.extrasKept, people.subscribed)
	}
	request.Fallback = nil
	if _, err := adds.Add(t.Context(), service, 1, request); !errors.Is(err, media.ErrInvalidAdd) {
		t.Errorf("without a name the server is asked: err = %v", err)
	}

	organisations := &fakeOrganisations{}
	studios := StudioAdds{Organisations: organisations, Follows: organisations, Now: func() time.Time { return time.Unix(100, 0) }}
	studio := media.AddRequest{Kind: KindStudio, Provider: "stashdb:studio", ExternalID: "s-9", Monitored: true, Fallback: &media.Fallback{Title: "Example Studio"}}
	if _, err := studios.Add(t.Context(), service, 1, studio); err != nil || len(organisations.links) != 1 || organisations.links[0].Name != "Example Studio" || organisations.follows != 1 {
		t.Errorf("links = %+v, follows = %d, err = %v", organisations.links, organisations.follows, err)
	}
}

type fakeOrganisations struct {
	links   []library.OrganisationLink
	follows int
}

func (f *fakeOrganisations) Resolve(_ context.Context, link library.OrganisationLink) (int64, bool, error) {
	f.links = append(f.links, link)
	return 5, true, nil
}

func (f *fakeOrganisations) Follow(context.Context, time.Time, library.Subject, int64, library.FollowRequest) (library.Subscription, error) {
	f.follows++
	return library.Subscription{}, nil
}

type fakeMovies struct {
	films []theporndb.Movie
	// lists are the REST lists by kind, one page each.
	lists      map[theporndb.Kind][]theporndb.Movie
	performers []theporndb.PerformerHit
}

func (f fakeMovies) Catalog(_ context.Context, kind theporndb.Kind, _ theporndb.CatalogFilter, page int) (theporndb.CatalogPage, error) {
	if page > 1 {
		return theporndb.CatalogPage{LastPage: 1}, nil
	}
	return theporndb.CatalogPage{Items: f.lists[kind], LastPage: 1, Total: len(f.lists[kind])}, nil
}

func (fakeMovies) Jav(context.Context, string) (theporndb.Movie, error) {
	return theporndb.Movie{}, theporndb.ErrNotFound
}

func (f fakeMovies) SearchPerformers(context.Context, string, int) ([]theporndb.PerformerHit, error) {
	return f.performers, nil
}

func (fakeMovies) PerformerNumber(context.Context, string) (int, error) { return 7, nil }

func (fakeMovies) SiteNumber(context.Context, string) (int, error) { return 8, nil }

func (fakeMovies) Configured() bool { return true }

func (f fakeMovies) SearchMovies(context.Context, string, int) ([]theporndb.Movie, error) {
	return f.films, nil
}

func (f fakeMovies) Movie(_ context.Context, id string) (theporndb.Movie, error) {
	for _, film := range f.films {
		if film.ID == id {
			return film, nil
		}
	}
	return theporndb.Movie{}, theporndb.ErrNotFound
}

func TestAFilmThePornDBHoldsIsFoundByNameAndThenByItsId(t *testing.T) {
	film := theporndb.Movie{ID: "m-1", Title: "Big Film Vol. 3", Date: "2017-03-13", Duration: 7980,
		Site: &theporndb.Site{UUID: "s-1", Name: "Night Label", Network: &struct {
			UUID string `json:"uuid"`
			Name string `json:"name"`
		}{UUID: "n-1", Name: "Night Network"}},
		Performers: []theporndb.Performer{{ID: "site-p", Name: "Ada V.", Parent: &struct {
			ID    string          `json:"id"`
			Name  string          `json:"name"`
			Image string          `json:"image"`
			Extra theporndb.Extra `json:"extra"`
		}{ID: "p-1", Name: "Ada Vale"}}}}
	service := Service{
		Servers: map[string]Server{ProviderThePornDB: &fakeServer{}}, Movies: fakeMovies{films: []theporndb.Movie{film}},
		Sources: []string{ProviderThePornDB},
	}
	scene, err := service.FetchFor(t.Context(), 0, IDs{}, Hint{Title: "Big Film Vol 3", Studio: "Night Label"})
	if err != nil {
		t.Fatal(err)
	}
	if scene.IDs.ThePornDB != "m-1" || scene.Studio != "Night Label" || scene.Network != "Night Network" || scene.DurationSec != 7980 || scene.Year != 2017 {
		t.Errorf("scene = %+v", scene)
	}
	if scene.Credits[0].ExternalID != "p-1" || scene.Credits[0].Name != "Ada Vale" {
		t.Errorf("credits = %+v, want the canonical performer", scene.Credits)
	}
	again, err := service.FetchFor(t.Context(), 0, IDs{ThePornDB: "m-1"}, Hint{})
	if err != nil || again.Title != "Big Film Vol. 3" {
		t.Errorf("by id: %+v, %v", again, err)
	}
	found, err := service.Search(t.Context(), 0, Query{Title: "big film"}, 5)
	if err != nil || len(found) != 1 || found[0].IDs.ThePornDB != "m-1" {
		t.Errorf("search = %+v, %v", found, err)
	}
}

func TestSearchAsksEveryProviderSoAFilmOnlyThePornDBHoldsIsStillFound(t *testing.T) {
	unrelated := stashScene()
	unrelated.Title = "Something Else Entirely"
	film := theporndb.Movie{ID: "m-9", Title: "Big Film Vol. 3", Date: "2017-03-13"}
	service := Service{
		Servers: map[string]Server{ProviderStashDB: &fakeServer{scenes: []stashbox.Scene{unrelated}}, ProviderThePornDB: &fakeServer{}},
		Movies:  fakeMovies{films: []theporndb.Movie{film}}, Sources: []string{ProviderStashDB, ProviderThePornDB},
	}
	found, err := service.Search(t.Context(), 0, Query{Title: "big film vol 3"}, 10)
	if err != nil || len(found) != 2 {
		t.Fatalf("found = %+v, %v; want StashDB's unrelated hit and the film", found, err)
	}
	pick, _, ok := pickCandidate(found, parseadult.Info{Title: "Big Film Vol. 3", Year: 2017})
	if !ok || pick.IDs.ThePornDB != "m-9" {
		t.Errorf("pick = %+v, %v; want the film", pick, ok)
	}
}

func TestPickCandidateBreaksATieOfEqualTitlesByYearAndStudio(t *testing.T) {
	hits := []Candidate{
		{IDs: IDs{ThePornDB: "t"}, Title: "Well Worth the Wait", Studio: "Other Studio", Year: 2023},
		{IDs: IDs{StashDB: "a"}, Title: "Well Worth the Wait", Studio: "Devil's Film", Year: 2019},
		{IDs: IDs{StashDB: "b"}, Title: "Well Worth the Wait", Studio: "Devil's Film", Year: 2023},
	}
	pick, _, ok := pickCandidate(hits, parseadult.Info{Title: "Well Worth the Wait", Studio: "Devils Film", Year: 2023})
	if !ok || pick.IDs.StashDB != "b" {
		t.Errorf("pick = %+v, %v; want b", pick, ok)
	}
	if _, _, ok := pickCandidate(hits, parseadult.Info{Title: "Well Worth the Wait", Studio: "Devils Film", Year: 2021}); ok {
		t.Error("a year no hit has was guessed")
	}
	if _, _, ok := pickCandidate(hits, parseadult.Info{Title: "Well Worth the Wait", Year: 2023}); ok {
		t.Error("two hits of one year with no studio to tell them apart were guessed")
	}
}

func TestPickCandidateBridgesADayOrTwoOnlyForAnIdenticalTitle(t *testing.T) {
	hit := []Candidate{{IDs: IDs{StashDB: "a"}, Title: "Class Two", Date: "2020-07-31"}}
	pick, confidence, ok := pickCandidate(hit, parseadult.Info{Title: "Class Two", Date: "2020-08-01"})
	if !ok || pick.IDs.StashDB != "a" || confidence != model.FolderLooseMatch {
		t.Errorf("a day off: %+v, %v, %v; want a at the loose confidence", pick, confidence, ok)
	}
	if _, _, ok := pickCandidate(hit, parseadult.Info{Title: "Class Two", Date: "2020-08-03"}); ok {
		t.Error("three days off was bridged")
	}
	if _, _, ok := pickCandidate(hit, parseadult.Info{Title: "Class Two - Scene 3", Date: "2020-08-01"}); ok {
		t.Error("a day off was bridged for a title that only contains the other")
	}
}

func TestTitleMatchesReadsAFileTitleCutShortByTheNameLimit(t *testing.T) {
	full := "She is always happy when she gets two cocks at the same time"
	if !titleMatches(full, "She is always happy when she gets two co...", true) {
		t.Error("a cut title did not match its scene on the same day")
	}
	if titleMatches(full, "She is always happy when she gets two co...", false) {
		t.Error("a cut title matched without the day")
	}
}

func TestPickCandidateReadsPastABonusPrefix(t *testing.T) {
	hit := []Candidate{{IDs: IDs{StashDB: "a"}, Title: "BONUS-Class Two", Date: "2020-08-01"}}
	if pick, _, ok := pickCandidate(hit, parseadult.Info{Title: "Class Two", Date: "2020-08-01"}); !ok || pick.IDs.StashDB != "a" {
		t.Errorf("pick = %+v, %v; want the bonus entry", pick, ok)
	}
}

// A batch's hashes go to a server in one query, and a later server hears only what the earlier did not know.
func TestByFingerprintsAsksOnceForABatch(t *testing.T) {
	first := &fakeServer{byPrints: map[string]stashbox.Scene{"abc": stashScene()}}
	second := &fakeServer{byPrints: map[string]stashbox.Scene{"def": stashScene()}}
	service := Service{Servers: map[string]Server{ProviderStashDB: first, ProviderThePornDB: second}, Sources: []string{ProviderStashDB, ProviderThePornDB}}
	found := service.ByFingerprints(t.Context(), 0, []string{"abc", "def", "", "abc"})
	if len(found) != 2 {
		t.Fatalf("found = %+v, want both", found)
	}
	if !slices.Equal(first.printCalls, []int{2}) || !slices.Equal(second.printCalls, []int{1}) {
		t.Errorf("queries = %v then %v, want one of 2 then one of 1", first.printCalls, second.printCalls)
	}
}

// A hash two scenes share goes to the one the file's name agrees with, and a later server's single hit does not settle it.
func TestASharedFingerprintIsDecidedByTheName(t *testing.T) {
	later := stashScene()
	later.ID, later.Title, later.ReleaseDate = "sb-later", "Class Nine", "2021-03-03"
	named := stashScene()
	named.ID, named.Title, named.ReleaseDate = "sb-named", "Class Two", "2020-05-14"
	first := &fakeServer{byPrints: map[string]stashbox.Scene{"abc": later}, sharingPrints: map[string][]stashbox.Scene{"abc": {named}}}
	second := &fakeServer{byPrints: map[string]stashbox.Scene{"abc": later}}
	service := Service{Servers: map[string]Server{ProviderStashDB: first, ProviderThePornDB: second}, Sources: []string{ProviderStashDB, ProviderThePornDB}}
	hits := service.ByFingerprints(t.Context(), 0, []string{"abc"})["abc"]
	if len(second.printCalls) != 0 {
		t.Errorf("the later server was asked %v", second.printCalls)
	}
	scene, found := sceneOfHash(hits, parseadult.Info{Title: "Class Two", Date: "2020-05-14"}, nil)
	if !found || scene.IDs.StashDB != "sb-named" {
		t.Errorf("found = %v, scene = %+v; want the one the name agrees with", found, scene)
	}
	if scene, found := sceneOfHash(hits, parseadult.Info{Title: "Another Night", Date: "2019-01-01"}, nil); found {
		t.Errorf("a name agreeing with neither chose %+v", scene)
	}
}

// A confident answer ends the search: a scan does not need every provider's list.
// A studio's scenes numbered alike fill a text search's top ten with other days; the day asked for ranks first.
func TestSearchUntilRanksTheSceneOfThatDayFirstAmongNumberedScenes(t *testing.T) {
	var scenes []stashbox.Scene
	for _, day := range []string{"2012-01-19", "2012-01-21", "2012-01-25"} {
		scenes = append(scenes, stashbox.Scene{ID: "sb-" + day, Title: "Extras #04", ReleaseDate: day, Studio: &stashbox.Studio{Name: "Night Studio"}})
	}
	service := Service{Servers: map[string]Server{ProviderStashDB: &fakeServer{scenes: scenes}}, Sources: []string{ProviderStashDB}}
	found, err := service.SearchUntil(t.Context(), 0, Query{Title: "Extras #04", Studio: "Night Studio", Date: "2012-01-25"}, 10, nil)
	if err != nil || len(found) == 0 {
		t.Fatalf("found = %+v, %v", found, err)
	}
	pick, _, ok := pickCandidate(found, parseadult.Info{Title: "Extras #04", Studio: "Night Studio", Date: "2012-01-25"})
	if !ok || pick.IDs.StashDB != "sb-2012-01-25" {
		t.Errorf("picked %+v (%v), want the scene of 2012-01-25", pick, ok)
	}
}

// The day missing from a provider's list of numbered scenes is not a day or two off: a neighbour is not the file's scene.
func TestPickCandidateRefusesANeighbouringDayWhenTheStudioNumbersItsScenesAlike(t *testing.T) {
	info := parseadult.Info{Title: "Extras #04", Studio: "Night Studio", Date: "2012-01-29"}
	var listed []Candidate
	for rank, day := range []string{"2012-01-30", "2012-01-31", "2012-02-02"} {
		listed = append(listed, Candidate{Rank: rank, Title: "Extras #04", Studio: "Night Studio", Date: day})
	}
	if pick, _, ok := pickCandidate(listed, info); ok {
		t.Errorf("picked %+v among three other days", pick)
	}
	if pick, _, ok := pickCandidate(listed[:1], info); !ok || pick.Date != "2012-01-30" {
		t.Errorf("a lone title a day off = %+v, %v; want it taken", pick, ok)
	}
	listed = append(listed, Candidate{Rank: 9, Title: "Extras #04", Studio: "Night Studio", Date: "2012-01-29"})
	if pick, _, ok := pickCandidate(listed, info); !ok || pick.Date != "2012-01-29" {
		t.Errorf("the day listed past the top three = %+v, %v; want it taken", pick, ok)
	}
}

// A studio can list several scenes of one title on one day; the performers and length the file has tell them apart.
func TestPickCandidateTellsScenesOfOneTitleAndDayApartByPerformersAndLength(t *testing.T) {
	listed := []Candidate{
		{Rank: 0, Title: "Back", Studio: "Night Studio", Date: "2009-06-25", Performers: []string{"Ada Vale"}, DurationSec: 1800},
		{Rank: 1, Title: "Back", Studio: "Night Studio", Date: "2009-06-25", Performers: []string{"Bea Cole", "Cy Dunn"}, DurationSec: 1200},
	}
	byPerformers := parseadult.Info{Title: "Back", Studio: "Night Studio", Date: "2009-06-25", Performer: "Bea Cole Cy Dunn"}
	if pick, _, ok := pickCandidate(listed, byPerformers); !ok || pick.Rank != 1 {
		t.Errorf("by performers picked %+v (%v), want the second", pick, ok)
	}
	byLength := parseadult.Info{Title: "Back", Studio: "Night Studio", Date: "2009-06-25", DurationSec: 1201}
	if pick, _, ok := pickCandidate(listed, byLength); !ok || pick.Rank != 1 {
		t.Errorf("by length picked %+v (%v), want the second", pick, ok)
	}
}

// A server that lists a day answers for it alone when the file has one: its text search is slower and, at FansDB, flaky.
func TestSearchUntilAsksAServerThatListsDaysOnlyForTheDayWhenToldTo(t *testing.T) {
	server := &fakeServer{scenes: []stashbox.Scene{stashScene()}}
	service := Service{Servers: map[string]Server{ProviderStashDB: server}, Sources: []string{ProviderStashDB}}
	found, err := service.SearchUntil(t.Context(), 0, Query{Title: "Class Two", Date: "2020-05-14", DayOnly: true}, 10, nil)
	if err != nil || len(found) != 1 {
		t.Fatalf("found = %+v, %v", found, err)
	}
	if want := []string{"on:2020-05-14:Class Two"}; !reflect.DeepEqual(server.asked, want) {
		t.Errorf("asked %v, want only %v", server.asked, want)
	}
}

// A batch's days are asked in one request, and the lookups of its files then ask nothing.
func TestPrefetchDaysAsksOnceForABatchAndTheFilesLookupsAreRemembered(t *testing.T) {
	server := &fakeServer{scenes: []stashbox.Scene{stashScene()}}
	service := Service{Servers: map[string]Server{ProviderStashDB: server}, Sources: []string{ProviderStashDB}, Memo: NewSearchMemo(clock.NewFakeAtEpoch())}
	service.PrefetchDays(t.Context(), 0, []Hint{{Title: "Class Two", Date: "2020-05-14"}, {Title: "Class Two", Date: "2020-05-14"}, {Title: "Other", Date: "2020-05-15"}})
	found, err := service.SearchUntil(t.Context(), 0, Query{Title: "Class Two", Date: "2020-05-14", DayOnly: true}, 10, nil)
	if err != nil || len(found) != 1 {
		t.Fatalf("found = %+v, %v", found, err)
	}
	if want := []string{"batch:2"}; !reflect.DeepEqual(server.asked, want) {
		t.Errorf("asked %v, want one batch of the two distinct titles %v", server.asked, want)
	}
}

// A scene a provider listed is that provider's answer: adding it asks no one again when it holds what a file needs.
func TestFetchTakesTheListedSceneAsItsProvidersAnswer(t *testing.T) {
	server := &fakeServer{}
	service := Service{Servers: map[string]Server{ProviderStashDB: server}, Sources: []string{ProviderStashDB}}
	seed := FromStashBox(ProviderStashDB, stashScene())
	seed.Images = []Image{{Kind: "poster", URL: "https://example.test/a.jpg"}}
	got, err := service.fetch(t.Context(), 0, seed.IDs, Hint{}, true, &seed)
	if err != nil || got.Title != "Class Two" || len(server.asked) != 0 {
		t.Errorf("scene %q, %v, asked %v; want the listed scene and no request", got.Title, err, server.asked)
	}
}

func TestSearchUntilStopsAtTheFirstProviderThatSettlesIt(t *testing.T) {
	first, second := &fakeServer{scenes: []stashbox.Scene{stashScene()}}, &fakeServer{}
	service := Service{Servers: map[string]Server{ProviderStashDB: first, ProviderThePornDB: second}, Sources: []string{ProviderStashDB, ProviderThePornDB}}
	found, err := service.SearchUntil(t.Context(), 0, Query{Title: "Class Two"}, 10, func(c []Candidate) bool { return len(c) > 0 })
	if err != nil || len(found) != 1 {
		t.Fatalf("found = %+v, %v", found, err)
	}
	if len(second.asked) != 0 {
		t.Errorf("the second provider was asked %v after the first settled it", second.asked)
	}
}

// The words a search asked are not asked again when the scene is added, and neither is an empty answer.
func TestMemoAsksOneProviderTheSameWordsOnce(t *testing.T) {
	cl := clock.NewFakeAtEpoch()
	server := &fakeServer{}
	service := Service{Servers: map[string]Server{ProviderStashDB: server}, Sources: []string{ProviderStashDB}, Memo: NewSearchMemo(cl)}
	for range 2 {
		if _, err := service.Search(t.Context(), 0, Query{Title: "Class Two"}, 10); err != nil {
			t.Fatal(err)
		}
	}
	if len(server.asked) != 1 {
		t.Errorf("asked = %v, want once", server.asked)
	}
	cl.Advance(searchMemoTTL + time.Second)
	if _, err := service.Search(t.Context(), 0, Query{Title: "Class Two"}, 10); err != nil {
		t.Fatal(err)
	}
	if len(server.asked) != 2 {
		t.Errorf("asked = %v, want the expired answer asked again", server.asked)
	}
}

// A provider that learned nothing new between rounds is not asked the same thing twice.
func TestFetchForAsksAProviderAgainOnlyWithSomethingNew(t *testing.T) {
	server := &fakeServer{}
	service := Service{Servers: map[string]Server{ProviderStashDB: server}, Sources: []string{ProviderStashDB}}
	if _, err := service.FetchFor(t.Context(), 0, IDs{}, Hint{Title: "Class Two"}); !errors.Is(err, ErrNoSource) {
		t.Fatalf("err = %v", err)
	}
	if len(server.asked) != 1 {
		t.Errorf("asked = %v, want one round", server.asked)
	}
}

func TestPerformerScenesListsEverySceneAndMarksTheHeldOnesWithTheirWork(t *testing.T) {
	held, missing := stashScene(), stashScene()
	held.ID, missing.ID, missing.ReleaseDate, missing.Title = "held", "missing", "2020-05-06", "Gone"
	scenes := PerformerScenes{
		Service: Service{Servers: map[string]Server{ProviderStashDB: &fakeServer{scenes: []stashbox.Scene{held, missing}}}},
		People:  fakeIDs{ids: map[string]string{"stashdb:performer": "p-1"}},
		Held: func(_ context.Context, ids IDs) (int64, bool) {
			return 7, ids.StashDB == "held"
		},
	}
	got, err := scenes.KnownFor(t.Context(), 1, 2)
	want := []media.KnownFor{
		{Provider: ProviderStashDB, ExternalID: "held", Kind: MediaType, Title: held.Title, Year: 2020, Role: RolePerformer, Lane: "scenes", WorkID: 7},
		{Provider: ProviderStashDB, ExternalID: "missing", Kind: MediaType, Title: "Gone", Year: 2020, Role: RolePerformer, Lane: "scenes"},
	}
	for i := range got {
		got[i].PosterURL = ""
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("KnownFor = %+v, %v; want %+v", got, err, want)
	}
}

// panickingServer is a provider that panics on every question.
type panickingServer struct{ *fakeServer }

func (panickingServer) SearchScenes(context.Context, string, int) ([]stashbox.Scene, error) {
	panic("provider down")
}

func (panickingServer) ScenesOnDate(context.Context, string, string, int) ([]stashbox.Scene, error) {
	panic("provider down")
}

func (panickingServer) FindScene(context.Context, string) (stashbox.Scene, error) {
	panic("provider down")
}

// A provider that panics has not answered; the others still count and the process lives on (RACE-3).
func TestFetchForSurvivesAProviderThatPanics(t *testing.T) {
	service := Service{
		Servers: map[string]Server{
			ProviderStashDB: &fakeServer{scenes: []stashbox.Scene{stashScene()}}, ProviderThePornDB: panickingServer{&fakeServer{}},
		},
		Sources: []string{ProviderThePornDB, ProviderStashDB},
	}
	scene, err := service.FetchFor(t.Context(), 0, IDs{}, Hint{Title: "Class Two", Date: "2020-05-14"})
	if err != nil {
		t.Fatal(err)
	}
	if scene.IDs.StashDB != "sb-1" {
		t.Errorf("scene = %+v, want the provider that answered", scene)
	}
}

// A resolver that panics leaves its file unplaced; the scan's batch goes on (RACE-3).
func TestMatchUnitsSurvivesAResolverThatPanics(t *testing.T) {
	// The zero Resolver has no library to look in, so resolving a titled file with no date panics.
	const relPath = "Plain Film(2007)/Plain Film (2007).mp4"
	matches := Matcher{}.MatchUnits(t.Context(), batch.MatchRequest{
		CategoryID: 1, InPlace: true, Units: []inspect.Unit{{Media: []inspect.File{{RelPath: relPath}}}},
		Scanned: map[string]batch.ScannedFile{relPath: {OSHash: "h1"}},
	})
	if len(matches) != 1 || matches[0].WorkID != 0 {
		t.Errorf("matches = %+v, want one unplaced file", matches)
	}
}

func TestFollowRoutesAFilmToTheLibraryOfItsLaneAndTagsIt(t *testing.T) {
	film := theporndb.Movie{ID: "m-1", Title: "Big Film", Date: "2017-03-13", Type: "Movie"}
	following := Following{
		Service: Service{Movies: fakeMovies{lists: map[theporndb.Kind][]theporndb.Movie{theporndb.KindMovies: {film}}}},
		People:  fakeIDs{ids: map[string]string{"theporndb:performer": "tp-p"}},
		Now:     func() time.Time { return time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC) },
		Held:    func(context.Context, IDs) (int64, bool) { return 0, false },
		Seeds:   NewSeeds(),
	}
	got, err := following.FollowCandidates(t.Context(), media.Follow{SubjectType: "person", SubjectID: 1, BackCatalogue: true})
	if err != nil || len(got) != 1 || got[0].Lane != "movies" || got[0].Provider != ProviderThePornDB {
		t.Fatalf("candidates = %+v, %v", got, err)
	}
	seed, ok := following.Seeds.get(ProviderThePornDB, "m-1")
	if !ok || !slices.Contains(seed.Tags, TagMovie) {
		t.Errorf("seed = %+v, %v; want the film's routing tag", seed, ok)
	}
}

func TestWalkFindsThePornDBIdOfAPerformerKnownAtStashDBOnly(t *testing.T) {
	page := whisparr.ItemPage{Items: []whisparr.Item{{ItemType: "Scene", Title: "Linked Night", ReleaseDate: "2020-01-02",
		Credits:    []whisparr.ItemCredit{{Performer: whisparr.Performer{Name: "Ada Vale", ForeignIDs: whisparr.ForeignIDs{StashID: "p-1", TpdbID: "tp-p"}}}},
		ForeignIDs: whisparr.ForeignIDs{TpdbID: "tp-1"}}}}
	service := Service{Whisparr: fakeWhisparr{pages: []whisparr.ItemPage{page}}, Movies: fakeMovies{lists: map[theporndb.Kind][]theporndb.Movie{theporndb.KindMovies: {{ID: "m-1", Title: "A Film", Type: "Movie"}}}}}
	walked := SubjectCatalog{Service: service}.Walk(t.Context(), CatalogSubject{Performer: true, IDs: map[string]string{ProviderStashDB: "p-1"}})
	if counts := walked.Counts(); counts[LaneScenes] != 1 || counts[LaneMovies] != 1 {
		t.Errorf("counts = %v, want the scene and the film ThePornDB's list adds once the performer is linked", counts)
	}
}

func TestWalkLinksAPerformerToThePornDBByExactName(t *testing.T) {
	films := map[theporndb.Kind][]theporndb.Movie{theporndb.KindMovies: {{ID: "m-1", Title: "A Film", Type: "Movie"}}}
	walk := func(hits ...theporndb.PerformerHit) int {
		service := Service{Movies: fakeMovies{lists: films, performers: hits}}
		return SubjectCatalog{Service: service}.Walk(t.Context(), CatalogSubject{Performer: true, Name: "Ada Vale", IDs: map[string]string{ProviderStashDB: "p-1"}}).Counts()[LaneMovies]
	}
	if got := walk(theporndb.PerformerHit{ID: "tp-1", Name: "Ada Vale", IsParent: true}); got != 1 {
		t.Errorf("one exact parent hit linked %d films, want 1", got)
	}
	if got := walk(theporndb.PerformerHit{ID: "tp-1", Name: "Ada Vale", IsParent: true}, theporndb.PerformerHit{ID: "tp-2", Name: "ada  vale", IsParent: true}); got != 0 {
		t.Errorf("two homonyms linked %d films, want none", got)
	}
	if got := walk(theporndb.PerformerHit{ID: "tp-1", Name: "Ada Vales", IsParent: true}, theporndb.PerformerHit{ID: "tp-3", Name: "Ada Vale", IsParent: false}); got != 0 {
		t.Errorf("an alias or a near name linked %d films, want none", got)
	}
}

func TestPerformerScenesListsAStudiosTitlesWithTheHeldOnesMarkedAndNoPerformerRole(t *testing.T) {
	held, missing := stashScene(), stashScene()
	held.ID, missing.ID, missing.Title = "held", "missing", "Gone"
	scenes := PerformerScenes{
		Service: Service{Servers: map[string]Server{ProviderStashDB: &fakeServer{scenes: []stashbox.Scene{held, missing}}}},
		Studios: fakeIDs{ids: map[string]string{studioProvider(ProviderStashDB): "st-1"}},
		Held: func(_ context.Context, ids IDs) (int64, bool) {
			return 7, ids.StashDB == "held"
		},
	}
	got, err := scenes.OrganisationKnownFor(t.Context(), 1, 2)
	if err != nil || len(got) != 2 {
		t.Fatalf("OrganisationKnownFor = %+v, %v; want both titles", got, err)
	}
	for _, title := range got {
		if title.Role != "" || title.Lane != "scenes" || (title.ExternalID == "held") != (title.WorkID == 7) {
			t.Errorf("title = %+v; want no role, the scenes lane, and a work only on the held one", title)
		}
	}
	if none, err := (PerformerScenes{}).OrganisationKnownFor(t.Context(), 1, 2); none != nil || err != nil {
		t.Errorf("without studios = %+v, %v; want nothing", none, err)
	}
}
