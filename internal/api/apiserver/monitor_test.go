package apiserver_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/settings"
)

// fakeWorksMonitor records calls and answers a canned result or error,
// without a real library.db.
type fakeWorksMonitor struct {
	wanted apiserver.WantedRow
	err    error

	groups       []apiserver.GroupRow
	lastScope    *apiserver.MonitorScope
	setWorkCalls int

	removeResult      apiserver.RemoveWorkResult
	removeWorkID      int64
	removeDeleteFiles bool
	removeCalls       int

	removePartCall *removePartCall

	lastTrackPartID int64
	lastTrackWanted *bool
	setTrackCalls   int

	bulkCount             int64
	bulkChanged           []int64
	bulkErr               error
	lastBulkRootFolderIDs []int64
	lastBulkCategoryIDs   []int64
	lastBulkIDs           []int64
	lastBulkExcludedIDs   []int64
	lastBulkMonitored     *bool
	lastBulkPreview       *bool
	bulkCalls             int
	lastBulkSelection     apiserver.BulkSelection
}

func (f *fakeWorksMonitor) MonitorWork(_ context.Context, _ int64, scope apiserver.MonitorScope) ([]apiserver.GroupRow, error) {
	f.setWorkCalls++
	f.lastScope = &scope
	return f.groups, f.err
}

func (f *fakeWorksMonitor) SetTrackWanted(_ context.Context, _, partID int64, wanted bool) (apiserver.WantedRow, error) {
	f.setTrackCalls++
	f.lastTrackPartID = partID
	f.lastTrackWanted = &wanted
	if f.err != nil {
		return apiserver.WantedRow{}, f.err
	}
	return f.wanted, nil
}

func (f *fakeWorksMonitor) BulkSetMonitored(
	_ context.Context, selection apiserver.BulkSelection, monitored, preview bool,
) (apiserver.BulkMonitorOutcome, error) {
	f.bulkCalls++
	f.lastBulkRootFolderIDs = selection.RootFolderIDs
	f.lastBulkCategoryIDs = selection.CategoryIDs
	f.lastBulkIDs = selection.IDs
	f.lastBulkExcludedIDs = selection.ExcludedIDs
	f.lastBulkSelection = selection
	f.lastBulkMonitored = &monitored
	f.lastBulkPreview = &preview
	if f.bulkErr != nil {
		return apiserver.BulkMonitorOutcome{}, f.bulkErr
	}
	return apiserver.BulkMonitorOutcome{Matched: f.bulkCount, Changed: f.bulkChanged}, nil
}

func visibleWorksFixture(t *testing.T) (worksFixture, []*http.Cookie) {
	t.Helper()
	fixture := newWorksFixture(t)
	category, root := fixture.createCategoryWithRoot(t, "Music", "/media/music")
	user := fixture.createUser(t, "listener", settings.RoleReadonly)
	if err := fixture.cache.SetCategoryAccess(t.Context(), user.ID, category.ID, settings.PermissionManage); err != nil {
		t.Fatalf("SetCategoryAccess: %v", err)
	}
	cookies := fixture.signIn(t, "listener")
	fixture.workDetail.row = apiserver.WorkDetailRow{
		ID: 1, MediaType: "music", Title: "KI Pecezinu", SortTitle: "ki pecezinu",
		RootFolderIDs: []int64{root.ID},
	}
	return fixture, cookies
}

