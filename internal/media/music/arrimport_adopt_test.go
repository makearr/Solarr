package music_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/arrimport"
	"github.com/makearr/Solarr/internal/importing/arrmap"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

// lidarrAnswers is a Lidarr with one monitored artist and two albums, the second unmonitored.
type lidarrAnswers struct{}

func (lidarrAnswers) RoundTrip(request *http.Request) (*http.Response, error) {
	body := map[string]string{
		"/api/v1/system/status": `{"appName":"Lidarr","version":"2"}`,
		"/api/v1/artist": `[{"id":5,"artistName":"Orla Fenwick","foreignArtistId":"` + addedArtistMBID + `","monitored":true,
			"rootFolderPath":"/music","qualityProfileId":2}]`,
		"/api/v1/album": `[{"id":8,"title":"Velvet Quarry","foreignAlbumId":"` + addedAlbumMBID + `","monitored":true},
			{"id":9,"title":"Unwanted","foreignAlbumId":"c6e0294d-9148-420e-87d9-a8d18ff38d3f","monitored":false}]`,
	}[request.URL.Path]
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
}

// refusingSource fails any question: the adoption must get by on Lidarr's record alone.
type refusingSource struct{ fakeSource }

func (*refusingSource) ReleaseGroup(context.Context, string) (musicbrainz.ReleaseGroup, error) {
	return musicbrainz.ReleaseGroup{}, errors.New("the import asked MusicBrainz")
}

// A Lidarr import adopts what Lidarr's record names, without asking any metadata source, and answers what it created so
// a revert can take it back.
func TestLidarrImport_AdoptsFromLidarrsRecordAndNamesWhatItCreated(t *testing.T) {
	opened, identity, _, _, fake := newResolveFixture(t, &refusingSource{})
	profileID := int64(4)
	desired, people := library.NewDesired(opened), library.NewPeople(opened)
	importer := music.LidarrImport{
		Categories: fakeCategories{addLibraryID: settings.Category{ID: addLibraryID, MediaType: string(music.MediaType), QualityProfileID: &profileID}},
		Identity:   identity, People: people, Desired: desired, DefaultProfileID: 1, Clock: fake,
	}
	wall := clock.NewFakeAtEpoch()
	client := httpx.NewClient(wall, httpx.NewGuard(nil, nil, nil),
		httpx.NewLimiter(wall, httpx.Config{Defaults: httpx.Limits{}}, httpx.NoJitter),
		httpx.NewBreaker(wall, httpx.BreakerConfig{FailureThreshold: 100, Cooldown: time.Minute}),
		httpx.ClientConfig{Provider: "lidarr-test", UserAgent: "test", Transport: lidarrAnswers{}})

	var recorded []library.NewArrImportItem
	links := map[string]int64{}
	run := arrmap.Run{
		Client:   arrimport.NewLidarrClient(client, "http://lidarr.local", "key"),
		Options:  arrmap.Options{Monitored: true, Albums: "all"},
		Place:    func(string) (int64, bool) { return addLibraryID, true },
		Progress: func(int64, int64) {},
		Record: func(_ context.Context, item library.NewArrImportItem) error {
			recorded = append(recorded, item)
			return nil
		},
		Link: func(_ context.Context, kind string, _ int64, _ string, localID int64) { links[kind] = localID },
	}
	counts, err := importer.Import(t.Context(), run)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if want := (library.ArrImportCounts{ArtistsCreated: 1, AlbumsCreated: 1}); counts != want {
		t.Errorf("counts = %+v, want %+v", counts, want)
	}
	if len(recorded) != 2 || !recorded[0].PersonCreated || recorded[0].SubscriptionID == nil || !recorded[1].WorkCreated {
		t.Fatalf("recorded = %+v, want a created followed person and a created work", recorded)
	}
	items, err := desired.AlbumItemsForWork(t.Context(), *recorded[1].WorkID)
	if err != nil || len(items) != 1 || items[0].ProfileID != profileID || items[0].CategoryID != addLibraryID || items[0].Monitored != 1 {
		t.Errorf("wanted items = %+v, %v; want one monitored in the library on its profile", items, err)
	}
	if links[arrmap.LinkArtist] != *recorded[0].PersonID || links[arrmap.LinkAlbum] != *recorded[1].WorkID {
		t.Errorf("links = %v, want the artist and the album kept for sending monitoring back", links)
	}

	again, err := importer.Import(t.Context(), run)
	if err != nil || again != (library.ArrImportCounts{ArtistsMatched: 1, AlbumsMatched: 1}) {
		t.Errorf("second import = %+v, %v; want everything matched", again, err)
	}
}

