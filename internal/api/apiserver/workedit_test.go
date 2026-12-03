package apiserver_test

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/settings"
)

type fakeWorkEditor struct {
	row apiserver.WorkEditRow
	// heldByAge names the works an account's age limit keeps from it.
	heldByAge map[int64]bool
	// viewerReads counts the batch reads of the viewer's restrictions.
	viewerReads int
	err         error
	saved       *apiserver.WorkEditRow

	bulkSelection  apiserver.BulkSelection
	bulkChange     apiserver.BulkEditChange
	bulkPreview    bool
	edited         string
	libraryTagsFor []int64
	merged         string
	deleted        int64
	blocked        string
	carrying       map[int64]bool
}

func (f *fakeWorkEditor) GetWorkEdit(context.Context, int64) (apiserver.WorkEditRow, error) {
	return f.row, f.err
}

func (f *fakeWorkEditor) SaveWorkEdit(_ context.Context, _ int64, edit apiserver.WorkEditRow) error {
	f.saved = &edit
	return f.err
}

func (f *fakeWorkEditor) BulkEdit(
	_ context.Context, selection apiserver.BulkSelection, change apiserver.BulkEditChange, preview bool,
) (int64, error) {
	f.bulkSelection, f.bulkChange, f.bulkPreview = selection, change, preview
	return 7, f.err
}

func (f *fakeWorkEditor) TagTree(_ context.Context, genreTree string) ([]apiserver.TagRow, error) {
	return []apiserver.TagRow{
		{ID: 1, Name: "Rock", GenreTree: "music", Source: "shipped", Works: 4, Aliases: []string{"rock-music"}},
		{ID: 2, Name: "Metal", ParentID: 1, GenreTree: "music", Source: "musicbrainz", Works: 2},
		{ID: 3, Name: genreTree, Source: "user"},
	}, nil
}

func (f *fakeWorkEditor) LibraryTags(_ context.Context, categoryIDs []int64) ([]apiserver.TagRow, error) {
	f.libraryTagsFor = categoryIDs
	return []apiserver.TagRow{{ID: 1, Name: "Rock", GenreTree: "music", Works: 3}}, nil
}

func (f *fakeWorkEditor) CreateTag(_ context.Context, name, genreTree string, parentID int64) (apiserver.TagRow, error) {
	return apiserver.TagRow{ID: 9, Name: name, ParentID: parentID, GenreTree: genreTree, Source: "user"}, f.err
}

func (f *fakeWorkEditor) EditTag(_ context.Context, id int64, name string, parentID int64) error {
	f.edited = fmt.Sprintf("%d=%s under %d", id, name, parentID)
	return f.err
}

func (f *fakeWorkEditor) MergeTag(_ context.Context, fromID, intoID int64) error {
	f.merged = fmt.Sprintf("%d into %d", fromID, intoID)
	return f.err
}

func (f *fakeWorkEditor) DeleteTag(_ context.Context, id int64) error {
	f.deleted = id
	return f.err
}

func (f *fakeWorkEditor) WorksCarryingAnyTag(_ context.Context, workIDs, _ []int64) (map[int64]bool, error) {
	f.viewerReads++
	out := map[int64]bool{}
	for _, id := range workIDs {
		if f.carrying[id] {
			out[id] = true
		}
	}
	return out, f.err
}

func (f *fakeWorkEditor) WorksHeldFromViewer(_ context.Context, workIDs []int64, _ apiserver.ViewerAge) (map[int64]bool, error) {
	f.viewerReads++
	out := map[int64]bool{}
	for _, id := range workIDs {
		if f.heldByAge[id] {
			out[id] = true
		}
	}
	return out, f.err
}

func (f *fakeWorkEditor) BlockTag(_ context.Context, id, _ int64) error {
	f.blocked = fmt.Sprintf("block %d", id)
	return f.err
}

