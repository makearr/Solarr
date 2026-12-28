package apiserver_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

type fakeScans struct{ rows []gen.ScanRun }

func (f *fakeScans) RunningScans(context.Context) ([]gen.ScanRun, error) { return f.rows, nil }

type fakeStatistics struct {
	view      apiserver.StatisticsView
	fileRates []apiserver.FileRateView
}

func (f *fakeStatistics) CategoryStatistics(context.Context, int64) (apiserver.StatisticsView, error) {
	return f.view, nil
}

// blockTag keeps the read-only account of a visibleWorksFixture from the works carrying the tag.
func blockTag(t *testing.T, fixture worksFixture, carrying ...int64) {
	t.Helper()
	fixture.workEditor.carrying = map[int64]bool{}
	for _, id := range carrying {
		fixture.workEditor.carrying[id] = true
	}
	for _, user := range fixture.cache.Snapshot().Users() {
		if user.Role != settings.RoleReadonly {
			continue
		}
		if err := fixture.cache.SetUserBlockedTags(t.Context(), user.ID, []settings.UserBlockedTag{{TagID: 1, Name: "Rock"}}); err != nil {
			t.Fatal(err)
		}
	}
}

// Every list naming works leaves out the ones the account is kept from, not only the library itself.
func TestListsNamingWorks_LeaveOutTheOnesAnAccountIsKeptFrom(t *testing.T) {
	fixture, cookies := visibleWorksFixture(t)
	cipher, err := secrets.New(testArrCipherKey())
	if err != nil {
		t.Fatal(err)
	}
	fixture.cache.EnableSecrets(cipher)
	one, two := int64(1), int64(2)
	fixture.calendar.rows = []apiserver.CalendarRow{
		{WorkID: 1, Title: "Open Harbour", ReleaseDate: "1970-01-05"}, {WorkID: 2, Title: "Shut Harbour", ReleaseDate: "1970-01-05"},
	}
	fixture.queue.rows = []apiserver.QueueRow{{ID: 1, WorkID: &one, WorkTitle: "Open Harbour", CategoryID: 1}, {ID: 2, WorkID: &two, WorkTitle: "Shut Harbour", CategoryID: 1}}
	fixture.queue.held = []apiserver.HeldRow{{WorkID: &two, WorkTitle: "Shut Harbour", CategoryID: 1}}
	fixture.wantedParts.missing = []apiserver.WantedPartRow{{PartID: 1, WorkID: 1, WorkTitle: "Open Harbour"}, {PartID: 2, WorkID: 2, WorkTitle: "Shut Harbour"}}
	fixture.subtitles.missing = []apiserver.MissingSubtitleRow{{WorkID: 1, Title: "Open Harbour"}, {WorkID: 2, Title: "Shut Harbour"}}
	fixture.subtitles.byLibrary = map[int64][]apiserver.MissingSubtitleRow{1: {{MediaObjectID: 1, WorkID: 1, Title: "Open Harbour"}, {MediaObjectID: 2, WorkID: 2, Title: "Shut Harbour"}}}
	fixture.similarVideos.groups = []apiserver.SimilarVideoGroupRow{
		{Videos: []apiserver.SimilarVideoRow{{WorkID: 1, WorkTitle: "Open Harbour"}, {WorkID: 1, WorkTitle: "Open Harbour"}}},
		{Videos: []apiserver.SimilarVideoRow{{WorkID: 1, WorkTitle: "Lone Harbour"}, {WorkID: 2, WorkTitle: "Shut Harbour"}}},
	}
	fixture.statistics.view = apiserver.StatisticsView{
		SeriesSize:   []apiserver.StatisticsFigure{{Key: "1|Open Harbour", Value: 5}, {Key: "2|Shut Harbour", Value: 9}},
		SeriesGaps:   []apiserver.StatisticsFigure{{Key: "2|Shut Harbour", Value: 9}},
		MostSearched: []apiserver.StatisticsFigure{{Key: "2|||Shut Harbour", Value: 9}},
		WorstFiles:   []apiserver.StatisticsFigure{{Key: "tv|2||9|Shut Harbour", Value: 9}},
	}
	fixture.statistics.fileRates = []apiserver.FileRateView{{WorkID: 1, Title: "Open Harbour", OverallBitrate: 1_000_000}, {WorkID: 2, Title: "Shut Harbour", OverallBitrate: 1_000_000}}
	kbps := int64(256)
	target, err := fixture.cache.CreateQualityTarget(t.Context(), settings.QualityTarget{Name: "Small", MediaType: "music", AudioCodec: "aac", Container: "m4a", BitrateKbps: &kbps})
	if err != nil {
		t.Fatal(err)
	}
	if err := fixture.cache.SetCategoryQuality(t.Context(), 1, nil, nil, &target.ID); err != nil {
		t.Fatal(err)
	}
	token := feedToken(t, fixture.do(authedPost(t, cookies, "/api/v1/me/calendar-feed", "")))
	targets := []string{
		"/api/v1/calendar/feed.ics?token=" + token, "/api/v1/queue", "/api/v1/wanted/parts?category_id=1", "/api/v1/categories/1/subtitles/missing", "/api/v1/subtitles/missing",
		"/api/v1/categories/1/similar-videos", "/api/v1/categories/1/statistics",
		"/api/v1/categories/1/target-size",
	}
	for _, target := range targets {
		if body := fixture.do(authedGet(t, cookies, target)).Body.String(); !strings.Contains(body, "Open Harbour") || !strings.Contains(body, "Shut Harbour") {
			t.Fatalf("GET %s before the block does not show both: %s", target, body)
		}
	}
	blockTag(t, fixture, 2)
	for _, target := range targets {
		recorder := fixture.do(authedGet(t, cookies, target))
		body := recorder.Body.String()
		if recorder.Code != http.StatusOK || !strings.Contains(body, "Open Harbour") || strings.Contains(body, "Shut Harbour") || strings.Contains(body, "Lone Harbour") {
			t.Errorf("GET %s = %d %s, want only the open one", target, recorder.Code, body)
		}
	}
}