func TestSetWorkMonitored_TogglesAndReturnsTheGroups(t *testing.T) {
	fixture, cookies := visibleWorksFixture(t)
	required := int64(12)
	fixture.worksMonitor.groups = []apiserver.GroupRow{{Ref: "", Label: "", Wanted: apiserver.WantedRow{
		ID: 5, Monitored: true, RequiredCount: &required, PresentCount: 9, State: "PARTIAL",
	}}}

	recorder := fixture.do(authedPost(t, cookies, "/api/v1/works/1/monitor", `{"monitored":true}`))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if scope := fixture.worksMonitor.lastScope; scope == nil || !scope.Monitored || scope.Group != nil || scope.Parts != nil || scope.Option != "" {
		t.Errorf("scope = %+v, want the whole work monitored", fixture.worksMonitor.lastScope)
	}
	var body struct {
		Groups []struct {
			DesiredItemID int64  `json:"desired_item_id"`
			Monitored     bool   `json:"monitored"`
			RequiredCount *int64 `json:"required_count"`
			PresentCount  int64  `json:"present_count"`
			State         string `json:"state"`
		} `json:"groups"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Groups) != 1 || body.Groups[0].DesiredItemID != 5 || !body.Groups[0].Monitored || body.Groups[0].PresentCount != 9 ||
		body.Groups[0].State != "PARTIAL" || body.Groups[0].RequiredCount == nil || *body.Groups[0].RequiredCount != 12 {
		t.Errorf("body = %+v, want the fake's canned group round-tripped", body)
	}
}

// A group, parts or an option reach the monitor as the scope; without monitored and without an option is refused.
func TestSetWorkMonitored_CarriesTheScope(t *testing.T) {
	fixture, cookies := visibleWorksFixture(t)
	for body, check := range map[string]func(apiserver.MonitorScope) bool{
		`{"monitored":false,"group":"s02"}`:   func(s apiserver.MonitorScope) bool { return s.Group != nil && *s.Group == "s02" && !s.Monitored },
		`{"monitored":true,"parts":[20,21]}`:  func(s apiserver.MonitorScope) bool { return len(s.Parts) == 2 && s.Parts[1] == 21 && s.Monitored },
		`{"option":"future","specials":true}`: func(s apiserver.MonitorScope) bool { return s.Option == "future" && s.Special },
	} {
		fixture.worksMonitor.lastScope = nil
		recorder := fixture.do(authedPost(t, cookies, "/api/v1/works/1/monitor", body))
		if recorder.Code != http.StatusOK || fixture.worksMonitor.lastScope == nil || !check(*fixture.worksMonitor.lastScope) {
			t.Errorf("%s: status %d, scope %+v", body, recorder.Code, fixture.worksMonitor.lastScope)
		}
	}
	if recorder := fixture.do(authedPost(t, cookies, "/api/v1/works/1/monitor", `{"group":"s01"}`)); recorder.Code != http.StatusBadRequest {
		t.Errorf("without monitored or an option: status %d, want 400", recorder.Code)
	}
	fixture.worksMonitor.err = apiserver.ErrInvalidChoice
	if recorder := fixture.do(authedPost(t, cookies, "/api/v1/works/1/monitor", `{"option":"sometimes"}`)); recorder.Code != http.StatusBadRequest {
		t.Errorf("an option the type lacks: status %d, want 400", recorder.Code)
	}
}

// Invariant 37, one level down from GetWork: a work under no readable root
// folder must not be mutable just because its id is known.
func TestSetWorkMonitored_UnderARootFolderTheCallerCannotReadAnswers404(t *testing.T) {
	fixture := newWorksFixture(t)
	_, rootHidden := fixture.createCategoryWithRoot(t, "Private Stash", "/media/private")
	fixture.createUser(t, "listener", settings.RoleReadonly)
	cookies := fixture.signIn(t, "listener")
	fixture.workDetail.row = apiserver.WorkDetailRow{
		ID: 1, MediaType: "music", Title: "Secret Album", SortTitle: "secret album",
		RootFolderIDs: []int64{rootHidden.ID},
	}

	recorder := fixture.do(authedPost(t, cookies, "/api/v1/works/1/monitor", `{"monitored":true}`))
	if recorder.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", recorder.Code)
	}
	if fixture.worksMonitor.setWorkCalls != 0 {
		t.Error("SetWorkMonitored must not be reached for a work the caller cannot even read")
	}
}

func TestSetWorkMonitored_MissingWorkAnswers404(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "listener", settings.RoleReadonly)
	cookies := fixture.signIn(t, "listener")
	fixture.workDetail.err = sql.ErrNoRows

	recorder := fixture.do(authedPost(t, cookies, "/api/v1/works/999/monitor", `{"monitored":true}`))
	if recorder.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", recorder.Code)
	}
}

func TestSetWorkMonitored_MalformedIDAnswers400(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "listener", settings.RoleReadonly)
	cookies := fixture.signIn(t, "listener")

	recorder := fixture.do(authedPost(t, cookies, "/api/v1/works/not-a-number/monitor", `{"monitored":true}`))
	if recorder.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", recorder.Code)
	}
}

// SetTrackWanted is distinct from monitoring parts: it stands up the track's
// own SINGLE desired_item rather than resizing the album's required_count
// (todo 4.4), so it answers 200 with the Wanted shape, not 204.
func TestSetTrackWanted_TogglesAndReturnsTheTracksOwnWantedState(t *testing.T) {
	fixture, cookies := visibleWorksFixture(t)
	fixture.worksMonitor.wanted = apiserver.WantedRow{
		ID: 7, Monitored: true, PresentCount: 0, State: "MISSING",
	}

	recorder := fixture.do(authedPost(t, cookies, "/api/v1/works/1/parts/20/wanted", `{"wanted":true}`))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if fixture.worksMonitor.setTrackCalls != 1 || fixture.worksMonitor.lastTrackPartID != 20 ||
		fixture.worksMonitor.lastTrackWanted == nil || !*fixture.worksMonitor.lastTrackWanted {
		t.Errorf("want SetTrackWanted(work=1, part=20, wanted=true), got %+v", fixture.worksMonitor)
	}

	var body struct {
		ID        int64 `json:"id"`
		Monitored bool  `json:"monitored"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.ID != 7 || !body.Monitored {
		t.Errorf("body = %+v, want the fake's canned Wanted round-tripped", body)
	}
}

func TestSetTrackWanted_MissingPartAnswers404(t *testing.T) {
	fixture, cookies := visibleWorksFixture(t)
	fixture.worksMonitor.err = sql.ErrNoRows

	recorder := fixture.do(authedPost(t, cookies, "/api/v1/works/1/parts/999/wanted", `{"wanted":true}`))
	if recorder.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", recorder.Code)
	}
}

