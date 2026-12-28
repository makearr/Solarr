package apiserver_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/paginate"
)

// fakeWorkDetailReader mirrors fakeWorksReader: records the id it was called
// with and answers a canned row or error, without a real library.db.
type fakeWorkDetailReader struct {
	row       apiserver.WorkDetailRow
	parts     []apiserver.PartRow
	err       error
	lastID    int64
	lastGroup string
	calls     int
}

func (f *fakeWorkDetailReader) GetWorkDetail(_ context.Context, id int64) (apiserver.WorkDetailRow, error) {
	f.calls++
	f.lastID = id
	if f.err != nil {
		return apiserver.WorkDetailRow{}, f.err
	}
	return f.row, nil
}

func (f *fakeWorkDetailReader) WorkPlaces(_ context.Context, id int64) ([]int64, []int64, error) {
	f.lastID = id
	return f.row.RootFolderIDs, f.row.CategoryIDs, f.err
}

func (f *fakeWorkDetailReader) WorkFileDetails(context.Context, int64) ([]apiserver.FileDetailRow, error) {
	return nil, nil
}

func (f *fakeWorkDetailReader) ListWorkParts(_ context.Context, id int64, group string, _ paginate.TextCursor, limit int) ([]apiserver.PartRow, error) {
	f.lastID, f.lastGroup = id, group
	if len(f.parts) > limit {
		return f.parts[:limit], f.err
	}
	return f.parts, f.err
}

// Invariant 37: a work under a root folder attached to a category the caller
// cannot read answers 404, indistinguishable from a work that does not exist.
func TestGetWork_UnderARootFolderTheCallerCannotReadAnswers404(t *testing.T) {
	fixture := newWorksFixture(t)
	_, _ = fixture.createCategoryWithRoot(t, "Music", "/media/music")
	_, rootHidden := fixture.createCategoryWithRoot(t, "Private Stash", "/media/private")
	fixture.createUser(t, "listener", settings.RoleReadonly)
	cookies := fixture.signIn(t, "listener")

	fixture.workDetail.row = apiserver.WorkDetailRow{
		ID: 1, MediaType: "music", Title: "Secret Album", SortTitle: "secret album",
		RootFolderIDs: []int64{rootHidden.ID},
	}

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/works/1"))
	if recorder.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404 for a work under a root folder this caller cannot read", recorder.Code)
	}
}

// private/next.md's confirmed bug: a subscription-discovered work has no
// root folder yet (nothing ever calls LinkWorkRootFolder for it), only a
// desired_item.category_id. It must still be reachable through GetWork via
// the category half of ADR-27 visibility, not just the root-folder half.
func TestGetWork_SubscriptionDiscoveredWorkWithNoRootFolderIsVisibleByCategory(t *testing.T) {
	fixture := newWorksFixture(t)
	visible, _ := fixture.createCategoryWithRoot(t, "Music", "/media/music")
	user := fixture.createUser(t, "listener", settings.RoleReadonly)
	if err := fixture.cache.SetCategoryAccess(t.Context(), user.ID, visible.ID, settings.PermissionRead); err != nil {
		t.Fatalf("SetCategoryAccess: %v", err)
	}
	cookies := fixture.signIn(t, "listener")

	fixture.workDetail.row = apiserver.WorkDetailRow{
		ID: 1, MediaType: "music", Title: "Subscribed Album", SortTitle: "subscribed album",
		CategoryIDs: []int64{visible.ID},
	}

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/works/1"))
	if recorder.Code != http.StatusOK {
		t.Errorf("status = %d, want 200: a work with no root folder but a visible category must be reachable", recorder.Code)
	}
}

