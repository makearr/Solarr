package apiserver_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/settings"
)

func TestRecommendations_TheMixedFeedTakesLibrariesInTurnAcrossPages(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")
	movies, _ := fixture.cache.CreateCategory(t.Context(), "movie", "Movies", 10)
	series, _ := fixture.cache.CreateCategory(t.Context(), "tv", "Series", 20)
	if err := fixture.cache.SetDiscoverEnabled(t.Context(), fixture.clock, true); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{movies.ID, series.ID} {
		library, _ := fixture.cache.LibraryDiscover(t.Context(), id)
		library.Enabled = true
		if err := fixture.cache.SetLibraryDiscover(t.Context(), library); err != nil {
			t.Fatal(err)
		}
	}
	// The films outnumber and outrank the series, which would flood a single ranking.
	fixture.discoverPool.items = append(discoverItems(movies.ID, 7, 1), discoverItems(series.ID, 3, 20)...)

	read := func(extra string) []int64 {
		t.Helper()
		var seen []int64
		path := "/api/v1/discover/recommendations?limit=3" + extra
		for range 12 {
			recorder := fixture.do(authedGet(t, cookies, path))
			if recorder.Code != http.StatusOK {
				t.Fatalf("GET = %d, %s", recorder.Code, recorder.Body)
			}
			var page gen.RecommendationPage
			if err := json.Unmarshal(recorder.Body.Bytes(), &page); err != nil {
				t.Fatal(err)
			}
			for _, item := range page.Items {
				seen = append(seen, item.Id)
			}
			if page.NextCursor == nil {
				return seen
			}
			path = "/api/v1/discover/recommendations?limit=3" + extra + "&cursor=" + *page.NextCursor
		}
		t.Fatalf("no last page: %v", seen)
		return nil
	}

	if got, want := read(""), []int64{1, 20, 2, 21, 3, 22, 4, 5, 6, 7}; !reflect.DeepEqual(got, want) {
		t.Errorf("even = %v, want %v", got, want)
	}
	if got, want := read("&weight="+itoa(movies.ID)+":2"), []int64{1, 20, 2, 3, 21, 4, 5, 22, 6, 7}; !reflect.DeepEqual(got, want) {
		t.Errorf("films twice = %v, want %v", got, want)
	}
	if got, want := read("&weight="+itoa(movies.ID)+":0"), []int64{20, 21, 22}; !reflect.DeepEqual(got, want) {
		t.Errorf("films left out = %v, want %v", got, want)
	}
	for _, bad := range []string{"weight=1:6", "weight=1", "cursor=" + "e30"} {
		if recorder := fixture.do(authedGet(t, cookies, "/api/v1/discover/recommendations?"+bad)); recorder.Code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", bad, recorder.Code)
		}
	}
}
