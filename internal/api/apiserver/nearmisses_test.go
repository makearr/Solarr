package apiserver_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/model"
)

func TestListNearMisses_ShowsTheBestRefusedReleases(t *testing.T) {
	fixture, cookies := searchableWorkFixture(t, settings.PermissionRead)
	fixture.works.nearMisses = []apiserver.NearMissRow{{ItemID: 9, WorkID: 42, CategoryID: 1, Group: "s01", Title: "KI Pecezinu", SearchedAt: time.Unix(500, 0)}}
	fixture.candidateSearcher.candidates = []apiserver.CandidateDecision{
		{ID: 1, Outcome: "ACCEPT"}, {ID: 2, Outcome: "REJECT"}, {ID: 3, Outcome: "DEFER"}, {ID: 4, Outcome: "REJECT"}, {ID: 5, Outcome: "REJECT"},
	}

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/wanted/near-misses"))
	var body gen.NearMisses
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil || recorder.Code != http.StatusOK || len(body.Items) != 1 {
		t.Fatalf("status = %d, body = %s, %v", recorder.Code, recorder.Body, err)
	}
	var shown []int64
	for _, release := range body.Items[0].Releases {
		shown = append(shown, release.Id)
	}
	if !slices.Equal(shown, []int64{2, 3, 4}) || body.Items[0].WorkId != 42 || body.NextCursor != nil {
		t.Errorf("releases = %v, body = %s; want the three best refused of work 42 and no next page", shown, recorder.Body)
	}
	if scope := fixture.candidateSearcher.lastScope; scope.Group == nil || *scope.Group != "s01" {
		t.Errorf("scope = %+v, want the item's group", scope)
	}
	if !fixture.works.lastFilter.Wanted {
		t.Error("the list is not limited to wanted items")
	}

	fixture.candidateSearcher.candidates = []apiserver.CandidateDecision{{ID: 1, Outcome: "ACCEPT"}}
	recorder = fixture.do(authedGet(t, cookies, "/api/v1/wanted/near-misses"))
	body = gen.NearMisses{}
	if !strings.Contains(recorder.Body.String(), `"items":[]`) {
		t.Errorf("body = %s, want an empty list for an item with nothing refused", recorder.Body)
	}
}

func TestListNearMisses_RanksWhatIsLeastWrongFirst(t *testing.T) {
	fixture, cookies := searchableWorkFixture(t, settings.PermissionRead)
	fixture.works.nearMisses = []apiserver.NearMissRow{{ItemID: 9, WorkID: 42, CategoryID: 1, Title: "KI Pecezinu"}}
	refused := func(id int64, rules ...string) apiserver.CandidateDecision {
		decision := apiserver.CandidateDecision{ID: id, Outcome: "REJECT"}
		for _, rule := range rules {
			decision.Rejections = append(decision.Rejections, model.Rejection{Rule: rule})
		}
		return decision
	}
	blocked := refused(1, "size_range")
	blocked.Blocklisted = true
	for _, tc := range []struct {
		decisions []apiserver.CandidateDecision
		want      []int64
	}{
		{[]apiserver.CandidateDecision{blocked, refused(2, "upgrade"), refused(3, "size_range", "resolution"), refused(4, "size_range"), {ID: 5, Outcome: "DEFER"}}, []int64{5, 4, 3}},
		{[]apiserver.CandidateDecision{blocked, refused(2, "implausible-size"), refused(3, "size_range")}, []int64{3, 2, 1}},
		// Equally wrong keeps the search's own order.
		{[]apiserver.CandidateDecision{refused(8, "size_range"), refused(6, "resolution")}, []int64{8, 6}},
	} {
		fixture.candidateSearcher.candidates = tc.decisions
		recorder := fixture.do(authedGet(t, cookies, "/api/v1/wanted/near-misses"))
		var body gen.NearMisses
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil || len(body.Items) != 1 {
			t.Fatalf("body = %s, %v", recorder.Body, err)
		}
		var shown []int64
		for _, release := range body.Items[0].Releases {
			shown = append(shown, release.Id)
		}
		if !slices.Equal(shown, tc.want) {
			t.Errorf("releases = %v, want %v", shown, tc.want)
		}
	}
}

func TestListNearMisses_PagesByTheCursorItGave(t *testing.T) {
	fixture, cookies := searchableWorkFixture(t, settings.PermissionRead)
	for id := range int64(25) {
		fixture.works.nearMisses = append(fixture.works.nearMisses, apiserver.NearMissRow{ItemID: id + 1, WorkID: 42, SearchedAt: time.Unix(500, 0)})
	}
	recorder := fixture.do(authedGet(t, cookies, "/api/v1/wanted/near-misses"))
	var body gen.NearMisses
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil || body.NextCursor == nil || *body.NextCursor != "500:20" {
		t.Fatalf("body = %s, %v; want a cursor after the twentieth item", recorder.Body, err)
	}
	// Nothing on this page has a decision left: it is empty and the list goes on.
	if len(body.Items) != 0 || !strings.Contains(recorder.Body.String(), `"items":[]`) {
		t.Errorf("body = %s, want an empty page", recorder.Body)
	}
	fixture.do(authedGet(t, cookies, "/api/v1/wanted/near-misses?cursor=500:20"))
	if fixture.works.nearBefore != (apiserver.NearMissCursor{At: 500, ItemID: 20}) {
		t.Errorf("before = %+v", fixture.works.nearBefore)
	}
	for _, bad := range []string{"500", "a:1", "1:b"} {
		if code := fixture.do(authedGet(t, cookies, "/api/v1/wanted/near-misses?cursor="+bad)).Code; code != http.StatusBadRequest {
			t.Errorf("cursor %q = %d, want 400", bad, code)
		}
	}
}