func (f *fakeWorkEditor) BlockedTags(context.Context) ([]apiserver.BlockedTagRow, error) {
	return []apiserver.BlockedTagRow{{Name: "Zorbo", GenreTree: "music", BlockedAt: 5}}, f.err
}

func (f *fakeWorkEditor) UnblockTag(_ context.Context, name, genreTree string) error {
	f.blocked = "unblock " + name + "/" + genreTree
	return f.err
}

func TestTags_BlockingAndUnblockingAreAdministratorWork(t *testing.T) {
	fixture, cookies := visibleWorksFixture(t)
	for _, request := range []*http.Request{
		authedPost(t, cookies, "/api/v1/tags/3/block", ""),
		authedGet(t, cookies, "/api/v1/tags/blocked"),
		authedDelete(t, cookies, "/api/v1/tags/blocked?name=Zorbo"),
	} {
		if recorder := fixture.do(request); recorder.Code != http.StatusForbidden {
			t.Fatalf("%s %s by a listener: status %d, want 403", request.Method, request.URL.Path, recorder.Code)
		}
	}
	if fixture.workEditor.blocked != "" {
		t.Fatal("a listener reached the block list")
	}

	fixture.createUser(t, "boss", settings.RoleAdmin)
	admin := fixture.signIn(t, "boss")
	if recorder := fixture.do(authedPost(t, admin, "/api/v1/tags/3/block", "")); recorder.Code != http.StatusNoContent || fixture.workEditor.blocked != "block 3" {
		t.Fatalf("block: status %d, %q", recorder.Code, fixture.workEditor.blocked)
	}
	if recorder := fixture.do(authedGet(t, admin, "/api/v1/tags/blocked")); recorder.Code != http.StatusOK ||
		recorder.Body.String() != `[{"blocked_at":5,"genre_tree":"music","name":"Zorbo"}]`+"\n" {
		t.Fatalf("list: status %d, body %q", recorder.Code, recorder.Body)
	}
	if recorder := fixture.do(authedDelete(t, admin, "/api/v1/tags/blocked?name=Zorbo&genre_tree=music")); recorder.Code != http.StatusNoContent || fixture.workEditor.blocked != "unblock Zorbo/music" {
		t.Fatalf("unblock: status %d, %q", recorder.Code, fixture.workEditor.blocked)
	}
}

func TestWorkEdit_ReadsAndSavesTheWholeDialog(t *testing.T) {
	fixture, cookies := visibleWorksFixture(t)
	profile, target := int64(4), int64(8)
	fixture.workEditor.row = apiserver.WorkEditRow{Monitored: true, ProfileID: &profile, TargetID: &target, Tags: []string{"Sleep"}, RootFolderIDs: []int64{2}}

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/works/1/edit"))
	if recorder.Code != http.StatusOK || recorder.Body.String() != "{\"monitored\":true,\"profile_id\":4,\"root_folder_ids\":[2],\"tags\":[\"Sleep\"],\"target_id\":8}\n" {
		t.Fatalf("get: status %d, body %q", recorder.Code, recorder.Body)
	}

	recorder = fixture.do(authedPut(t, cookies, "/api/v1/works/1/edit", `{"monitored":false,"profile_id":null,"target_id":9,"tags":["Rock"]}`))
	if recorder.Code != http.StatusOK {
		t.Fatalf("put: status %d, body %s", recorder.Code, recorder.Body)
	}
	saved := int64(9)
	if want := (apiserver.WorkEditRow{TargetID: &saved, Tags: []string{"Rock"}}); !reflect.DeepEqual(*fixture.workEditor.saved, want) {
		t.Fatalf("saved %+v, want %+v", *fixture.workEditor.saved, want)
	}
}