// Invariant 37, the same guard SetPartMonitored already has: a work under no
// readable root folder must not be mutable just because its id is known.
func TestSetTrackWanted_UnderARootFolderTheCallerCannotReadAnswers404(t *testing.T) {
	fixture := newWorksFixture(t)
	_, rootHidden := fixture.createCategoryWithRoot(t, "Private Stash", "/media/private")
	fixture.createUser(t, "listener", settings.RoleReadonly)
	cookies := fixture.signIn(t, "listener")
	fixture.workDetail.row = apiserver.WorkDetailRow{
		ID: 1, MediaType: "music", Title: "Secret Album", SortTitle: "secret album",
		RootFolderIDs: []int64{rootHidden.ID},
	}

	recorder := fixture.do(authedPost(t, cookies, "/api/v1/works/1/parts/20/wanted", `{"wanted":true}`))
	if recorder.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", recorder.Code)
	}
	if fixture.worksMonitor.setTrackCalls != 0 {
		t.Error("SetTrackWanted must not be reached for a work the caller cannot even read")
	}
}

func TestBulkSetWorkMonitored_ResolvesCategoryAndForwardsTheSelection(t *testing.T) {
	fixture, cookies := visibleWorksFixture(t)
	fixture.worksMonitor.bulkCount = 7

	recorder := fixture.do(authedPost(t, cookies, "/api/v1/works/bulk/monitor",
		`{"category_id":1,"excluded_ids":[3,4],"monitored":true}`))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}

	if fixture.worksMonitor.bulkCalls != 1 {
		t.Fatalf("bulkCalls = %d, want 1", fixture.worksMonitor.bulkCalls)
	}
	if len(fixture.worksMonitor.lastBulkRootFolderIDs) == 0 {
		t.Error("want the category resolved to at least one root folder id")
	}
	// The other half of ADR-27 visibility must reach the selection too, or a
	// subscription-discovered work (desired_item.category_id, no root folder
	// yet) can never be matched by a bulk action -- private/next.md's
	// confirmed bug.
	if diff := []int64{1}; len(fixture.worksMonitor.lastBulkCategoryIDs) != len(diff) ||
		fixture.worksMonitor.lastBulkCategoryIDs[0] != 1 {
		t.Errorf("categoryIDs = %v, want %v", fixture.worksMonitor.lastBulkCategoryIDs, diff)
	}
	if len(fixture.worksMonitor.lastBulkIDs) != 0 {
		t.Errorf("ids = %v, want none -- this was a query selection", fixture.worksMonitor.lastBulkIDs)
	}
	if diff := []int64{3, 4}; len(fixture.worksMonitor.lastBulkExcludedIDs) != len(diff) {
		t.Errorf("excludedIDs = %v, want %v", fixture.worksMonitor.lastBulkExcludedIDs, diff)
	}
	if fixture.worksMonitor.lastBulkMonitored == nil || !*fixture.worksMonitor.lastBulkMonitored {
		t.Error("want monitored=true forwarded")
	}
	if fixture.worksMonitor.lastBulkPreview == nil || *fixture.worksMonitor.lastBulkPreview {
		t.Error("want preview=false (the default) forwarded")
	}

	var body struct {
		Count int64 `json:"count"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Count != 7 {
		t.Errorf("count = %d, want 7", body.Count)
	}
}

func TestBulkSetWorkMonitored_AnswersTheChangedIDsForAnExactUndo(t *testing.T) {
	over := make([]int64, apiserver.MaxUndoIDs+1)
	for index := range over {
		over[index] = int64(index + 1)
	}
	for _, one := range []struct {
		name    string
		changed []int64
		want    string
	}{
		{"mixed", []int64{4, 9}, `{"changed_ids":[4,9],"changed_ids_omitted":false,"count":7}`},
		{"none changed", nil, `{"changed_ids":[],"changed_ids_omitted":false,"count":7}`},
		{"over the cap", over, `{"changed_ids":[],"changed_ids_omitted":true,"count":7}`},
	} {
		t.Run(one.name, func(t *testing.T) {
			fixture, cookies := visibleWorksFixture(t)
			fixture.worksMonitor.bulkCount = 7
			fixture.worksMonitor.bulkChanged = one.changed
			recorder := fixture.do(authedPost(t, cookies, "/api/v1/works/bulk/monitor", `{"category_id":1,"monitored":true}`))
			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
			}
			var canonical map[string]any
			if err := json.Unmarshal(recorder.Body.Bytes(), &canonical); err != nil {
				t.Fatal(err)
			}
			got, _ := json.Marshal(canonical)
			if string(got) != one.want {
				t.Errorf("body = %s, want %s", got, one.want)
			}
		})
	}
}

func TestBulkSetWorkMonitored_ExplicitIDsForwardAsAnIDSelection(t *testing.T) {
	fixture, cookies := visibleWorksFixture(t)

	recorder := fixture.do(authedPost(t, cookies, "/api/v1/works/bulk/monitor",
		`{"ids":[1,2,3],"monitored":false,"preview":true}`))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if diff := []int64{1, 2, 3}; len(fixture.worksMonitor.lastBulkIDs) != len(diff) {
		t.Errorf("ids = %v, want %v", fixture.worksMonitor.lastBulkIDs, diff)
	}
	if fixture.worksMonitor.lastBulkPreview == nil || !*fixture.worksMonitor.lastBulkPreview {
		t.Error("want preview=true forwarded")
	}
}

// A category the caller cannot read must not resolve to any root folder ids
// -- ADR-27, the same authz.ErrNotVisible ListWorks/GetWork already answer
// 404 for.
func TestBulkSetWorkMonitored_UnreadableCategoryAnswers404(t *testing.T) {
	fixture := newWorksFixture(t)
	_, _ = fixture.createCategoryWithRoot(t, "Private Stash", "/media/private")
	fixture.createUser(t, "listener", settings.RoleReadonly)
	cookies := fixture.signIn(t, "listener")

	recorder := fixture.do(authedPost(t, cookies, "/api/v1/works/bulk/monitor",
		`{"category_id":1,"monitored":true}`))
	if recorder.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", recorder.Code)
	}
	if fixture.worksMonitor.bulkCalls != 0 {
		t.Error("BulkSetMonitored must not be reached for a category the caller cannot read")
	}
}

// Monitoring decides what is searched: a reader may preview a bulk monitor, not run it, as with one work.
func TestBulkSetWorkMonitored_NeedsRequestUnlessPreviewing(t *testing.T) {
	fixture := newWorksFixture(t)
	category, _ := fixture.createCategoryWithRoot(t, "Music", "/media/music")
	listener := fixture.createUser(t, "listener", settings.RoleReadonly)
	if err := fixture.cache.SetCategoryAccess(t.Context(), listener.ID, category.ID, settings.PermissionRead); err != nil {
		t.Fatal(err)
	}
	cookies := fixture.signIn(t, "listener")

	recorder := fixture.do(authedPost(t, cookies, "/api/v1/works/bulk/monitor",
		fmt.Sprintf(`{"category_id":%d,"monitored":true}`, category.ID)))
	if recorder.Code != http.StatusForbidden || fixture.worksMonitor.bulkCalls != 0 {
		t.Errorf("monitor as a reader: status %d, calls %d; want 403 and none", recorder.Code, fixture.worksMonitor.bulkCalls)
	}
	recorder = fixture.do(authedPost(t, cookies, "/api/v1/works/bulk/monitor",
		fmt.Sprintf(`{"category_id":%d,"monitored":true,"preview":true}`, category.ID)))
	if recorder.Code != http.StatusOK {
		t.Errorf("preview as a reader: status %d, want 200", recorder.Code)
	}
}

func (f *fakeWorksMonitor) RemoveWork(
	_ context.Context, workID int64, deleteFiles, _ bool,
) (apiserver.RemoveWorkResult, error) {
	f.removeCalls++
	f.removeWorkID = workID
	f.removeDeleteFiles = deleteFiles
	if f.err != nil {
		return apiserver.RemoveWorkResult{}, f.err
	}
	return f.removeResult, nil
}

func TestRemoveWork_RequiresAdministrator(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "listener", settings.RoleReadonly)
	cookies := fixture.signIn(t, "listener")

	recorder := fixture.do(authedPost(t, cookies, "/api/v1/works/3/remove", ""))
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", recorder.Code)
	}
	if fixture.worksMonitor.removeCalls != 0 {
		t.Error("a non-administrator must not reach the engine")
	}
}

// An album whose files are still in the library is kept, and the response
// says so rather than claiming a deletion that did not happen.
func TestRemoveWork_ReportsAKeptAlbumWithItsFileCount(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")
	fixture.worksMonitor.removeResult = apiserver.RemoveWorkResult{WorkDeleted: false, FilesKept: 9}

	recorder := fixture.do(authedPost(t, cookies, "/api/v1/works/3/remove", ""))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	var body struct {
		WorkDeleted bool  `json:"work_deleted"`
		FilesKept   int64 `json:"files_kept"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if body.WorkDeleted || body.FilesKept != 9 {
		t.Errorf("body = %+v, want work_deleted false and files_kept 9", body)
	}
	if fixture.worksMonitor.removeWorkID != 3 {
		t.Errorf("removeWorkID = %d, want 3", fixture.worksMonitor.removeWorkID)
	}
}

