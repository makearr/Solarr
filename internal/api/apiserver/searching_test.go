package apiserver_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/settings"
)

func TestSearchingSettings_AreAdministratorOnly(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "listener", settings.RoleReadonly)
	cookies := fixture.signIn(t, "listener")
	if recorder := fixture.do(authedGet(t, cookies, "/api/v1/settings/searching")); recorder.Code != http.StatusForbidden {
		t.Errorf("GET = %d, want 403", recorder.Code)
	}
	if recorder := fixture.do(authedPut(t, cookies, "/api/v1/settings/searching/libraries/1", `{"enabled":true,"share":1,"split":{"new":1,"gap":1,"upgrade":1},"use_default":true,"upgrades_below_target":true}`)); recorder.Code != http.StatusForbidden {
		t.Errorf("PUT = %d, want 403", recorder.Code)
	}
}

func TestSearchingSettings_ALibraryRowIsSavedAndReadBackWithItsShare(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")
	library, err := fixture.cache.CreateCategory(t.Context(), "movie", "Films", 100)
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/settings/searching/libraries/"
	id := strconv.FormatInt(library.ID, 10)

	recorder := fixture.do(authedPut(t, cookies, path+id, `{"enabled":false,"share":7,"split":{"new":3,"gap":1,"upgrade":0},"use_default":false,"hunt_old_missing":false,"upgrades_below_target":false}`))
	var saved gen.SearchingLibrary
	if recorder.Code != http.StatusOK || json.Unmarshal(recorder.Body.Bytes(), &saved) != nil {
		t.Fatalf("PUT = %d %s", recorder.Code, recorder.Body)
	}
	if saved.Enabled || saved.Share != 7 || saved.Split != (gen.SearchSplit{New: 3, Gap: 1, Upgrade: 0}) || saved.UseDefault || saved.HuntOldMissing == nil || *saved.HuntOldMissing || saved.UpgradesBelowTarget || saved.HasTarget {
		t.Errorf("saved = %+v", saved)
	}

	recorder = fixture.do(authedGet(t, cookies, "/api/v1/settings/searching"))
	var all gen.SearchingSettings
	if recorder.Code != http.StatusOK || json.Unmarshal(recorder.Body.Bytes(), &all) != nil {
		t.Fatalf("GET = %d %s", recorder.Code, recorder.Body)
	}
	found := false
	for _, row := range all.Libraries {
		if row.CategoryId == library.ID {
			found = true
			if row.Enabled || row.Share != 7 || row.Split != (gen.SearchSplit{New: 3, Gap: 1, Upgrade: 0}) || row.UpgradesBelowTarget {
				t.Errorf("row = %+v, want the saved choices", row)
			}
		}
	}
	if !found {
		t.Fatalf("libraries = %+v, want the new library among them", all.Libraries)
	}

	recorder = fixture.do(authedPut(t, cookies, path+id, `{"enabled":true,"share":500,"split":{"new":1,"gap":1,"upgrade":1},"use_default":true,"upgrades_below_target":true}`))
	if recorder.Code != http.StatusBadRequest {
		t.Errorf("share 500 = %d, want 400", recorder.Code)
	}
	// Following the default forgets the library's own old-missing choice and keeps its own split for later.
	recorder = fixture.do(authedPut(t, cookies, path+id, `{"enabled":true,"share":2,"split":{"new":3,"gap":1,"upgrade":0},"use_default":true,"hunt_old_missing":true,"upgrades_below_target":true}`))
	if recorder.Code != http.StatusOK || json.Unmarshal(recorder.Body.Bytes(), &saved) != nil || !saved.UseDefault || saved.HuntOldMissing != nil || saved.Split.New != 3 {
		t.Errorf("use default = %d %+v", recorder.Code, saved)
	}
	if recorder := fixture.do(authedPut(t, cookies, path+"9999", `{"enabled":true,"share":1,"split":{"new":1,"gap":1,"upgrade":1},"use_default":true,"upgrades_below_target":true}`)); recorder.Code != http.StatusNotFound {
		t.Errorf("unknown library = %d, want 404", recorder.Code)
	}
}
