package apiserver_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/settings"
)

// fakeWorkAdder records what it was called with and answers canned results.
type fakeWorkAdder struct {
	candidates []apiserver.AddCandidateRow
	result     apiserver.AddWorkResult

	lookups    int
	lastLookup [3]string
	adds       []apiserver.AddWorkRequest
	addErr     error
}

func (f *fakeWorkAdder) Lookup(_ context.Context, categoryID int64, kind, query string, _ int, _ bool) ([]apiserver.AddCandidateRow, error) {
	f.lookups++
	f.lastLookup = [3]string{fmt.Sprint(categoryID), kind, query}
	return f.candidates, nil
}

func (f *fakeWorkAdder) Describe(context.Context, int64, string, string, string) (apiserver.WorkPreviewRow, error) {
	return apiserver.WorkPreviewRow{Title: "Invented Show", Facts: []apiserver.PreviewFactRow{{Key: "network", Value: "Invented Network"}}}, nil
}

func (f *fakeWorkAdder) Add(_ context.Context, request apiserver.AddWorkRequest) (apiserver.AddWorkResult, error) {
	f.adds = append(f.adds, request)
	return f.result, f.addErr
}

// A lookup reaches the library's adder with its kind and query and renders what it found; an empty kind is the
// type's default, decided by the adder.
func TestLookupWorks_ReachesTheAdderAndRendersCandidates(t *testing.T) {
	fixture := newWorksFixture(t)
	category, _ := fixture.createCategoryWithRoot(t, "Music", "/media/music")
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")
	fixture.workAdder.candidates = []apiserver.AddCandidateRow{{Kind: "album", Provider: "p", ExternalID: "rg-1", Title: "KI Pecezinu", Year: 1997, LibraryID: 9}}

	recorder := fixture.do(authedGet(t, cookies, fmt.Sprintf("/api/v1/works/lookup?category_id=%d&q=ki+pecezinu&kind=artist", category.ID)))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d (%s)", recorder.Code, recorder.Body)
	}
	if want := [3]string{fmt.Sprint(category.ID), "artist", "ki pecezinu"}; fixture.workAdder.lastLookup != want {
		t.Errorf("lookup = %v, want %v", fixture.workAdder.lastLookup, want)
	}
	var got []map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := []map[string]any{{"kind": "album", "provider": "p", "external_id": "rg-1", "title": "KI Pecezinu", "year": float64(1997), "library_id": float64(9)}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("candidates = %v, want %v", got, want)
	}
}

// Read is needed to look up, manage to add; a library the caller cannot see is 404 and the adder is never reached.
func TestAddWork_ChecksTheLibraryBeforeTheAdder(t *testing.T) {
	fixture := newWorksFixture(t)
	category, _ := fixture.createCategoryWithRoot(t, "Music", "/media/music")
	viewer := fixture.createUser(t, "viewer", settings.RoleReadonly)
	cookies := fixture.signIn(t, "viewer")
	body := fmt.Sprintf(`{"category_id":%d,"provider":"p","external_id":"rg-1"}`, category.ID)

	if recorder := fixture.do(authedGet(t, cookies, fmt.Sprintf("/api/v1/works/lookup?category_id=%d&q=heka", category.ID))); recorder.Code != http.StatusNotFound {
		t.Errorf("lookup without a grant: %d, want 404", recorder.Code)
	}
	if err := fixture.cache.SetCategoryAccess(t.Context(), viewer.ID, category.ID, settings.PermissionRead); err != nil {
		t.Fatal(err)
	}
	if recorder := fixture.do(authedPost(t, cookies, "/api/v1/works", body)); recorder.Code != http.StatusForbidden {
		t.Errorf("add with read: %d, want 403", recorder.Code)
	}
	if recorder := fixture.do(authedGet(t, cookies, "/api/v1/works/lookup?q=heka")); recorder.Code != http.StatusBadRequest {
		t.Errorf("lookup without category_id: %d, want 400", recorder.Code)
	}
	if fixture.workAdder.lookups != 0 || len(fixture.workAdder.adds) != 0 {
		t.Errorf("the adder was reached: %d lookups, %d adds", fixture.workAdder.lookups, len(fixture.workAdder.adds))
	}
}