func TestRemoveWork_MissingWorkIsNotFound(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")
	fixture.worksMonitor.err = sql.ErrNoRows

	recorder := fixture.do(authedPost(t, cookies, "/api/v1/works/999/remove", ""))
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (%s)", recorder.Code, recorder.Body)
	}
}

// Deleting an album's files is an explicit ask, never the default: an
// absent body keeps them, which is what this endpoint has always done.
func TestRemoveWork_OnlyDeletesFilesWhenAsked(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	if recorder := fixture.do(authedPost(t, cookies, "/api/v1/works/3/remove", "")); recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if fixture.worksMonitor.removeDeleteFiles {
		t.Error("an empty body deleted files")
	}

	request := authedPost(t, cookies, "/api/v1/works/3/remove", `{"delete_files":true}`)
	if recorder := fixture.do(request); recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if !fixture.worksMonitor.removeDeleteFiles {
		t.Error("delete_files:true did not reach the monitor")
	}
}

type removePartCall struct {
	workID, partID int64
	deleteFiles    bool
}

func (f *fakeWorksMonitor) RemovePart(
	_ context.Context, workID, partID int64, deleteFiles bool,
) (apiserver.RemovePartResult, error) {
	f.removePartCall = &removePartCall{workID: workID, partID: partID, deleteFiles: deleteFiles}
	if f.err != nil {
		return apiserver.RemovePartResult{}, f.err
	}
	if deleteFiles {
		return apiserver.RemovePartResult{FilesRecycled: 1}, nil
	}
	return apiserver.RemovePartResult{}, nil
}