// Lidarr searches nothing of an artist it does not monitor, whatever the album's own switch says.
func TestLidarrImport_AnUnmonitoredArtistsAlbumsAreNotWanted(t *testing.T) {
	opened, identity, _, _, fake := newResolveFixture(t, &refusingSource{})
	desired := library.NewDesired(opened)
	importer := music.LidarrImport{
		Categories: fakeCategories{addLibraryID: settings.Category{ID: addLibraryID, MediaType: string(music.MediaType)}},
		Identity:   identity, People: library.NewPeople(opened), Desired: desired, DefaultProfileID: 1, Clock: fake,
	}
	wall := clock.NewFakeAtEpoch()
	client := httpx.NewClient(wall, httpx.NewGuard(nil, nil, nil),
		httpx.NewLimiter(wall, httpx.Config{Defaults: httpx.Limits{}}, httpx.NoJitter),
		httpx.NewBreaker(wall, httpx.BreakerConfig{FailureThreshold: 100, Cooldown: time.Minute}),
		httpx.ClientConfig{Provider: "lidarr-test", UserAgent: "test", Transport: pausedArtist{}})
	var workIDs []int64
	if _, err := importer.Import(t.Context(), arrmap.Run{
		Client:   arrimport.NewLidarrClient(client, "http://lidarr.local", "key"),
		Options:  arrmap.Options{Monitored: true, Unmonitored: true, Albums: "all"},
		Place:    func(string) (int64, bool) { return addLibraryID, true },
		Progress: func(int64, int64) {},
		Record: func(_ context.Context, item library.NewArrImportItem) error {
			if item.WorkID != nil {
				workIDs = append(workIDs, *item.WorkID)
			}
			return nil
		},
		Link: func(context.Context, string, int64, string, int64) {},
	}); err != nil {
		t.Fatalf("Import: %v", err)
	}
	if len(workIDs) != 2 {
		t.Fatalf("adopted works %v, want both albums", workIDs)
	}
	for _, workID := range workIDs {
		items, err := desired.AlbumItemsForWork(t.Context(), workID)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range items {
			if item.Monitored != 0 {
				t.Errorf("item = %+v, want the album of an unmonitored artist left unmonitored", item)
			}
		}
	}
}

// pausedArtist is lidarrAnswers with the artist unmonitored.
type pausedArtist struct{}

func (pausedArtist) RoundTrip(request *http.Request) (*http.Response, error) {
	response, err := lidarrAnswers{}.RoundTrip(request)
	if err != nil || request.URL.Path != "/api/v1/artist" {
		return response, err
	}
	body, err := io.ReadAll(response.Body)
	response.Body = io.NopCloser(strings.NewReader(strings.Replace(string(body), `"monitored":true`, `"monitored":false`, 1)))
	return response, err
}