// An add carries everything the dialog chose and the caller's own id; an artist's answer names no work.
func TestAddWork_PassesTheChoicesAndReportsOnlyItsOwnIDs(t *testing.T) {
	fixture := newWorksFixture(t)
	category, _ := fixture.createCategoryWithRoot(t, "TV", "/media/tv")
	user := fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")
	fixture.workAdder.result = apiserver.AddWorkResult{Kind: "artist", PersonID: 42, Searching: true}
	created, err := fixture.cache.CreateQualityProfile(t.Context(), "Added with", "{}", "{}")
	if err != nil {
		t.Fatal(err)
	}
	profile := created.ID

	body := fmt.Sprintf(`{"category_id":%d,"kind":"series","provider":"tvdb","external_id":"40404","monitor_option":"future","specials":true,"quality_profile_id":%d,"search":true}`, category.ID, profile)
	recorder := fixture.do(authedPost(t, cookies, "/api/v1/works", body))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d (%s)", recorder.Code, recorder.Body)
	}
	want := apiserver.AddWorkRequest{
		CategoryID: category.ID, UserID: user.ID, Kind: "series", Provider: "tvdb", ExternalID: "40404", Monitored: true,
		MonitorOption: "future", Specials: true, ProfileID: &profile, Search: true,
	}
	if len(fixture.workAdder.adds) != 1 || !reflect.DeepEqual(fixture.workAdder.adds[0], want) {
		t.Errorf("add = %+v, want %+v", fixture.workAdder.adds, want)
	}
	var got map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if want := map[string]any{"kind": "artist", "person_id": float64(42), "searching": true}; !reflect.DeepEqual(got, want) {
		t.Errorf("result = %v, want %v (no zero work_id)", got, want)
	}
	if recorder := fixture.do(authedPost(t, cookies, "/api/v1/works", `{"category_id":1,"provider":"p"}`)); recorder.Code != http.StatusBadRequest {
		t.Errorf("without external_id: %d, want 400", recorder.Code)
	}
	unknown := fmt.Sprintf(`{"category_id":%d,"provider":"tvdb","external_id":"1","quality_profile_id":%d}`, category.ID, profile+99)
	if recorder := fixture.do(authedPost(t, cookies, "/api/v1/works", unknown)); recorder.Code != http.StatusBadRequest {
		t.Errorf("unknown quality profile: %d, want 400", recorder.Code)
	}
}

// The add form's root, tags and facets reach the adder and, for tags and facets, the work's Edit save beside what it had.
func TestAddWork_AppliesTagsFieldsAndRootAfterTheAdd(t *testing.T) {
	fixture := newWorksFixture(t)
	category, _ := fixture.createCategoryWithRoot(t, "TV", "/media/tv")
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")
	fixture.workAdder.result = apiserver.AddWorkResult{Kind: "series", WorkID: 5}
	fixture.workEditor.row = apiserver.WorkEditRow{Monitored: true, Tags: []string{"Comedy"}, Fields: map[string]string{"air_time_zone": "UTC"}}

	body := fmt.Sprintf(`{"category_id":%d,"provider":"tvdb","external_id":"1","root_folder_id":7,"tags":["Comedy","Kids"],"fields":{"series_type":"anime","season_folder":"no"}}`, category.ID)
	if recorder := fixture.do(authedPost(t, cookies, "/api/v1/works", body)); recorder.Code != http.StatusOK {
		t.Fatalf("status %d (%s)", recorder.Code, recorder.Body)
	}
	if got := fixture.workAdder.adds[0].RootFolderID; got == nil || *got != 7 {
		t.Errorf("root folder = %v, want 7", got)
	}
	want := apiserver.WorkEditRow{
		Monitored: true, Tags: []string{"Comedy", "Kids"},
		Fields: map[string]string{"air_time_zone": "UTC", "series_type": "anime", "season_folder": "no"},
	}
	if saved := fixture.workEditor.saved; saved == nil || !reflect.DeepEqual(*saved, want) {
		t.Errorf("saved edit = %+v, want %+v", saved, want)
	}
}

// A describe request reaches the library's adder and renders the preview with its lists never null.
func TestDescribeWork_RendersThePreview(t *testing.T) {
	fixture := newWorksFixture(t)
	category, _ := fixture.createCategoryWithRoot(t, "Music", "/media/music")
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	recorder := fixture.do(authedGet(t, cookies, fmt.Sprintf("/api/v1/works/describe?category_id=%d&provider=p&external_id=1", category.ID)))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d (%s)", recorder.Code, recorder.Body)
	}
	var got map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"title": "Invented Show", "genres": []any{}, "ratings": []any{}, "people": []any{}, "groups": []any{},
		"facts": []any{map[string]any{"key": "network", "value": "Invented Network"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("preview = %v, want %v", got, want)
	}
}

func TestAddOfSpokenWordIsAProblemOfItsOwnTypeAndALookupCarriesTheRefusal(t *testing.T) {
	fixture := newWorksFixture(t)
	category, _ := fixture.createCategoryWithRoot(t, "Music", "/media/music")
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")
	fixture.workAdder.candidates = []apiserver.AddCandidateRow{{Kind: "album", Provider: "p", ExternalID: "rg-1", Title: "Audio play", Refusal: "spoken_word"}}
	recorder := fixture.do(authedGet(t, cookies, fmt.Sprintf("/api/v1/works/lookup?category_id=%d&q=audio+play", category.ID)))
	if !strings.Contains(recorder.Body.String(), `"refusal":"spoken_word"`) {
		t.Errorf("lookup = %s, want the refusal named", recorder.Body)
	}
	fixture.workAdder.addErr = apiserver.ErrAddSpokenWord
	recorder = fixture.do(authedPost(t, cookies, "/api/v1/works", fmt.Sprintf(`{"category_id":%d,"provider":"p","external_id":"rg-1","monitored":true}`, category.ID)))
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), `"type":"spoken-word"`) || strings.Contains(recorder.Body.String(), "apiserver:") {
		t.Errorf("add = %d %s, want a 400 of type spoken-word without the raw error text", recorder.Code, recorder.Body)
	}
}