func TestRemovePart_RequiresAdministrator(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "listener", settings.RoleReadonly)
	cookies := fixture.signIn(t, "listener")

	recorder := fixture.do(authedPost(t, cookies, "/api/v1/works/3/parts/7/remove", ""))
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", recorder.Code)
	}
	if fixture.worksMonitor.removePartCall != nil {
		t.Error("a non-administrator must not reach the engine")
	}
}

// Deleting a track's file is opt-in: an absent body only stops wanting it.
func TestRemovePart_OnlyDeletesTheFileWhenAsked(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	for _, tc := range []struct {
		body string
		want removePartCall
		json string
	}{
		{"", removePartCall{workID: 3, partID: 7}, `{"files_recycled":0}`},
		{`{"delete_files":true}`, removePartCall{workID: 3, partID: 7, deleteFiles: true}, `{"files_recycled":1}`},
	} {
		recorder := fixture.do(authedPost(t, cookies, "/api/v1/works/3/parts/7/remove", tc.body))
		if recorder.Code != http.StatusOK {
			t.Fatalf("body %q: status = %d, %s", tc.body, recorder.Code, recorder.Body)
		}
		if got := *fixture.worksMonitor.removePartCall; got != tc.want {
			t.Errorf("body %q: call = %+v, want %+v", tc.body, got, tc.want)
		}
		if got := strings.TrimSpace(recorder.Body.String()); got != tc.json {
			t.Errorf("body %q: response = %s, want %s", tc.body, got, tc.json)
		}
	}
}