// The category half must not leak, either: a work whose only desired_item
// belongs to a category the caller cannot read must still answer 404, the
// same as the root-folder half already does.
func TestGetWork_SubscriptionDiscoveredWorkInAnUnreadableCategoryAnswers404(t *testing.T) {
	fixture := newWorksFixture(t)
	_, _ = fixture.createCategoryWithRoot(t, "Music", "/media/music")
	_, _ = fixture.createCategoryWithRoot(t, "Private Stash", "/media/private")
	fixture.createUser(t, "listener", settings.RoleReadonly)
	cookies := fixture.signIn(t, "listener")

	fixture.workDetail.row = apiserver.WorkDetailRow{
		ID: 1, MediaType: "music", Title: "Secret Subscribed Album", SortTitle: "secret subscribed album",
		CategoryIDs: []int64{2},
	}

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/works/1"))
	if recorder.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404 for a desired_item category this caller cannot read", recorder.Code)
	}
}

func TestGetWork_UnderAVisibleRootFolderAnswers200WithFullShape(t *testing.T) {
	fixture := newWorksFixture(t)
	visible, rootVisible := fixture.createCategoryWithRoot(t, "Music", "/media/music")
	user := fixture.createUser(t, "listener", settings.RoleReadonly)
	if err := fixture.cache.SetCategoryAccess(t.Context(), user.ID, visible.ID, settings.PermissionRead); err != nil {
		t.Fatalf("SetCategoryAccess: %v", err)
	}
	cookies := fixture.signIn(t, "listener")

	year := int64(1997)
	fixture.workDetail.row = apiserver.WorkDetailRow{
		ID: 1, MediaType: "music", Title: "KI Pecezinu", SortTitle: "ki pecezinu", Year: &year,
		AddedAt: fixture.clock.Now(), UpdatedAt: fixture.clock.Now(),
		ExternalIDs: []apiserver.ExternalIDRow{{Provider: "musicbrainz:release-group", ExternalID: "rg-1"}},
		Editions: []apiserver.EditionRow{
			{ID: 10, Kind: "official", Label: "release-1", IsDefault: true,
				ExternalIDs: []apiserver.ExternalIDRow{{Provider: "musicbrainz:release", ExternalID: "release-1"}}},
		},
		PartCount:     1,
		RootFolderIDs: []int64{rootVisible.ID},
	}

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/works/1"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d (%s)", recorder.Code, recorder.Body)
	}
	if fixture.workDetail.lastID != 1 {
		t.Errorf("GetWorkDetail called with id %d, want 1", fixture.workDetail.lastID)
	}

	var body struct {
		ID          int64  `json:"id"`
		Title       string `json:"title"`
		Year        *int   `json:"year"`
		ExternalIDs []struct {
			Provider   string `json:"provider"`
			ExternalID string `json:"external_id"`
		} `json:"external_ids"`
		Editions []struct {
			ID          int64  `json:"id"`
			Kind        string `json:"kind"`
			Label       string `json:"label"`
			IsDefault   bool   `json:"is_default"`
			ExternalIDs []struct {
				Provider   string `json:"provider"`
				ExternalID string `json:"external_id"`
			} `json:"external_ids"`
		} `json:"editions"`
		PartCount int64 `json:"part_count"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if body.ID != 1 || body.Title != "KI Pecezinu" || body.Year == nil || *body.Year != 1997 {
		t.Fatalf("body = %+v, want id 1, title KI Pecezinu, year 1997", body)
	}
	if len(body.ExternalIDs) != 1 || body.ExternalIDs[0].Provider != "musicbrainz:release-group" {
		t.Errorf("external_ids = %+v, want the one work-level external id", body.ExternalIDs)
	}
	if len(body.Editions) != 1 || body.Editions[0].Label != "release-1" || len(body.Editions[0].ExternalIDs) != 1 {
		t.Errorf("editions = %+v, want the one edition with its own external id", body.Editions)
	}
	if body.PartCount != 1 {
		t.Errorf("part_count = %d, want 1", body.PartCount)
	}
}

func TestGetWork_RendersDescriptionOnDiskCreditsAndGenres(t *testing.T) {
	fixture := newWorksFixture(t)
	visible, rootVisible := fixture.createCategoryWithRoot(t, "Music", "/media/music")
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")
	_ = visible

	description := "1973 studio album by Dipa Cogaf."
	fixture.workDetail.row = apiserver.WorkDetailRow{
		ID: 1, MediaType: "music", Title: "The Fura Husu of the Teke", SortTitle: "dark side of the moon",
		Description: &description, OnDisk: true,
		AddedAt: fixture.clock.Now(), UpdatedAt: fixture.clock.Now(),
		Credits:       []apiserver.CreditRow{{PersonID: 5, PersonName: "Dipa Cogaf", Role: "artist"}},
		Genres:        []string{"progressive rock", "art rock"},
		RootFolderIDs: []int64{rootVisible.ID},
	}

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/works/1"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d (%s)", recorder.Code, recorder.Body)
	}

	var body struct {
		Description *string `json:"description"`
		OnDisk      bool    `json:"on_disk"`
		Credits     []struct {
			PersonID   int64  `json:"person_id"`
			PersonName string `json:"person_name"`
			Role       string `json:"role"`
		} `json:"credits"`
		Genres []string `json:"genres"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if body.Description == nil || *body.Description != description {
		t.Errorf("description = %v, want %q", body.Description, description)
	}
	if !body.OnDisk {
		t.Error("on_disk = false, want true")
	}
	if len(body.Credits) != 1 || body.Credits[0].PersonName != "Dipa Cogaf" || body.Credits[0].Role != "artist" {
		t.Errorf("credits = %+v, want Dipa Cogaf's artist credit", body.Credits)
	}
	if len(body.Genres) != 2 || body.Genres[0] != "progressive rock" {
		t.Errorf("genres = %+v, want both genres in order", body.Genres)
	}
}