// A profile Lidarr's mapping chose for the artist is the person's choice: the album keeps it as an override of its own,
// where the library has a list of its own that would otherwise decide.
func TestLidarrImport_AMappedProfileIsKeptAsAnOverride(t *testing.T) {
	opened, identity, _, _, fake := newResolveFixture(t, &refusingSource{})
	libraryProfile, mappedProfile := int64(4), int64(9)
	desired := library.NewDesired(opened)
	importer := music.LidarrImport{
		Categories: fakeCategories{addLibraryID: settings.Category{ID: addLibraryID, MediaType: string(music.MediaType), QualityProfileID: &libraryProfile}},
		Identity:   identity, People: library.NewPeople(opened), Desired: desired, DefaultProfileID: 1, Clock: fake,
	}
	wall := clock.NewFakeAtEpoch()
	client := httpx.NewClient(wall, httpx.NewGuard(nil, nil, nil),
		httpx.NewLimiter(wall, httpx.Config{Defaults: httpx.Limits{}}, httpx.NoJitter),
		httpx.NewBreaker(wall, httpx.BreakerConfig{FailureThreshold: 100, Cooldown: time.Minute}),
		httpx.ClientConfig{Provider: "lidarr-test", UserAgent: "test", Transport: lidarrAnswers{}})
	var recorded []library.NewArrImportItem
	run := arrmap.Run{
		Client:   arrimport.NewLidarrClient(client, "http://lidarr.local", "key"),
		Options:  arrmap.Options{Monitored: true, Albums: "all", ProfileMap: map[int64]*int64{2: &mappedProfile}},
		Place:    func(string) (int64, bool) { return addLibraryID, true },
		Progress: func(int64, int64) {},
		Record: func(_ context.Context, item library.NewArrImportItem) error {
			recorded = append(recorded, item)
			return nil
		},
		Link: func(context.Context, string, int64, string, int64) {},
	}
	if _, err := importer.Import(t.Context(), run); err != nil {
		t.Fatalf("Import: %v", err)
	}
	items, err := desired.AlbumItemsForWork(t.Context(), *recorded[1].WorkID)
	if err != nil || len(items) != 1 {
		t.Fatalf("items = %+v, %v", items, err)
	}
	if got, found, err := desired.ProfileOverride(t.Context(), items[0].ID); err != nil || !found || got != mappedProfile {
		t.Errorf("override = %d, found %v, err %v; want the mapped profile %d", got, found, err, mappedProfile)
	}
}

// lidarrWithProfile is lidarrAnswers whose artist holds metadata profile 3: albums only, no live or remix.
type lidarrWithProfile struct{ lidarrAnswers }

