package apiserver_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/settings"
)

type fakeDuplicates struct{ groups []apiserver.DuplicateGroupRow }

func (f *fakeDuplicates) Duplicates(_ context.Context, _ int64, roots []int64, _ int) ([]apiserver.DuplicateGroupRow, error) {
	if f.groups != nil {
		return slices.Clone(f.groups), nil
	}
	if len(roots) == 0 {
		return nil, nil
	}
	return []apiserver.DuplicateGroupRow{{
		Artist: "Artist", Title: "Song", Keep: 0, KeepReason: "it meets the library's target quality (FLAC)",
		Copies: []apiserver.DuplicateCopyRow{
			{MediaObjectID: 1, WorkID: 5, Album: "Album", SizeBytes: 900, DurationMs: 215000, AudioCodec: "flac", Lossless: true,
				Paths: []apiserver.DuplicatePathRow{{RootFolderID: roots[0], RelPath: "A/01.flac"}}},
			{MediaObjectID: 2, WorkID: 6, Album: "Comp", SizeBytes: 100, DurationMs: 216000, AudioCodec: "mp3", BitrateKbps: 96,
				Paths: []apiserver.DuplicatePathRow{{RootFolderID: roots[0], RelPath: "B/01.mp3"}}},
		},
	}}, nil
}

func TestCategoryDuplicates_RecommendsOneCopyAndCountsWhatTheOthersFree(t *testing.T) {
	fixture := newWorksFixture(t)
	category, _ := fixture.createCategoryWithRoot(t, "Music", "/media/music")
	user := fixture.createUser(t, "listener", settings.RoleReadonly)
	if err := fixture.cache.SetCategoryAccess(t.Context(), user.ID, category.ID, settings.PermissionRead); err != nil {
		t.Fatalf("SetCategoryAccess: %v", err)
	}
	cookies := fixture.signIn(t, "listener")

	// The first read answers at once from nothing and starts the scan; the report is there when the scan is done.
	var recorder *httptest.ResponseRecorder
	for range 2000 {
		recorder = fixture.do(authedGet(t, cookies, "/api/v1/categories/1/duplicates"))
		if !strings.Contains(recorder.Body.String(), `"checking":true`) {
			break
		}
		time.Sleep(time.Millisecond)
	}
	var body struct {
		Reclaimable int64 `json:"reclaimable_bytes"`
		Total       int   `json:"total"`
		Groups      []struct {
			Title      string `json:"title"`
			KeepReason string `json:"keep_reason"`
			Copies     []struct {
				Keep  bool     `json:"keep"`
				Paths []string `json:"paths"`
			} `json:"copies"`
		} `json:"groups"`
	}
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d, body %s", recorder.Code, recorder.Body)
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Reclaimable != 100 || body.Total != 1 || len(body.Groups) != 1 || !body.Groups[0].Copies[0].Keep || body.Groups[0].Copies[1].Keep ||
		body.Groups[0].Copies[1].Paths[0] != "/media/music/B/01.mp3" || body.Groups[0].KeepReason == "" {
		t.Errorf("report = %+v, want the flac kept, the mp3 (100 bytes) reclaimable, full paths", body)
	}
	// The figure tabs and badges show is the count of the list just read, without waiting for the sweep.
	if groups, recorded := fixture.filesCounters.duplicatesOf(category.ID); !recorded || groups != 1 {
		t.Errorf("recorded figure = %d (%v), want 1", groups, recorded)
	}
}

func TestCategoryDuplicates_ALibraryTheCallerCannotReadIs404(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createCategoryWithRoot(t, "Private", "/media/private")
	fixture.createUser(t, "listener", settings.RoleReadonly)
	cookies := fixture.signIn(t, "listener")
	if recorder := fixture.do(authedGet(t, cookies, "/api/v1/categories/1/duplicates")); recorder.Code != http.StatusNotFound {
		t.Fatalf("status %d, want 404", recorder.Code)
	}
}

type fakeSimilarVideos struct {
	// notComputed answers a report that no comparison has produced yet.
	notComputed bool
	refreshes   int
	// groups replaces the one group the fake answers by itself.
	groups []apiserver.SimilarVideoGroupRow
}

func (f *fakeSimilarVideos) RefreshSimilarVideos(context.Context) error {
	f.refreshes++
	return nil
}

// SimilarVideos answers one group whose distance is the level's, so a test reads which level the request reached.
func (f *fakeSimilarVideos) SimilarVideos(_ context.Context, roots []int64, level string, _ int) (apiserver.SimilarVideoReportRow, error) {
	if len(roots) == 0 || f.notComputed {
		return apiserver.SimilarVideoReportRow{}, nil
	}
	if f.groups != nil {
		return apiserver.SimilarVideoReportRow{ComputedAt: 1_700_000_000, Groups: f.groups}, nil
	}
	distance := map[string]int{"exact": 0, "high": 4, "medium": 8, "low": 10}[level]
	return apiserver.SimilarVideoReportRow{ComputedAt: 1_700_000_000, Groups: []apiserver.SimilarVideoGroupRow{{MaxDistance: distance, Videos: []apiserver.SimilarVideoRow{
		{MediaObjectID: 1, SizeBytes: 900, DurationMs: 5_400_000, Width: 1920, Height: 1080, RootFolderID: roots[0], RelPath: "A/film.mkv"},
		{MediaObjectID: 2, SizeBytes: 300, RootFolderID: roots[0], RelPath: "B/film.mp4"},
	}}}}, nil
}

