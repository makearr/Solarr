package apiserver_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/logbuffer"
)

type fakeLogs struct{ ring *logbuffer.Ring }

func (f fakeLogs) Records(string, string, int) []apiserver.LogRecordRow {
	var rows []apiserver.LogRecordRow
	for _, each := range f.ring.Records(logbuffer.Filter{}) {
		rows = append(rows, apiserver.LogRecordRow{Time: each.Time, Level: each.Level, Message: each.Message, Attrs: each.Attrs})
	}
	return rows
}

func (f fakeLogs) Problems() []apiserver.LogProblemRow {
	var rows []apiserver.LogProblemRow
	for _, each := range f.ring.Problems() {
		rows = append(rows, apiserver.LogProblemRow{ID: each.ID, Message: each.Latest.Message, Count: each.Count, Reviewed: each.Reviewed})
	}
	return rows
}

func (f fakeLogs) Review(id string) bool { return f.ring.Review(id) }

// A browser's fault is logged with its address stripped, a flood is dropped, and a request says which it was.
func TestReportClientError_IsLoggedShortenedAndRateLimited(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "member", settings.RoleReadonly)
	cookies := fixture.signIn(t, "member")
	body, err := json.Marshal(map[string]string{
		"message": strings.Repeat("m", 600), "page": "/wanted?apikey=sekret#x", "stack": strings.Repeat("s", 5000),
	})
	if err != nil {
		t.Fatal(err)
	}
	var requestID string
	for range 25 {
		recorder := fixture.do(authedPost(t, cookies, "/api/v1/system/logs/client", string(body)))
		if recorder.Code != http.StatusNoContent {
			t.Fatalf("status = %d %s", recorder.Code, recorder.Body)
		}
		if requestID == "" {
			requestID = recorder.Header().Get("X-Request-ID")
		}
	}
	lines := fixture.logged.Records(logbuffer.Filter{Contains: "browser error"})
	if len(lines) != 20 {
		t.Fatalf("lines = %d, want 20", len(lines))
	}
	first := lines[len(lines)-1].Attrs
	want := []string{"error=" + strings.Repeat("m", 500), "page=/wanted", "stack=" + strings.Repeat("s", 4000), "request_id=" + requestID}
	if len(requestID) != 16 || !slices.Equal(first, want) {
		t.Errorf("attrs = %v", first)
	}
}

func TestLogProblems_AreForAdministratorsAndCanBeReviewed(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "member", settings.RoleReadonly)
	fixture.createUser(t, "boss", settings.RoleAdmin)
	member, admin := fixture.signIn(t, "member"), fixture.signIn(t, "boss")
	fixture.do(authedPost(t, member, "/api/v1/system/logs/client", `{"message":"boom"}`))
	id := fixture.logged.Problems()[0].ID

	for _, request := range []*http.Request{
		authedGet(t, member, "/api/v1/system/logs/problems"),
		authedPost(t, member, "/api/v1/system/logs/problems/"+id+"/reviewed", ""),
	} {
		if recorder := fixture.do(request); recorder.Code != http.StatusForbidden {
			t.Errorf("%s as a member = %d", request.URL.Path, recorder.Code)
		}
	}
	listed := fixture.do(authedGet(t, admin, "/api/v1/system/logs/problems"))
	if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), `"message":"browser error"`) {
		t.Errorf("listed = %d %s", listed.Code, listed.Body)
	}
	if got := fixture.do(authedPost(t, admin, "/api/v1/system/logs/problems/nope/reviewed", "")).Code; got != http.StatusNotFound {
		t.Errorf("unknown = %d", got)
	}
	if got := fixture.do(authedPost(t, admin, "/api/v1/system/logs/problems/"+id+"/reviewed", "")).Code; got != http.StatusNoContent ||
		!fixture.logged.Problems()[0].Reviewed {
		t.Errorf("reviewed = %d", got)
	}
}
