package apiserver_test

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/settings"
)

type fakeDiscoverRows struct {
	asked []apiserver.DiscoverRowFilter
}

func (*fakeDiscoverRows) Fields(context.Context, int64) ([]string, []apiserver.DiscoverOption, error) {
	return []string{"genre"}, []apiserver.DiscoverOption{{ID: "Drama", Name: "Drama"}}, nil
}

func (*fakeDiscoverRows) Options(_ context.Context, _, _ int64, field, query, _ string) ([]apiserver.DiscoverOption, error) {
	return []apiserver.DiscoverOption{{ID: "1", Name: field + " " + query}}, nil
}

func (f *fakeDiscoverRows) Read(_ context.Context, _ int64, filter apiserver.DiscoverRowFilter) (apiserver.DiscoverPoolRow, error) {
	if filter.Studio != "" {
		return apiserver.DiscoverPoolRow{}, apiserver.ErrRowNotOffered
	}
	f.asked = append(f.asked, filter)
	return apiserver.DiscoverPoolRow{List: "row:x", Genre: filter.Genre}, nil
}

func TestDiscoverRows_ReadTheRowOfALibraryTheCallerCanSee(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")
	movies, _ := fixture.cache.CreateCategory(t.Context(), "movie", "Movies", 10)
	if err := fixture.cache.SetDiscoverEnabled(t.Context(), fixture.clock, true); err != nil {
		t.Fatal(err)
	}
	fixture.discoverPool.items = discoverItems(movies.ID, 2, 1)
	fixture.discoverPool.items[0].Types = []string{"trending", "row:x"}
	id := itoa(movies.ID)

	recorder := fixture.do(authedPost(t, cookies, "/api/v1/discover/rows", `{"category_id":`+id+`,"filter":{"genre":"Drama","min_rating":7.5}}`))
	if recorder.Code != http.StatusOK {
		t.Fatalf("POST = %d, %s", recorder.Code, recorder.Body)
	}
	var page gen.RecommendationPage
	if err := json.Unmarshal(recorder.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 2 || !reflect.DeepEqual(page.Items[0].Types, []string{"trending"}) {
		t.Errorf("items = %+v, a row is no list to name", page.Items)
	}
	if want := []apiserver.DiscoverRowFilter{{Genre: "Drama", MinRating: 7.5}}; !reflect.DeepEqual(fixture.discoverRows.asked, want) {
		t.Errorf("asked %+v", fixture.discoverRows.asked)
	}
	if row := fixture.discoverPool.queries[0].Row; row == nil || row.List != "row:x" || row.Genre != "Drama" {
		t.Errorf("listed by %+v", row)
	}
	for path, want := range map[string]int{
		"/api/v1/discover/rows/fields?category_id=" + id:                          http.StatusOK,
		"/api/v1/discover/rows/options?category_id=" + id + "&field=person&q=ann": http.StatusOK,
		"/api/v1/discover/rows/fields?category_id=999":                            http.StatusNotFound,
	} {
		if recorder := fixture.do(authedGet(t, cookies, path)); recorder.Code != want {
			t.Errorf("%s = %d, want %d: %s", path, recorder.Code, want, recorder.Body)
		}
	}
	for body, want := range map[string]int{
		`{"category_id":` + id + `,"filter":{"studio":"5"}}`: http.StatusBadRequest,
		`{"category_id":999,"filter":{}}`:                    http.StatusNotFound,
	} {
		if recorder := fixture.do(authedPost(t, cookies, "/api/v1/discover/rows", body)); recorder.Code != want {
			t.Errorf("%s = %d, want %d", body, recorder.Code, want)
		}
	}
}