func TestMissingSubtitles_ClampsItsPage(t *testing.T) {
	fixture, cookies := visibleWorksFixture(t)
	for limit, want := range map[string]int{"": 50, "?limit=-1": 1, "?limit=9000": 200} {
		if recorder := fixture.do(authedGet(t, cookies, "/api/v1/categories/1/subtitles/missing"+limit)); recorder.Code != http.StatusOK || fixture.subtitles.missingLimit != want {
			t.Errorf("limit %q = %d, read %d, want %d", limit, recorder.Code, fixture.subtitles.missingLimit, want)
		}
	}
}

// A scan and a move name paths and titles, which an account sees only of its own libraries.
func TestScansAndMoves_ShowAnAccountNothingOfOtherLibraries(t *testing.T) {
	fixture, listener := visibleWorksFixture(t)
	_, hidden := fixture.createCategoryWithRoot(t, "Private", "/media/private")
	fixture.createUser(t, "admin", settings.RoleAdmin)
	admin := fixture.signIn(t, "admin")
	fixture.scans.rows = []gen.ScanRun{{Library: "Music", Path: "/media/music", RootFolderId: 1}, {Library: "Private", Path: "/media/private", RootFolderId: hidden.ID}}
	fixture.moveJobs.rows = []apiserver.MoveJobRow{{ID: 1, Error: "/media/private/x", TypeChange: &apiserver.MoveJobTypeChange{Title: "Shut Harbour"}}}
	for _, test := range []struct {
		target, secret string
	}{{"/api/v1/scans", "/media/private"}, {"/api/v1/moves", "/media/private"}, {"/api/v1/moves", "Shut Harbour"}} {
		if body := fixture.do(authedGet(t, admin, test.target)).Body.String(); !strings.Contains(body, test.secret) {
			t.Fatalf("GET %s as administrator lacks %q: %s", test.target, test.secret, body)
		}
		recorder := fixture.do(authedGet(t, listener, test.target))
		if recorder.Code != http.StatusOK || strings.Contains(recorder.Body.String(), test.secret) {
			t.Errorf("GET %s = %d %s, want it without %q", test.target, recorder.Code, recorder.Body, test.secret)
		}
	}
	if body := fixture.do(authedGet(t, listener, "/api/v1/scans")).Body.String(); !strings.Contains(body, "/media/music") {
		t.Errorf("the account's own library is missing: %s", body)
	}
}

// The library-wide list goes on where the last page ended, in the next library once one is through.
func TestSubtitlesMissing_PagesAcrossLibraries(t *testing.T) {
	fixture, limited := visibleWorksFixture(t)
	second, _ := fixture.createCategoryWithRoot(t, "Shorts", "/media/shorts")
	user := fixture.createUser(t, "both", settings.RoleReadonly)
	for _, id := range []int64{1, second.ID} {
		if err := fixture.cache.SetCategoryAccess(t.Context(), user.ID, id, settings.PermissionRead); err != nil {
			t.Fatalf("SetCategoryAccess: %v", err)
		}
	}
	cookies := fixture.signIn(t, "both")
	fixture.subtitles.byLibrary = map[int64][]apiserver.MissingSubtitleRow{
		1:         {{MediaObjectID: 3, Title: "First"}, {MediaObjectID: 8, Title: "Second"}},
		second.ID: {{MediaObjectID: 5, Title: "Third"}},
	}
	var titles []string
	cursor := ""
	for pages := 0; pages < 5; pages++ {
		var page struct {
			Items []struct {
				Title      string `json:"title"`
				CategoryID int64  `json:"category_id"`
			} `json:"items"`
			NextCursor string `json:"next_cursor"`
		}
		recorder := fixture.do(authedGet(t, cookies, "/api/v1/subtitles/missing?limit=2&language=en&cursor="+cursor))
		if err := json.Unmarshal(recorder.Body.Bytes(), &page); err != nil || recorder.Code != http.StatusOK {
			t.Fatalf("list = %d %s: %v", recorder.Code, recorder.Body, err)
		}
		for _, item := range page.Items {
			titles = append(titles, fmt.Sprintf("%d %s", item.CategoryID, item.Title))
		}
		if cursor = page.NextCursor; cursor == "" {
			break
		}
	}
	want := []string{"1 First", "1 Second", fmt.Sprintf("%d Third", second.ID)}
	if !slices.Equal(titles, want) {
		t.Errorf("listed %v, want %v", titles, want)
	}
	// A library the caller may not read is neither listed nor answered by name.
	if recorder := fixture.do(authedGet(t, limited, fmt.Sprintf("/api/v1/subtitles/missing?category_id=%d", second.ID))); recorder.Code == http.StatusOK {
		t.Errorf("another person's library = %d %s", recorder.Code, recorder.Body)
	}
	if recorder := fixture.do(authedGet(t, limited, "/api/v1/subtitles/missing")); strings.Contains(recorder.Body.String(), "Third") {
		t.Errorf("listed an unreadable library: %s", recorder.Body)
	}
	if recorder := fixture.do(authedGet(t, cookies, "/api/v1/subtitles/missing?cursor=nonsense")); recorder.Code != http.StatusBadRequest {
		t.Errorf("a made-up cursor = %d, want 400", recorder.Code)
	}
}
