package apiserver_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
)

// A node or instance gets a file by ranges with what identifies it, and nothing from a library it may not read.
func TestServeLibraryFile(t *testing.T) {
	fixture := newWorksFixture(t)
	category, root := fixture.createCategoryWithRoot(t, "Music", "/media/music")
	listener := fixture.createUser(t, "listener", settings.RoleReadonly)
	stranger := fixture.createUser(t, "stranger", settings.RoleReadonly)
	if err := fixture.cache.SetCategoryAccess(t.Context(), listener.ID, category.ID, settings.PermissionRead); err != nil {
		t.Fatal(err)
	}
	writeFixtureMedia(t, fixture, "/media/music/a.flac", "0123456789")
	fixture.playback.files = []apiserver.PlaybackFile{{MediaObjectID: 5, AbsolutePath: "/media/music/a.flac", RootFolderID: root.ID, SizeBytes: 10, QuickHash: "abc"}}

	get := func(user settings.User, headers map[string]string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		for key, value := range headers {
			request.Header.Set(key, value)
		}
		recorder := httptest.NewRecorder()
		fixture.server.ServeLibraryFile(recorder, request, 5, authz.ForUser(fixture.cache.Snapshot(), user))
		return recorder
	}

	whole := get(listener, map[string]string{"Range": "bytes=4-", "If-Range": `"10-abc"`})
	if whole.Code != http.StatusPartialContent || whole.Body.String() != "456789" {
		t.Errorf("resumed = %d %q", whole.Code, whole.Body)
	}
	if etag, size, hash := whole.Header().Get("ETag"), whole.Header().Get(apiserver.HeaderFileSize), whole.Header().Get(apiserver.HeaderQuickHash); etag != `"10-abc"` || size != "10" || hash != "abc" {
		t.Errorf("headers: etag %q size %q hash %q", etag, size, hash)
	}
	if changed := get(listener, map[string]string{"Range": "bytes=4-", "If-Range": `"10-old"`}); changed.Code != http.StatusOK || changed.Body.String() != "0123456789" {
		t.Errorf("resume of a changed file = %d %q, want the whole file", changed.Code, changed.Body)
	}
	if got := get(stranger, nil).Code; got != http.StatusNotFound {
		t.Errorf("a hidden library = %d, want 404", got)
	}
	fixture.playback.files[0].SizeBytes = 11
	if got := get(listener, nil).Code; got != http.StatusNotFound {
		t.Errorf("a file of another size = %d, want 404", got)
	}
	fixture.playback.files[0] = apiserver.PlaybackFile{MediaObjectID: 5, AbsolutePath: "/media/music/gone.flac", RootFolderID: root.ID}
	if got := get(listener, nil).Code; got != http.StatusNotFound {
		t.Errorf("a missing file = %d, want 404", got)
	}
}