func TestRemovePart_MissingPartIsNotFound(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")
	fixture.worksMonitor.err = sql.ErrNoRows

	recorder := fixture.do(authedPost(t, cookies, "/api/v1/works/3/parts/999/remove", ""))
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (%s)", recorder.Code, recorder.Body)
	}
}

// Monitoring decides what is searched and downloaded: a reader sees the album but may not monitor it.
func TestSetWorkMonitored_NeedsRequestNotRead(t *testing.T) {
	fixture := newWorksFixture(t)
	category, root := fixture.createCategoryWithRoot(t, "Music", "/media/music")
	user := fixture.createUser(t, "reader", settings.RoleReadonly)
	if err := fixture.cache.SetCategoryAccess(t.Context(), user.ID, category.ID, settings.PermissionRead); err != nil {
		t.Fatalf("SetCategoryAccess: %v", err)
	}
	fixture.workDetail.row = apiserver.WorkDetailRow{
		ID: 1, MediaType: "music", Title: "KI Pecezinu", SortTitle: "ki pecezinu", RootFolderIDs: []int64{root.ID},
	}
	cookies := fixture.signIn(t, "reader")
	for _, path := range []string{"/api/v1/works/1/monitor", "/api/v1/works/1/parts/2/wanted"} {
		recorder := fixture.do(authedPost(t, cookies, path, `{"monitored":true}`))
		if recorder.Code != http.StatusForbidden {
			t.Errorf("%s: status %d, want 403", path, recorder.Code)
		}
	}
	if fixture.worksMonitor.setWorkCalls != 0 {
		t.Error("a reader's request reached SetWorkMonitored")
	}
}