func (served lidarrWithProfile) RoundTrip(request *http.Request) (*http.Response, error) {
	body := map[string]string{
		"/api/v1/artist": `[{"id":5,"artistName":"Orla Fenwick","foreignArtistId":"` + addedArtistMBID + `","monitored":true,
			"rootFolderPath":"/music","qualityProfileId":2,"metadataProfileId":3}]`,
		"/api/v1/config/mediamanagement": `{}`,
		"/api/v1/metadataprofile": `[{"id":3,"name":"Standard",
			"primaryAlbumTypes":[{"albumType":{"name":"Album"},"allowed":true},{"albumType":{"name":"EP"},"allowed":false}],
			"secondaryAlbumTypes":[{"albumType":{"name":"Studio"},"allowed":true},{"albumType":{"name":"Live"},"allowed":false},{"albumType":{"name":"Remix"},"allowed":false}]}]`,
	}[request.URL.Path]
	if body == "" {
		return served.lidarrAnswers.RoundTrip(request)
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
}

// An artist's Lidarr metadata profile decides the release types its follow brings in; Studio is no exclusion.
func TestLidarrImport_TheArtistsMetadataProfileSetsTheFollowsReleaseTypes(t *testing.T) {
	opened, identity, _, _, fake := newResolveFixture(t, &refusingSource{})
	importer := music.LidarrImport{
		Categories: fakeCategories{addLibraryID: settings.Category{ID: addLibraryID, MediaType: string(music.MediaType), MonitorReleaseTypes: []string{"Album", "EP", "Single"}}},
		Identity:   identity, People: library.NewPeople(opened), Desired: library.NewDesired(opened), DefaultProfileID: 1, Clock: fake,
	}
	wall := clock.NewFakeAtEpoch()
	client := httpx.NewClient(wall, httpx.NewGuard(nil, nil, nil),
		httpx.NewLimiter(wall, httpx.Config{Defaults: httpx.Limits{}}, httpx.NoJitter),
		httpx.NewBreaker(wall, httpx.BreakerConfig{FailureThreshold: 100, Cooldown: time.Minute}),
		httpx.ClientConfig{Provider: "lidarr-test", UserAgent: "test", Transport: lidarrWithProfile{}})
	var recorded []library.NewArrImportItem
	run := arrmap.Run{
		Client:   arrimport.NewLidarrClient(client, "http://lidarr.local", "key"),
		Options:  arrmap.Options{Monitored: true, Albums: "all"},
		Place:    func(string) (int64, bool) { return addLibraryID, true },
		Progress: func(int64, int64) {},
		Record: func(_ context.Context, item library.NewArrImportItem) error {
			recorded = append(recorded, item)
			return nil
		},
		Link: func(context.Context, string, int64, string, int64) {},
	}
	if _, err := importer.Import(t.Context(), run); err != nil {
		t.Fatalf("Import: %v", err)
	}
	follow, found, err := library.NewSubscriptions(opened).Get(t.Context(), *recorded[0].SubscriptionID)
	if err != nil || !found {
		t.Fatalf("follow = %v, %v", found, err)
	}
	got := music.ParseSubscriptionFilters(follow.FiltersJSON)
	if !reflect.DeepEqual(*got.IncludePrimaryTypes, []string{"Album"}) || !reflect.DeepEqual(*got.ExcludeSecondaryTypes, []string{"live", "remix"}) {
		t.Errorf("follow filters = %v / %v; want Album only, live and remix excluded", *got.IncludePrimaryTypes, *got.ExcludeSecondaryTypes)
	}
}

// Studio is Lidarr's "no secondary type", never an exclusion key, allowed or not.
func TestFiltersOfLidarrProfile_StudioIsNeverAnExclusion(t *testing.T) {
	var profile arrimport.LidarrMetadataProfile
	if err := json.Unmarshal([]byte(`{"primaryAlbumTypes":[{"albumType":{"name":"Album"},"allowed":true}],
		"secondaryAlbumTypes":[{"albumType":{"name":"Studio"},"allowed":false},{"albumType":{"name":"Demo"},"allowed":false}]}`), &profile); err != nil {
		t.Fatal(err)
	}
	got := music.FiltersOfLidarrProfile(profile)
	if !reflect.DeepEqual(*got.ExcludeSecondaryTypes, []string{"demo"}) {
		t.Errorf("excluded = %v, want [demo]", *got.ExcludeSecondaryTypes)
	}
}

// The preview carries, per Lidarr metadata profile, the release types its artists would be followed for.
func TestLidarrImport_PreviewNamesTheReleaseTypesOfEachMetadataProfile(t *testing.T) {
	wall := clock.NewFakeAtEpoch()
	client := httpx.NewClient(wall, httpx.NewGuard(nil, nil, nil),
		httpx.NewLimiter(wall, httpx.Config{Defaults: httpx.Limits{}}, httpx.NoJitter),
		httpx.NewBreaker(wall, httpx.BreakerConfig{FailureThreshold: 100, Cooldown: time.Minute}),
		httpx.ClientConfig{Provider: "lidarr-test", UserAgent: "test", Transport: lidarrWithProfile{}})
	source, err := music.LidarrImport{}.Preview(t.Context(), arrimport.NewLidarrClient(client, "http://lidarr.local", "key"))
	if err != nil {
		t.Fatalf("Preview: %v", err)
	}
	want := map[int64]arrmap.PreviewFollow{3: {Name: "Standard", PrimaryTypes: []string{"Album"}, ExcludedSecondaryTypes: []string{"live", "remix"}}}
	if !reflect.DeepEqual(source.Follows, want) || source.Items[0].FollowProfileID != 3 {
		t.Errorf("follows = %+v, item profile %d; want %+v on profile 3", source.Follows, source.Items[0].FollowProfileID, want)
	}
}

// The preview lists each artist's albums, spoken word left out as the import leaves it.
func TestLidarrImport_PreviewListsTheAlbumsOfEachArtist(t *testing.T) {
	wall := clock.NewFakeAtEpoch()
	client := httpx.NewClient(wall, httpx.NewGuard(nil, nil, nil),
		httpx.NewLimiter(wall, httpx.Config{Defaults: httpx.Limits{}}, httpx.NoJitter),
		httpx.NewBreaker(wall, httpx.BreakerConfig{FailureThreshold: 100, Cooldown: time.Minute}),
		httpx.ClientConfig{Provider: "lidarr-test", UserAgent: "test", Transport: lidarrWithAlbums{}})
	source, err := music.LidarrImport{}.Preview(t.Context(), arrimport.NewLidarrClient(client, "http://lidarr.local", "key"))
	if err != nil {
		t.Fatalf("Preview: %v", err)
	}
	want := []arrmap.PreviewPart{{Monitored: true, HasFiles: true, Provider: music.ProviderReleaseGroup, ExternalID: "half"}}
	if source.PartKind != "albums" || len(source.Items) != 1 || !source.Items[0].HasFiles || !reflect.DeepEqual(source.Items[0].Parts, want) {
		t.Errorf("preview = %q %+v, want the one music album", source.PartKind, source.Items)
	}
}

type lidarrWithAlbums struct{}

func (lidarrWithAlbums) RoundTrip(request *http.Request) (*http.Response, error) {
	body := map[string]string{
		"/api/v1/artist": `[{"id":5,"artistName":"Orla Fenwick","foreignArtistId":"a","monitored":true,"statistics":{"trackFileCount":1,"albumCount":2}}]`,
		"/api/v1/album": `[{"id":8,"artistId":5,"title":"Velvet Quarry","foreignAlbumId":"half","monitored":true,"statistics":{"trackFileCount":1,"totalTrackCount":9}},
			{"id":9,"artistId":5,"title":"Told Aloud","foreignAlbumId":"spoken","monitored":true,"secondaryTypes":["Audiobook"]}]`,
	}[request.URL.Path]
	if body == "" {
		body = "[]"
		if strings.HasPrefix(request.URL.Path, "/api/v1/config") {
			body = "{}"
		}
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
}

// The artists are answered without asking for the albums, and a full preview says each album as it is read.
func TestLidarrImport_PreviewItemsLeavesTheAlbumsForLater(t *testing.T) {
	wall := clock.NewFakeAtEpoch()
	var asked []string
	client := httpx.NewClient(wall, httpx.NewGuard(nil, nil, nil),
		httpx.NewLimiter(wall, httpx.Config{Defaults: httpx.Limits{}}, httpx.NoJitter),
		httpx.NewBreaker(wall, httpx.BreakerConfig{FailureThreshold: 100, Cooldown: time.Minute}),
		httpx.ClientConfig{Provider: "lidarr-test", UserAgent: "test", Transport: noted{lidarrWithAlbums{}, &asked}})
	read := 0
	lidarr := arrimport.NewLidarrClient(client, "http://lidarr.local", "key").Counting(func() { read++ })
	source, err := music.LidarrImport{}.PreviewItems(t.Context(), lidarr)
	if err != nil {
		t.Fatalf("PreviewItems: %v", err)
	}
	if !source.PartsPending || source.PartsExpected != 2 || len(source.Items) != 1 || source.Items[0].Parts != nil || slices.Contains(asked, "/api/v1/album") || read != 0 {
		t.Errorf("source = %+v, asked %q, read %d", source, asked, read)
	}
	if full, err := (music.LidarrImport{}).Preview(t.Context(), lidarr); err != nil || full.PartsPending || read != 2 {
		t.Errorf("pending %t, read %d, %v; want both albums counted", full.PartsPending, read, err)
	}
}

type noted struct {
	next  http.RoundTripper
	asked *[]string
}

func (n noted) RoundTrip(request *http.Request) (*http.Response, error) {
	*n.asked = append(*n.asked, request.URL.Path)
	return n.next.RoundTrip(request)
}

// lidarrWithRules is lidarrAnswers with a release profile, a scored custom format and a tag on the artist.
type lidarrWithRules struct{ lidarrAnswers }

func (served lidarrWithRules) RoundTrip(request *http.Request) (*http.Response, error) {
	body, found := map[string]string{
		"/api/v1/releaseprofile": `[{"id":1,"enabled":true,"required":["flac"],"ignored":[],"indexerId":0,"tags":[]}]`,
		"/api/v1/customformat":   `[{"id":3,"name":"Group","specifications":[{"implementation":"ReleaseTitleSpecification","fields":[{"name":"value","value":"GRP"}]}]}]`,
		"/api/v1/qualityprofile": `[{"id":2,"name":"p","formatItems":[{"format":3,"score":40}]}]`,
		"/api/v1/tag":            `[{"id":6,"label":"vinyl"}]`,
	}[request.URL.Path]
	if !found {
		response, err := served.lidarrAnswers.RoundTrip(request)
		if err != nil || request.URL.Path != "/api/v1/artist" {
			return response, err
		}
		artists, err := io.ReadAll(response.Body)
		response.Body = io.NopCloser(strings.NewReader(strings.Replace(string(artists), `"id":5,`, `"id":5,"tags":[6],`, 1)))
		return response, err
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
}

// Lidarr's release rules arrive on the artist, once however often the import runs, beside rules already there.
func TestLidarrImport_CarriesReleaseRulesOntoTheArtist(t *testing.T) {
	opened, identity, _, _, fake := newResolveFixture(t, &refusingSource{})
	profileID := int64(4)
	people, filters := library.NewPeople(opened), library.NewReleaseFilters(opened)
	importer := music.LidarrImport{
		Categories: fakeCategories{addLibraryID: settings.Category{ID: addLibraryID, MediaType: string(music.MediaType), QualityProfileID: &profileID}},
		Identity:   identity, People: people, Desired: library.NewDesired(opened), DefaultProfileID: 1, Clock: fake, Filters: filters, Tags: people,
	}
	wall := clock.NewFakeAtEpoch()
	client := httpx.NewClient(wall, httpx.NewGuard(nil, nil, nil),
		httpx.NewLimiter(wall, httpx.Config{Defaults: httpx.Limits{}}, httpx.NoJitter),
		httpx.NewBreaker(wall, httpx.BreakerConfig{FailureThreshold: 100, Cooldown: time.Minute}),
		httpx.ClientConfig{Provider: "lidarr-test", UserAgent: "test", Transport: lidarrWithRules{}})
	var artist int64
	run := arrmap.Run{
		Client:   arrimport.NewLidarrClient(client, "http://lidarr.local", "key"),
		Options:  arrmap.Options{Monitored: true, Albums: "all"},
		Place:    func(string) (int64, bool) { return addLibraryID, true },
		Progress: func(int64, int64) {},
		Record: func(_ context.Context, item library.NewArrImportItem) error {
			if item.PersonID != nil {
				artist = *item.PersonID
			}
			return nil
		},
		Link: func(context.Context, string, int64, string, int64) {},
	}
	for range 2 {
		if _, err := importer.Import(t.Context(), run); err != nil {
			t.Fatalf("Import: %v", err)
		}
	}
	got, err := filters.ListOfSubject(t.Context(), library.Subject{Type: "person", ID: artist})
	want := []library.ReleaseFilter{{Kind: "must_contain", Value: "flac"}, {Kind: "prefer", Value: "GRP", IsRegex: true, Score: 40}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("rules on the artist = %+v, %v; want %+v", got, err, want)
	}
	tags, err := people.SubjectUserTags(t.Context(), library.Subject{Type: "person", ID: artist})
	if err != nil || len(tags) != 1 || tags[0].Name != "vinyl" {
		t.Errorf("tags on the artist = %+v, %v; want Lidarr's", tags, err)
	}
}