func TestWorkEdit_AnUnknownProfileIs400AndAMissingWorkIs404(t *testing.T) {
	fixture, cookies := visibleWorksFixture(t)
	fixture.workEditor.err = apiserver.ErrInvalidWorkEdit
	recorder := fixture.do(authedPut(t, cookies, "/api/v1/works/1/edit", `{"monitored":true,"profile_id":99,"tags":[]}`))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("unknown profile: status %d, want 400", recorder.Code)
	}
	fixture.workEditor.err = sql.ErrNoRows
	recorder = fixture.do(authedGet(t, cookies, "/api/v1/works/1/edit"))
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("missing work: status %d, want 404", recorder.Code)
	}
}

// The tree comes with parents, aliases and counts; genre tree narrows it, "*" when absent.
func TestListTags_AnswersTheTree(t *testing.T) {
	fixture, cookies := visibleWorksFixture(t)
	recorder := fixture.do(authedGet(t, cookies, "/api/v1/tags?genre_tree="))
	want := `[{"aliases":["rock-music"],"genre_tree":"music","id":1,"name":"Rock","source":"shipped","works":4},` +
		`{"aliases":[],"genre_tree":"music","id":2,"name":"Metal","parent_id":1,"source":"musicbrainz","works":2},` +
		`{"aliases":[],"genre_tree":"","id":3,"name":"","source":"user","works":0}]` + "\n"
	if recorder.Code != http.StatusOK || recorder.Body.String() != want {
		t.Fatalf("status %d, body %q", recorder.Code, recorder.Body)
	}
	if recorder := fixture.do(authedGet(t, cookies, "/api/v1/tags")); !strings.Contains(recorder.Body.String(), `"name":"*"`) {
		t.Fatalf("without genre tree: body %q, want every genre tree asked for", recorder.Body)
	}
}

func TestBulkEditWorks_ForwardsTheSelectionAndOnlyWhatIsPresent(t *testing.T) {
	fixture, cookies := visibleWorksFixture(t)
	recorder := fixture.do(authedPost(t, cookies, "/api/v1/works/bulk/edit",
		`{"category_id":1,"excluded_ids":[3],"fresh":true,"profile":{"id":null},"add_tags":["Road trip"],"preview":true}`))
	if recorder.Code != http.StatusOK || recorder.Body.String() != "{\"count\":7}\n" {
		t.Fatalf("status %d, body %q", recorder.Code, recorder.Body)
	}
	editor := fixture.workEditor
	if !editor.bulkSelection.Fresh || !reflect.DeepEqual(editor.bulkSelection.ExcludedIDs, []int64{3}) || !editor.bulkPreview {
		t.Errorf("selection %+v preview %v", editor.bulkSelection, editor.bulkPreview)
	}
	want := apiserver.BulkEditChange{SetProfile: true, AddTags: []string{"Road trip"}}
	if !reflect.DeepEqual(editor.bulkChange, want) {
		t.Errorf("change %+v, want %+v", editor.bulkChange, want)
	}
}

func TestBulkEditWorks_NeedsRequestPermissionOnTheLibrary(t *testing.T) {
	fixture := newWorksFixture(t)
	category, _ := fixture.createCategoryWithRoot(t, "Music", "/media/music")
	user := fixture.createUser(t, "reader", settings.RoleReadonly)
	if err := fixture.cache.SetCategoryAccess(t.Context(), user.ID, category.ID, settings.PermissionRead); err != nil {
		t.Fatalf("SetCategoryAccess: %v", err)
	}
	cookies := fixture.signIn(t, "reader")
	recorder := fixture.do(authedPost(t, cookies, "/api/v1/works/bulk/edit", `{"category_id":1,"monitored":true}`))
	if recorder.Code == http.StatusOK {
		t.Fatalf("a read-only user bulk-edited: status %d", recorder.Code)
	}
}

