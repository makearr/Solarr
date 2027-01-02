package apiserver_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/settings"
)

type fakeDiscoverRows struct {
	asked     []apiserver.DiscoverRowFilter
	previewed []settings.DiscoverAutoRow
}

func (f *fakeDiscoverRows) Preview(_ context.Context, row settings.DiscoverAutoRow) ([]apiserver.DiscoverPreviewItem, error) {
	f.previewed = append(f.previewed, row)
	return []apiserver.DiscoverPreviewItem{{Title: "Film", WouldAdd: true}}, nil
}

func (*fakeDiscoverRows) NewSeasons(context.Context, int64) ([]apiserver.DiscoverItem, error) {
	return []apiserver.DiscoverItem{
		{ID: 1, CategoryID: 1, WorkID: 1, Title: "One", Season: 2, SeasonDate: "2027-01-01", Age: 6, Types: []string{}, Genres: []string{}},
		{ID: 2, CategoryID: 1, WorkID: 2, Title: "Two", Season: 3, Age: 18, Types: []string{}, Genres: []string{}},
		{ID: 3, CategoryID: 1, WorkID: 3, Title: "Three", Season: 4, Age: 6, Types: []string{}, Genres: []string{}},
	}, nil
}

func (*fakeDiscoverRows) Added(context.Context) ([]apiserver.DiscoverRowAddition, error) {
	return []apiserver.DiscoverRowAddition{{RowID: 1, CategoryID: 1, WorkID: 9, Title: "Film", Held: true}}, nil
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

func TestDiscoverRows_AnAdministratorSavesARowThatAddsByItself(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	fixture.createUser(t, "viewer", settings.RoleReadonly)
	cookies := fixture.signIn(t, "admin")
	movies, _ := fixture.cache.CreateCategory(t.Context(), "movie", "Movies", 10)
	id := itoa(movies.ID)
	row := `{"category_id":` + id + `,"name":"Gems","filter":{"min_rating":8},"per_day":2,"min_rating":7,"search":true}`

	if recorder := fixture.do(authedPost(t, cookies, "/api/v1/settings/discover/rows/preview", row)); recorder.Code != http.StatusOK || len(fixture.discoverRows.previewed) != 1 {
		t.Fatalf("preview = %d, %s", recorder.Code, recorder.Body)
	}
	if stored, _ := fixture.cache.DiscoverAutoRows(t.Context()); len(stored) != 0 {
		t.Fatalf("a preview saved %+v", stored)
	}
	recorder := fixture.do(authedPut(t, cookies, "/api/v1/settings/discover/rows", row))
	if recorder.Code != http.StatusOK {
		t.Fatalf("PUT = %d, %s", recorder.Code, recorder.Body)
	}
	stored, err := fixture.cache.DiscoverAutoRows(t.Context())
	if err != nil || len(stored) != 1 || stored[0].Name != "Gems" || stored[0].PerDay != 2 || !stored[0].Search {
		t.Fatalf("stored = %+v, %v", stored, err)
	}
	recorder = fixture.do(authedGet(t, cookies, "/api/v1/settings/discover/rows"))
	var listed gen.DiscoverAutoRows
	if err := json.Unmarshal(recorder.Body.Bytes(), &listed); err != nil || len(listed.Rows) != 1 || len(listed.Added) != 1 || *listed.Rows[0].Filter.MinRating != 8 {
		t.Errorf("GET = %s, %v", recorder.Body, err)
	}
	if recorder := fixture.do(authedPut(t, cookies, "/api/v1/settings/discover/rows", `{"category_id":`+id+`,"name":"x","filter":{},"per_day":0,"min_rating":0,"search":false}`)); recorder.Code != http.StatusBadRequest {
		t.Errorf("no limit = %d, want 400", recorder.Code)
	}
	viewer := fixture.signIn(t, "viewer")
	if recorder := fixture.do(authedPut(t, viewer, "/api/v1/settings/discover/rows", row)); recorder.Code != http.StatusForbidden {
		t.Errorf("a viewer saved a row: %d", recorder.Code)
	}
	if recorder := fixture.do(authedPost(t, viewer, "/api/v1/settings/discover/rows/preview", row)); recorder.Code != http.StatusForbidden || len(fixture.discoverRows.previewed) != 1 {
		t.Errorf("a viewer previewed a row: %d", recorder.Code)
	}
	if recorder := fixture.do(authedDelete(t, cookies, "/api/v1/settings/discover/rows/"+itoa(stored[0].ID))); recorder.Code != http.StatusNoContent {
		t.Fatalf("DELETE = %d", recorder.Code)
	}
	if stored, _ := fixture.cache.DiscoverAutoRows(t.Context()); len(stored) != 0 {
		t.Errorf("still stored: %+v", stored)
	}
}

func TestDiscoverRows_NewSeasonsComeFromTheLibraryPageByPage(t *testing.T) {
	fixture := newWorksFixture(t)
	user := fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")
	movies, _ := fixture.cache.CreateCategory(t.Context(), "movie", "Movies", 10)
	if err := fixture.cache.SetDiscoverEnabled(t.Context(), fixture.clock, true); err != nil {
		t.Fatal(err)
	}
	var seen []string
	cursor := ""
	for range 3 {
		recorder := fixture.do(authedPost(t, cookies, "/api/v1/discover/rows", `{"category_id":`+itoa(movies.ID)+`,"filter":{"new_season":true},"limit":2,"cursor":"`+cursor+`"}`))
		var page gen.RecommendationPage
		if err := json.Unmarshal(recorder.Body.Bytes(), &page); err != nil || recorder.Code != http.StatusOK {
			t.Fatalf("POST = %d, %s", recorder.Code, recorder.Body)
		}
		for _, item := range page.Items {
			seen = append(seen, fmt.Sprintf("%s %d %d", item.Title, *item.Season, *item.LibraryId))
		}
		if page.NextCursor == nil {
			break
		}
		cursor = *page.NextCursor
	}
	if want := []string{"One 2 1", "Two 3 2", "Three 4 3"}; !reflect.DeepEqual(seen, want) {
		t.Errorf("seen %v, want %v", seen, want)
	}
	if len(fixture.discoverPool.queries) != 0 || len(fixture.discoverRows.asked) != 0 {
		t.Errorf("the pool was asked: %+v", fixture.discoverPool.queries)
	}
	age := int64(12)
	user.Limits.MaxAge = &age
	if err := fixture.cache.SetUserLimits(t.Context(), user.ID, user.Limits); err != nil {
		t.Fatal(err)
	}
	recorder := fixture.do(authedPost(t, cookies, "/api/v1/discover/rows", `{"category_id":`+itoa(movies.ID)+`,"filter":{"new_season":true}}`))
	var page gen.RecommendationPage
	if err := json.Unmarshal(recorder.Body.Bytes(), &page); err != nil || len(page.Items) != 2 {
		t.Errorf("a limited account saw %s, %v", recorder.Body, err)
	}
}