func TestGetWork_SaysWhetherOnlyAMediaServerAnswered(t *testing.T) {
	fixture := newWorksFixture(t)
	_, rootVisible := fixture.createCategoryWithRoot(t, "Shows", "/media/tv")
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")
	for _, provisional := range []bool{true, false} {
		fixture.workDetail.row = apiserver.WorkDetailRow{
			ID: 1, MediaType: "tv", Title: "Example Show", SortTitle: "example show",
			AddedAt: fixture.clock.Now(), UpdatedAt: fixture.clock.Now(), RootFolderIDs: []int64{rootVisible.ID}, Provisional: provisional,
		}
		recorder := fixture.do(authedGet(t, cookies, "/api/v1/works/1"))
		if recorder.Code != http.StatusOK {
			t.Fatalf("status %d (%s)", recorder.Code, recorder.Body)
		}
		var body struct {
			Provisional *bool `json:"provisional"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if body.Provisional == nil || *body.Provisional != provisional {
			t.Errorf("provisional = %v, want %v", body.Provisional, provisional)
		}
	}
}

func TestGetWork_MalformedIDAnswers400(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/works/not-a-number"))
	if recorder.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400 for a non-numeric id", recorder.Code)
	}
}

func TestGetWork_MissingWorkAnswers404(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")
	fixture.workDetail.err = sql.ErrNoRows

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/works/404"))
	if recorder.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404 for an id that does not exist", recorder.Code)
	}
}

type fakeSubtitleService struct {
	rows       []apiserver.SubtitleFileRow
	downloaded []apiserver.SubtitleChoiceRow
	blocked    []apiserver.SubtitleChoiceRow
	asked      string

	missing      []apiserver.MissingSubtitleRow
	missingLimit int
	// byLibrary answers MissingIn, one row a page; asked records what it was asked.
	byLibrary   map[int64][]apiserver.MissingSubtitleRow
	askedMissed []string
}

func (f *fakeSubtitleService) MissingIn(_ context.Context, categoryID, afterID int64, language string, limit int) ([]apiserver.MissingSubtitleRow, int64, error) {
	f.askedMissed = append(f.askedMissed, fmt.Sprintf("%d after %d %q", categoryID, afterID, language))
	var rows []apiserver.MissingSubtitleRow
	for _, row := range f.byLibrary[categoryID] {
		if row.MediaObjectID <= afterID {
			continue
		}
		if len(rows) == limit {
			return rows, rows[len(rows)-1].MediaObjectID, nil
		}
		rows = append(rows, row)
	}
	return rows, 0, nil
}

func (f *fakeSubtitleService) SearchSubtitles(_ context.Context, _, _ int64, language string, forced bool, hearingImpaired string) ([]apiserver.SubtitleCandidateRow, []string, string, error) {
	f.asked = hearingImpaired
	return []apiserver.SubtitleCandidateRow{
		{Provider: "subdl", ID: "abc", Language: language, Forced: forced, Score: 72, Components: []apiserver.SubtitleComponentRow{{Name: "release_group", Points: 20}}},
		{Provider: "subdl", ID: "old", Language: language, Rejected: "blocked"},
	}, []string{"subdl"}, "only", nil
}

func (f *fakeSubtitleService) DownloadSubtitle(_ context.Context, _ int64, choice apiserver.SubtitleChoiceRow) (apiserver.SubtitleTrackRow, error) {
	if choice.ID == "taken" {
		return apiserver.SubtitleTrackRow{}, apiserver.ErrSubtitleTaken
	}
	f.downloaded = append(f.downloaded, choice)
	return apiserver.SubtitleTrackRow{Sidecar: true, FileName: "film.en.srt", Language: choice.Language, Format: "srt"}, nil
}

func (f *fakeSubtitleService) BlockSubtitle(_ context.Context, _ int64, choice apiserver.SubtitleChoiceRow) error {
	f.blocked = append(f.blocked, choice)
	return nil
}

func (f *fakeSubtitleService) Missing(_ context.Context, _, _ int64, limit int) ([]apiserver.MissingSubtitleRow, int64, error) {
	f.missingLimit = limit
	return f.missing, 0, nil
}

// Every fixture library is "music", so the fake counts it as video.
func (f *fakeSubtitleService) VideoLibrary(mediaType string) bool {
	return mediaType == "movie" || mediaType == "music"
}

func (f *fakeSubtitleService) WorkSubtitles(context.Context, int64) ([]apiserver.SubtitleFileRow, error) {
	return f.rows, nil
}

// A work under a root folder the caller cannot read has no subtitle list for them either; one they may read lists each file's tracks.
func TestGetWorkSubtitles_ListsTheTracksOfAVisibleWorkAndHidesOthers(t *testing.T) {
	fixture := newWorksFixture(t)
	films, visible := fixture.createCategoryWithRoot(t, "Films", "/media/films")
	_, hidden := fixture.createCategoryWithRoot(t, "Private Stash", "/media/private")
	user := fixture.createUser(t, "listener", settings.RoleReadonly)
	if err := fixture.cache.SetCategoryAccess(t.Context(), user.ID, films.ID, settings.PermissionRead); err != nil {
		t.Fatal(err)
	}
	cookies := fixture.signIn(t, "listener")
	fixture.subtitles.rows = []apiserver.SubtitleFileRow{{
		MediaObjectID: 31, RootFolderID: visible.ID, RelPath: "a/film.mkv",
		Tracks: []apiserver.SubtitleTrackRow{{Language: "en", Format: "subrip"}, {Sidecar: true, FileName: "film.de.forced.srt", Language: "de", Forced: true, Format: "srt"}},
	}}

	fixture.workDetail.row = apiserver.WorkDetailRow{ID: 1, MediaType: "movie", Title: "Invented Film", RootFolderIDs: []int64{hidden.ID}}
	if recorder := fixture.do(authedGet(t, cookies, "/api/v1/works/1/subtitles")); recorder.Code != http.StatusNotFound {
		t.Errorf("hidden work: status = %d, want 404", recorder.Code)
	}
	fixture.workDetail.row = apiserver.WorkDetailRow{ID: 1, MediaType: "movie", Title: "Invented Film", RootFolderIDs: []int64{visible.ID}}
	recorder := fixture.do(authedGet(t, cookies, "/api/v1/works/1/subtitles"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body)
	}
	var body struct {
		Files []struct {
			MediaObjectID int64 `json:"media_object_id"`
			Path          string
			Tracks        []struct {
				Source, Language string
				Forced           bool
			}
		}
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Files) != 1 || body.Files[0].Path != "/media/films/a/film.mkv" || len(body.Files[0].Tracks) != 2 ||
		body.Files[0].Tracks[1].Source != "sidecar" || !body.Files[0].Tracks[1].Forced || body.Files[0].Tracks[1].Language != "de" {
		t.Errorf("body = %+v", body)
	}
}

func putSubtitles(t *testing.T, cookies []*http.Cookie, target, body string) *http.Request {
	t.Helper()
	request := httptest.NewRequest(http.MethodPut, target, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	for _, cookie := range cookies {
		request.AddCookie(cookie)
	}
	return request
}

// A library's profile is saved and listed back, an invalid one changes nothing, and a reader may not touch the settings.
func TestSubtitleSettings_SaveAProfileAndListItBack(t *testing.T) {
	fixture := newWorksFixture(t)
	films, _ := fixture.createCategoryWithRoot(t, "Films", "/media/films")
	fixture.createUser(t, "admin", settings.RoleAdmin)
	fixture.createUser(t, "listener", settings.RoleReadonly)
	admin, reader := fixture.signIn(t, "admin"), fixture.signIn(t, "listener")
	target := fmt.Sprintf("/api/v1/settings/subtitles/libraries/%d", films.ID)

	if recorder := fixture.do(putSubtitles(t, reader, target, `{"enabled":true,"languages":["en"],"forced":"ignore","hearing_impaired":"any","min_score":60}`)); recorder.Code != http.StatusForbidden {
		t.Errorf("reader: status = %d, want 403", recorder.Code)
	}
	if recorder := fixture.do(putSubtitles(t, admin, target, `{"enabled":true,"languages":["english"],"forced":"ignore","hearing_impaired":"any","min_score":60}`)); recorder.Code != http.StatusBadRequest {
		t.Errorf("bad language: status = %d, want 400", recorder.Code)
	}
	if recorder := fixture.do(putSubtitles(t, admin, target, `{"enabled":true,"languages":["en","de"],"forced":"also","hearing_impaired":"only","min_score":70}`)); recorder.Code != http.StatusOK {
		t.Fatalf("save: status = %d, body %s", recorder.Code, recorder.Body)
	}
	recorder := fixture.do(authedGet(t, admin, "/api/v1/settings/subtitles"))
	var body struct {
		Providers []struct{ Key string }
		Libraries []struct {
			Enabled         bool
			Languages       []string
			Forced          string
			HearingImpaired string `json:"hearing_impaired"`
			MinScore        int    `json:"min_score"`
		}
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Providers) == 0 || len(body.Libraries) != 1 {
		t.Fatalf("body = %s", recorder.Body)
	}
	got := body.Libraries[0]
	if !got.Enabled || !slices.Equal(got.Languages, []string{"en", "de"}) || got.Forced != "also" || got.HearingImpaired != "only" || got.MinScore != 70 {
		t.Errorf("library = %+v", got)
	}
}

func postJSON(t *testing.T, cookies []*http.Cookie, target, body string) *http.Request {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	for _, cookie := range cookies {
		request.AddCookie(cookie)
	}
	return request
}

// Searching, downloading and blocking a subtitle need the permission to add to the work's library; a reader gets none of them.
func TestSubtitleActions_NeedAddPermissionAndReachTheService(t *testing.T) {
	fixture := newWorksFixture(t)
	films, root := fixture.createCategoryWithRoot(t, "Films", "/media/films")
	reader := fixture.createUser(t, "reader", settings.RoleReadonly)
	adder := fixture.createUser(t, "adder", settings.RoleReadonly)
	if err := fixture.cache.SetCategoryAccess(t.Context(), reader.ID, films.ID, settings.PermissionRead); err != nil {
		t.Fatal(err)
	}
	if err := fixture.cache.SetCategoryAccess(t.Context(), adder.ID, films.ID, settings.PermissionAdd); err != nil {
		t.Fatal(err)
	}
	fixture.workDetail.row = apiserver.WorkDetailRow{ID: 1, MediaType: "movie", Title: "Invented Film", RootFolderIDs: []int64{root.ID}, CategoryIDs: []int64{films.ID}}
	readerCookies, adderCookies := fixture.signIn(t, "reader"), fixture.signIn(t, "adder")
	choice := `{"media_object_id":9,"provider":"subdl","id":"abc","language":"en","forced":true}`

	for _, request := range []*http.Request{
		authedGet(t, readerCookies, "/api/v1/works/1/subtitles/search?media_object_id=9&language=en"),
		postJSON(t, readerCookies, "/api/v1/works/1/subtitles/download", choice),
		postJSON(t, readerCookies, "/api/v1/works/1/subtitles/block", choice),
	} {
		if recorder := fixture.do(request); recorder.Code != http.StatusForbidden && recorder.Code != http.StatusNotFound {
			t.Errorf("%s %s as reader: status = %d, want a refusal", request.Method, request.URL.Path, recorder.Code)
		}
	}
	if len(fixture.subtitles.downloaded)+len(fixture.subtitles.blocked) != 0 {
		t.Fatal("a reader reached the service")
	}

	recorder := fixture.do(authedGet(t, adderCookies, "/api/v1/works/1/subtitles/search?media_object_id=9&language=en&forced=true&hearing_impaired=ignore"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("search: status = %d, body %s", recorder.Code, recorder.Body)
	}
	var found struct {
		Candidates []struct {
			ID       string
			Score    int
			Rejected string
			Forced   bool
		}
		FailedProviders []string `json:"failed_providers"`
		Rule            string   `json:"hearing_impaired_rule"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &found); err != nil {
		t.Fatal(err)
	}
	if len(found.Candidates) != 2 || found.Candidates[0].Score != 72 || !found.Candidates[0].Forced || found.Candidates[1].Rejected != "blocked" || !slices.Equal(found.FailedProviders, []string{"subdl"}) || found.Rule != "only" || fixture.subtitles.asked != "ignore" {
		t.Errorf("search body = %s", recorder.Body)
	}
	if recorder := fixture.do(authedGet(t, adderCookies, "/api/v1/works/1/subtitles/search?media_object_id=9&language=english")); recorder.Code != http.StatusBadRequest {
		t.Errorf("a long language: status = %d, want 400", recorder.Code)
	}
	if recorder := fixture.do(postJSON(t, adderCookies, "/api/v1/works/1/subtitles/download", choice)); recorder.Code != http.StatusOK {
		t.Errorf("download: status = %d, body %s", recorder.Code, recorder.Body)
	}
	if recorder := fixture.do(postJSON(t, adderCookies, "/api/v1/works/1/subtitles/download", `{"media_object_id":9,"provider":"subdl","id":"taken","language":"en"}`)); recorder.Code != http.StatusConflict {
		t.Errorf("a name already taken: status = %d, want 409", recorder.Code)
	}
	if recorder := fixture.do(postJSON(t, adderCookies, "/api/v1/works/1/subtitles/block", choice)); recorder.Code != http.StatusNoContent {
		t.Errorf("block: status = %d", recorder.Code)
	}
	if len(fixture.subtitles.downloaded) != 1 || !fixture.subtitles.downloaded[0].Forced || len(fixture.subtitles.blocked) != 1 || fixture.subtitles.blocked[0].ID != "abc" {
		t.Errorf("service saw downloads %+v, blocks %+v", fixture.subtitles.downloaded, fixture.subtitles.blocked)
	}
}