func TestTags_ChangingThemIsAdministratorWork(t *testing.T) {
	fixture, cookies := visibleWorksFixture(t) // a read-only listener
	for _, request := range []*http.Request{
		authedPut(t, cookies, "/api/v1/tags/3", `{"name":"Nap","parent_id":null}`),
		authedDelete(t, cookies, "/api/v1/tags/3"),
		authedPost(t, cookies, "/api/v1/tags/3/merge", `{"into_id":1}`),
		authedPost(t, cookies, "/api/v1/tags", `{"name":"Nap","genre_tree":""}`),
	} {
		if recorder := fixture.do(request); recorder.Code != http.StatusForbidden {
			t.Fatalf("%s %s by a listener: status %d, want 403", request.Method, request.URL.Path, recorder.Code)
		}
	}
	if fixture.workEditor.edited != "" || fixture.workEditor.merged != "" || fixture.workEditor.deleted != 0 {
		t.Fatal("a listener reached the tag store")
	}
}

func TestTags_AnAdministratorEditsMergesDeletesAndConflictsAre409(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	if recorder := fixture.do(authedPut(t, cookies, "/api/v1/tags/3", `{"name":"  Nap ","parent_id":1}`)); recorder.Code != http.StatusNoContent {
		t.Fatalf("edit: status %d, body %s", recorder.Code, recorder.Body)
	}
	if fixture.workEditor.edited != "3=Nap under 1" {
		t.Errorf("edited %q, want the trimmed name under 1", fixture.workEditor.edited)
	}
	if recorder := fixture.do(authedPost(t, cookies, "/api/v1/tags/3/merge", `{"into_id":1}`)); recorder.Code != http.StatusNoContent || fixture.workEditor.merged != "3 into 1" {
		t.Fatalf("merge: status %d, merged %q", recorder.Code, fixture.workEditor.merged)
	}
	if recorder := fixture.do(authedPost(t, cookies, "/api/v1/tags", `{"name":"Jazz","genre_tree":"music"}`)); recorder.Code != http.StatusOK ||
		recorder.Body.String() != `{"aliases":[],"genre_tree":"music","id":9,"name":"Jazz","source":"user","works":0}`+"\n" {
		t.Fatalf("create: status %d, body %q", recorder.Code, recorder.Body)
	}
	if recorder := fixture.do(authedDelete(t, cookies, "/api/v1/tags/3")); recorder.Code != http.StatusNoContent || fixture.workEditor.deleted != 3 {
		t.Fatalf("delete: status %d, deleted %d", recorder.Code, fixture.workEditor.deleted)
	}
	if recorder := fixture.do(authedPut(t, cookies, "/api/v1/tags/3", `{"name":"  ","parent_id":null}`)); recorder.Code != http.StatusBadRequest {
		t.Fatalf("blank name: status %d, want 400", recorder.Code)
	}
	for _, refusal := range []error{apiserver.ErrTagNameTaken, apiserver.ErrTagMove} {
		fixture.workEditor.err = refusal
		if recorder := fixture.do(authedPut(t, cookies, "/api/v1/tags/3", `{"name":"Rock","parent_id":null}`)); recorder.Code != http.StatusConflict {
			t.Fatalf("%v: status %d, want 409", refusal, recorder.Code)
		}
	}
}

// The list's tag chips reach the selection, a negative id as one to leave out; anything else is 400.
func TestBulkEditWorks_CarriesTheTagChips(t *testing.T) {
	fixture, cookies := visibleWorksFixture(t)
	recorder := fixture.do(authedPost(t, cookies, "/api/v1/works/bulk/edit", `{"category_id":1,"tags":"4, -7","preview":true}`))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d, body %s", recorder.Code, recorder.Body)
	}
	if selection := fixture.workEditor.bulkSelection; !reflect.DeepEqual(selection.TagIDs, []int64{4}) || !reflect.DeepEqual(selection.ExcludedTagIDs, []int64{7}) {
		t.Errorf("selection tags %v, without %v; want [4] and [7]", selection.TagIDs, selection.ExcludedTagIDs)
	}
	if recorder := fixture.do(authedPost(t, cookies, "/api/v1/works/bulk/edit", `{"category_id":1,"tags":"rock"}`)); recorder.Code != http.StatusBadRequest {
		t.Fatalf("a tag name for an id: status %d, want 400", recorder.Code)
	}
}