// A report nobody has computed yet says so and queues the comparison; a computed one carries its age; the refresh button is for administrators.
func TestSimilarVideos_ReportCarriesItsAgeAndAnEmptyOneQueuesTheComparison(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createCategoryWithRoot(t, "Films", "/media/films")
	fixture.createUser(t, "admin", settings.RoleAdmin)
	fixture.createUser(t, "listener", settings.RoleReadonly)
	admin, listener := fixture.signIn(t, "admin"), fixture.signIn(t, "listener")

	computedAt := func() int64 {
		recorder := fixture.do(authedGet(t, admin, "/api/v1/duplicates/similar-videos"))
		var body struct {
			ComputedAt int64 `json:"computed_at"`
		}
		if recorder.Code != http.StatusOK || json.Unmarshal(recorder.Body.Bytes(), &body) != nil {
			t.Fatalf("status %d, body %s", recorder.Code, recorder.Body)
		}
		return body.ComputedAt
	}
	if got := computedAt(); got != 1_700_000_000 || fixture.similarVideos.refreshes != 0 {
		t.Fatalf("computed report: computed_at %d, refreshes %d; want its age and no refresh", got, fixture.similarVideos.refreshes)
	}
	fixture.similarVideos.notComputed = true
	if got := computedAt(); got != 0 || fixture.similarVideos.refreshes != 1 {
		t.Fatalf("empty report: computed_at %d, refreshes %d; want 0 and one refresh queued", got, fixture.similarVideos.refreshes)
	}
	if recorder := fixture.do(authedPost(t, listener, "/api/v1/duplicates/similar-videos/refresh", "")); recorder.Code != http.StatusForbidden || fixture.similarVideos.refreshes != 1 {
		t.Fatalf("refresh as a listener: status %d, refreshes %d; want 403 and none queued", recorder.Code, fixture.similarVideos.refreshes)
	}
	if recorder := fixture.do(authedPost(t, admin, "/api/v1/duplicates/similar-videos/refresh", "")); recorder.Code != http.StatusNoContent || fixture.similarVideos.refreshes != 2 {
		t.Fatalf("refresh as an administrator: status %d, refreshes %d; want 204 and one more queued", recorder.Code, fixture.similarVideos.refreshes)
	}
}

func TestCategorySimilarVideos_ListsGroupsWithFullPaths(t *testing.T) {
	fixture := newWorksFixture(t)
	category, _ := fixture.createCategoryWithRoot(t, "Films", "/media/films")
	user := fixture.createUser(t, "listener", settings.RoleReadonly)
	if err := fixture.cache.SetCategoryAccess(t.Context(), user.ID, category.ID, settings.PermissionRead); err != nil {
		t.Fatalf("SetCategoryAccess: %v", err)
	}
	cookies := fixture.signIn(t, "listener")

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/categories/1/similar-videos"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d, body %s", recorder.Code, recorder.Body)
	}
	var body struct {
		Groups []struct {
			MaxDistance int `json:"max_distance"`
			Videos      []struct {
				Path string `json:"path"`
			} `json:"videos"`
		} `json:"groups"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Groups) != 1 || body.Groups[0].MaxDistance != 8 || len(body.Groups[0].Videos) != 2 || body.Groups[0].Videos[1].Path != "/media/films/B/film.mp4" {
		t.Errorf("report = %+v, want one group of two with full paths", body)
	}
}

func TestCategorySimilarVideos_ALibraryTheCallerCannotReadIs404(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createCategoryWithRoot(t, "Private", "/media/private")
	fixture.createUser(t, "listener", settings.RoleReadonly)
	cookies := fixture.signIn(t, "listener")
	if recorder := fixture.do(authedGet(t, cookies, "/api/v1/categories/1/similar-videos")); recorder.Code != http.StatusNotFound {
		t.Fatalf("status %d, want 404", recorder.Code)
	}
}

func TestCategorySimilarVideos_TheLevelReachesTheFinderAndAnUnknownOneIs400(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createCategoryWithRoot(t, "Films", "/media/films")
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/categories/1/similar-videos?level=high"))
	if recorder.Code != http.StatusOK || !bytes.Contains(recorder.Body.Bytes(), []byte(`"max_distance":4`)) {
		t.Errorf("level=high: status %d, body %s, want the finder asked at 4 bits", recorder.Code, recorder.Body)
	}
	if recorder := fixture.do(authedGet(t, cookies, "/api/v1/categories/1/similar-videos?level=wild")); recorder.Code != http.StatusBadRequest {
		t.Errorf("level=wild: status %d, want 400", recorder.Code)
	}
}

func TestSimilarVideos_AcrossLibrariesIsForAdministratorsAndNamesEachLibrary(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createCategoryWithRoot(t, "Films", "/media/films")
	fixture.createUser(t, "listener", settings.RoleReadonly)
	if recorder := fixture.do(authedGet(t, fixture.signIn(t, "listener"), "/api/v1/duplicates/similar-videos")); recorder.Code != http.StatusForbidden {
		t.Fatalf("listener: status %d, want 403", recorder.Code)
	}
	fixture.createUser(t, "admin", settings.RoleAdmin)
	if err := fixture.cache.SetVideoPerceptualHash(t.Context(), fixture.clock, true); err != nil {
		t.Fatal(err)
	}
	recorder := fixture.do(authedGet(t, fixture.signIn(t, "admin"), "/api/v1/duplicates/similar-videos"))
	var body struct {
		HashingEnabled bool `json:"hashing_enabled"`
		Groups         []struct {
			Videos []struct {
				CategoryID int64 `json:"category_id"`
				Width      int64 `json:"width"`
			} `json:"videos"`
		} `json:"groups"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil || recorder.Code != http.StatusOK {
		t.Fatalf("admin: status %d, body %s, err %v", recorder.Code, recorder.Body, err)
	}
	if !body.HashingEnabled || len(body.Groups) != 1 || body.Groups[0].Videos[0].CategoryID != 1 || body.Groups[0].Videos[0].Width != 1920 {
		t.Errorf("report = %+v, want hashing on and the first video in library 1 at width 1920", body)
	}
}