// The album page offers search and monitoring only to a caller the server would accept them from.
func TestGetWork_SaysWhetherTheCallerMayRequest(t *testing.T) {
	for permission, want := range map[settings.Permission]bool{settings.PermissionRead: false, settings.PermissionRequest: false, settings.PermissionAdd: true} {
		fixture := newWorksFixture(t)
		category, root := fixture.createCategoryWithRoot(t, "Music", "/media/music")
		user := fixture.createUser(t, "member", settings.RoleReadonly)
		if err := fixture.cache.SetCategoryAccess(t.Context(), user.ID, category.ID, permission); err != nil {
			t.Fatalf("SetCategoryAccess: %v", err)
		}
		fixture.workDetail.row = apiserver.WorkDetailRow{
			ID: 1, MediaType: "music", Title: "KI Pecezinu", SortTitle: "ki pecezinu", RootFolderIDs: []int64{root.ID},
		}
		recorder := fixture.do(authedGet(t, fixture.signIn(t, "member"), "/api/v1/works/1"))
		var body struct {
			CanRequest bool `json:"can_request"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil || recorder.Code != http.StatusOK || body.CanRequest != want {
			t.Errorf("%s: status %d, can_request %v; want %v", permission, recorder.Code, body.CanRequest, want)
		}
	}
}

// Each library tells the caller what they may do there, so screens offer only accepted actions.
func TestListLibraries_CarriesTheCallersPermission(t *testing.T) {
	fixture := newWorksFixture(t)
	category, _ := fixture.createCategoryWithRoot(t, "Music", "/media/music")
	user := fixture.createUser(t, "member", settings.RoleReadonly)
	if err := fixture.cache.SetCategoryAccess(t.Context(), user.ID, category.ID, settings.PermissionRead); err != nil {
		t.Fatalf("SetCategoryAccess: %v", err)
	}
	recorder := fixture.do(authedGet(t, fixture.signIn(t, "member"), "/api/v1/libraries"))
	var body []struct {
		ID         int64  `json:"id"`
		Permission string `json:"permission"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil || len(body) != 1 ||
		body[0].ID != category.ID || body[0].Permission != "read" {
		t.Errorf("status %d, body %s; want the one library with permission read", recorder.Code, recorder.Body)
	}
}

// D16: monitoring with search asks for a search of that album in its library at once; without the
// flag, or when unmonitoring, nothing is searched.
func TestSetWorkMonitored_SearchesAtOnceWhenAsked(t *testing.T) {
	for _, test := range []struct {
		body       string
		wantSearch bool
	}{
		{`{"monitored":true,"search":true}`, true},
		{`{"monitored":true}`, false},
		{`{"monitored":false,"search":true}`, false},
	} {
		fixture, cookies := visibleWorksFixture(t)
		fixture.workDetail.row.CategoryIDs = []int64{7}
		recorder := fixture.do(authedPost(t, cookies, "/api/v1/works/1/monitor", test.body))
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s: status = %d, body = %s", test.body, recorder.Code, recorder.Body)
		}
		searched := fixture.candidateSearcher.lastSearchCategoryID == 7 &&
			slices.Equal(fixture.candidateSearcher.lastSearchWorkIDs, []int64{1})
		if searched != test.wantSearch {
			t.Errorf("%s: searched = %v (category %d, works %v), want %v", test.body, searched,
				fixture.candidateSearcher.lastSearchCategoryID, fixture.candidateSearcher.lastSearchWorkIDs, test.wantSearch)
		}
	}
}

// A custom filter rides along too, or "select all matching" under it would act on every album of the library.
func TestBulkSetWorkMonitored_ForwardsTheCustomFilter(t *testing.T) {
	fixture, cookies := visibleWorksFixture(t)
	where := `[{"field":"year","op":"gt","value":"2000"}]`
	body, _ := json.Marshal(map[string]any{"category_id": 1, "where": where, "monitored": false, "preview": true})
	if recorder := fixture.do(authedPost(t, cookies, "/api/v1/works/bulk/monitor", string(body))); recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if got := fixture.worksMonitor.lastBulkSelection.Where; got != where {
		t.Errorf("selection where = %q, want %q", got, where)
	}
}

// A bulk action under the list's own filters must reach the selection, or "select all matching" under Fresh
// would act on every album of the library.
func TestBulkSetWorkMonitored_ForwardsTheListFilters(t *testing.T) {
	fixture, cookies := visibleWorksFixture(t)
	recorder := fixture.do(authedPost(t, cookies, "/api/v1/works/bulk/monitor",
		`{"category_id":1,"fresh":true,"cutoff_unmet":true,"monitored":false,"preview":true}`))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if got := fixture.worksMonitor.lastBulkSelection; !got.Fresh || !got.CutoffUnmet || got.Wanted {
		t.Errorf("selection = %+v, want fresh and cutoff_unmet only", got)
	}
}

func TestBulkSetWorkMonitored_EmptySelectionIsRefused(t *testing.T) {
	fixture, cookies := visibleWorksFixture(t)

	for _, body := range []string{`{}`, `{"a":1}`, `{"monitored":true}`, `{"ids":[],"monitored":true}`} {
		recorder := fixture.do(authedPost(t, cookies, "/api/v1/works/bulk/monitor", body))
		if recorder.Code != http.StatusBadRequest {
			t.Errorf("body %s: status = %d, want 400", body, recorder.Code)
		}
	}
	if fixture.worksMonitor.bulkCalls != 0 {
		t.Errorf("bulkCalls = %d, want 0", fixture.worksMonitor.bulkCalls)
	}
}

func TestRemoveWork_CancelDownloadsTakesOnlyThatWorksDownloadsOutOfTheirClients(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		fixture := newWorksFixture(t)
		fixture.createUser(t, "admin", settings.RoleAdmin)
		cookies := fixture.signIn(t, "admin")
		three, four := int64(3), int64(4)
		fixture.queue.rows = []apiserver.QueueRow{{ID: 1, WorkID: &three}, {ID: 2, WorkID: &four}, {ID: 5, WorkID: nil}}
		body := `{"delete_files":true}`
		if cancel {
			body = `{"delete_files":true,"cancel_downloads":true}`
		}
		if recorder := fixture.do(authedPost(t, cookies, "/api/v1/works/3/remove", body)); recorder.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
		}
		want := []string(nil)
		if cancel {
			want = []string{"download 1"}
		}
		if !reflect.DeepEqual(fixture.queue.removed, want) {
			t.Errorf("cancel %v: removed %v, want %v", cancel, fixture.queue.removed, want)
		}
	}
}