// A library's tag filter offers the tags its works carry, read for that library only.
func TestListLibraryTags_AsksForTheLibrary(t *testing.T) {
	fixture, cookies := visibleWorksFixture(t)
	recorder := fixture.do(authedGet(t, cookies, "/api/v1/categories/1/tags"))
	if recorder.Code != http.StatusOK || recorder.Body.String() != `[{"aliases":[],"genre_tree":"music","id":1,"name":"Rock","source":"","works":3}]`+"\n" {
		t.Fatalf("status %d, body %q", recorder.Code, recorder.Body)
	}
	if !reflect.DeepEqual(fixture.workEditor.libraryTagsFor, []int64{1}) {
		t.Errorf("asked for libraries %v, want [1]", fixture.workEditor.libraryTagsFor)
	}
}

// A tag an administrator keeps an account from leaves the list for it and makes the work a 404, whatever its library access.
func TestBlockedTagsOfAnAccount_HideTheWorkFromThatAccount(t *testing.T) {
	fixture, cookies := visibleWorksFixture(t)
	fixture.workEditor.carrying = map[int64]bool{1: true}
	listener := fixture.cache.Snapshot().Users()
	var userID int64
	for _, user := range listener {
		if user.Role == settings.RoleReadonly {
			userID = user.ID
		}
	}
	if err := fixture.cache.SetUserBlockedTags(t.Context(), userID, []settings.UserBlockedTag{{TagID: 1, Name: "Rock"}}); err != nil {
		t.Fatal(err)
	}
	if recorder := fixture.do(authedGet(t, cookies, "/api/v1/works/1")); recorder.Code != http.StatusNotFound {
		t.Errorf("a work with the blocked tag: status %d, want 404", recorder.Code)
	}
	if recorder := fixture.do(authedGet(t, cookies, "/api/v1/works")); recorder.Code != http.StatusOK {
		t.Fatalf("list: status %d", recorder.Code)
	}
	excluded := fixture.works.lastFilter.ExcludedTagIDs
	if len(excluded) != 1 || excluded[0] != 1 {
		t.Errorf("the list excluded %v, want the blocked tag 1", excluded)
	}
}

// SEC-13: every read below a work answers 404 for an account kept from it, as the work itself does.
func TestBlockedTagsOfAnAccount_HideTheWorksFilesPartsAndCover(t *testing.T) {
	fixture, cookies := visibleWorksFixture(t)
	fixture.artwork.row = apiserver.WorkArtworkRow{CacheKey: "work-1-cover", Found: true, RootFolderIDs: fixture.workDetail.row.RootFolderIDs}
	fixture.writeFixtureImage(t, "work-1-cover", "small", []byte("fake webp bytes"))
	targets := []string{"/api/v1/works/1/file-details", "/api/v1/works/1/parts", "/api/v1/works/1/artwork"}
	for _, target := range targets {
		if recorder := fixture.do(authedGet(t, cookies, target)); recorder.Code != http.StatusOK {
			t.Fatalf("GET %s before the block = %d (%s), want 200", target, recorder.Code, recorder.Body)
		}
	}
	var userID int64
	for _, user := range fixture.cache.Snapshot().Users() {
		if user.Role == settings.RoleReadonly {
			userID = user.ID
		}
	}
	if err := fixture.cache.SetUserBlockedTags(t.Context(), userID, []settings.UserBlockedTag{{TagID: 1, Name: "Rock"}}); err != nil {
		t.Fatal(err)
	}
	fixture.workEditor.carrying = map[int64]bool{1: true}
	for _, target := range targets {
		if recorder := fixture.do(authedGet(t, cookies, target)); recorder.Code != http.StatusNotFound {
			t.Errorf("GET %s of a work with the blocked tag = %d, want 404", target, recorder.Code)
		}
	}
}