// manyGroups is five groups, two of them freeing the same, in no particular order.
func manyGroups() []apiserver.DuplicateGroupRow {
	var groups []apiserver.DuplicateGroupRow
	for i, size := range []int64{10, 40, 30, 40, 20} {
		first := int64(20 - 2*i)
		groups = append(groups, apiserver.DuplicateGroupRow{Title: strconv.Itoa(i), Copies: []apiserver.DuplicateCopyRow{
			{MediaObjectID: first, SizeBytes: 100}, {MediaObjectID: first + 1, SizeBytes: size},
		}})
	}
	return groups
}

// The pages walk every group once, most to free first, and groups gone between two pages move nothing.
func TestCategoryDuplicates_PagesThroughEveryGroupOfTheReport(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.duplicates.groups = manyGroups()
	category, _ := fixture.createCategoryWithRoot(t, "Music", "/media/music")
	user := fixture.createUser(t, "listener", settings.RoleReadonly)
	if err := fixture.cache.SetCategoryAccess(t.Context(), user.ID, category.ID, settings.PermissionRead); err != nil {
		t.Fatalf("SetCategoryAccess: %v", err)
	}
	cookies := fixture.signIn(t, "listener")
	type page struct {
		Total       int    `json:"total"`
		Reclaimable int64  `json:"reclaimable_bytes"`
		Next        string `json:"next_cursor"`
		Checking    bool   `json:"checking"`
		Groups      []struct {
			Title string `json:"title"`
		} `json:"groups"`
	}
	read := func(cursor string) page {
		var body page
		for range 2000 {
			body = page{}
			recorder := fixture.do(authedGet(t, cookies, "/api/v1/categories/1/duplicates?limit=2&cursor="+cursor))
			if recorder.Code != http.StatusOK {
				t.Fatalf("status %d, body %s", recorder.Code, recorder.Body)
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if !body.Checking {
				break
			}
			time.Sleep(time.Millisecond)
		}
		return body
	}
	var titles []string
	for cursor, pages := "", 0; pages < 5; pages++ {
		got := read(cursor)
		if got.Total != 5 || got.Reclaimable != 140 {
			t.Fatalf("total %d, reclaimable %d; want the whole report's 5 and 140", got.Total, got.Reclaimable)
		}
		for _, group := range got.Groups {
			titles = append(titles, group.Title)
		}
		if cursor = got.Next; cursor == "" {
			break
		}
	}
	if want := []string{"3", "1", "2", "4", "0"}; !slices.Equal(titles, want) {
		t.Errorf("walked %v, want %v", titles, want)
	}
	// The first page's groups are dealt with, the cursor's own among them: the next page starts where it did.
	next := read("").Next
	fixture.duplicates.groups = slices.DeleteFunc(manyGroups(), func(g apiserver.DuplicateGroupRow) bool { return g.Title == "1" || g.Title == "3" })
	fixture.do(authedGet(t, cookies, "/api/v1/categories/1/duplicates?refresh=true"))
	var rest []string
	for _, group := range read(next).Groups {
		rest = append(rest, group.Title)
	}
	if want := []string{"2", "4"}; !slices.Equal(rest, want) {
		t.Errorf("after the first page's groups went: %v, want %v", rest, want)
	}
	if recorder := fixture.do(authedGet(t, cookies, "/api/v1/categories/1/duplicates?cursor=%21")); recorder.Code != http.StatusBadRequest {
		t.Errorf("a broken cursor answered %d", recorder.Code)
	}
}
