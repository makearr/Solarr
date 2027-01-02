package apiserver_test

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
)

func TestKeptWorks_AreTheAdministratorsAndABoundedBatch(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "listener", settings.RoleReadonly)
	listener := fixture.signIn(t, "listener")
	for _, request := range []*http.Request{
		authedGet(t, listener, "/api/v1/categories/1/check/keep"),
		authedPost(t, listener, "/api/v1/categories/1/check/keep", `{"work_ids":[1]}`),
	} {
		if recorder := fixture.do(request); recorder.Code != http.StatusForbidden {
			t.Errorf("%s = %d, want 403", request.Method, recorder.Code)
		}
	}
	fixture.createUser(t, "admin", settings.RoleAdmin)
	admin := fixture.signIn(t, "admin")
	ids := make([]string, 501)
	for i := range ids {
		ids[i] = strconv.Itoa(i + 1)
	}
	for _, body := range []string{`{}`, `{"work_ids":[]}`, `{"work_ids":[` + strings.Join(ids, ",") + `]}`} {
		if recorder := fixture.do(authedPost(t, admin, "/api/v1/categories/1/check/keep", body)); recorder.Code != http.StatusBadRequest {
			t.Errorf("%d bytes = %d, want 400", len(body), recorder.Code)
		}
	}
}