// "Select all matching" must reach only what the list showed: its status, its level's kinds, its letter, its types, and
// nothing the account is kept from.
func TestBulkActions_CarryEveryFilterOfTheListAndTheAccountsLimits(t *testing.T) {
	fixture, cookies := visibleWorksFixture(t)
	blockTag(t, fixture, 5)
	selection := `{"category_id":1,"status":"missing","from":"m","sort":"artist","tags":"4,-7","monitored":true}`
	for _, target := range []string{"/api/v1/works/bulk/monitor", "/api/v1/works/bulk/edit"} {
		if recorder := fixture.do(authedPost(t, cookies, target, selection)); recorder.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", target, recorder.Code, recorder.Body)
		}
		got := fixture.worksMonitor.lastBulkSelection
		if strings.HasSuffix(target, "edit") {
			got = fixture.workEditor.bulkSelection
		}
		want := apiserver.BulkSelection{WorksFilter: apiserver.WorksFilter{
			RootFolderIDs: got.RootFolderIDs, CategoryIDs: []int64{1}, Sort: apiserver.WorkSortArtist, Status: "missing",
			TagIDs: []int64{4}, ExcludedTagIDs: []int64{7, 1}, MediaTypes: []string{"music"},
		}, From: "m"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s selected %+v, want %+v", target, got, want)
		}
	}
	if recorder := fixture.do(authedPost(t, cookies, "/api/v1/works/bulk/monitor", `{"ids":[4,5],"monitored":true}`)); recorder.Code != http.StatusOK {
		t.Fatalf("by id = %d %s", recorder.Code, recorder.Body)
	}
	if got := fixture.worksMonitor.lastBulkSelection.ExcludedIDs; !slices.Equal(got, []int64{5}) {
		t.Errorf("by id excluded %v, want the work the account is kept from", got)
	}
	// Nobody's watch state is known here, so the filter would fall away and leave every work.
	for _, body := range []string{`{"monitored":true}`, `{"watched":"yes","monitored":true}`, `{"section_id":1,"monitored":true}`} {
		if recorder := fixture.do(authedPost(t, cookies, "/api/v1/works/bulk/edit", body)); recorder.Code != http.StatusBadRequest {
			t.Errorf("edit %s = %d, want 400", body, recorder.Code)
		}
	}
}

// A library's level shows some kinds of work only, and an account's age limit hides others: a bulk action keeps both cuts.
func TestBulkActions_KeepTheLevelAndTheAgeLimit(t *testing.T) {
	fixture := newWorksFixtureWithLibrarySizeAndNavigation(t, nil, fakeNavigation{"music": {{Key: "videos", Subtypes: []string{"video"}, ExceptSubtypes: []string{"live"}}}})
	category, _ := fixture.createCategoryWithRoot(t, "Music", "/media/music")
	user := fixture.createUser(t, "listener", settings.RoleReadonly)
	if err := fixture.cache.SetCategoryAccess(t.Context(), user.ID, category.ID, settings.PermissionManage); err != nil {
		t.Fatal(err)
	}
	age := int64(12)
	user.Limits.MaxAge = &age
	if err := fixture.cache.SetUserLimits(t.Context(), user.ID, user.Limits); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"category_id":%d,"level":"videos","monitored":true}`, category.ID)
	if recorder := fixture.do(authedPost(t, fixture.signIn(t, "listener"), "/api/v1/works/bulk/monitor", body)); recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	got := fixture.worksMonitor.lastBulkSelection.WorksFilter
	if !slices.Equal(got.Subtypes, []string{"video"}) || !slices.Equal(got.ExceptSubtypes, []string{"live"}) || got.ViewerAge == nil || got.ViewerAge.MaxAge != 12 {
		t.Errorf("selected %+v, want the level's kinds and works up to 12", got)
	}
}
