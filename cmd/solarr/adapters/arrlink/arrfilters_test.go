package arrlink

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/arrimport"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

type servedPaths map[string]string

func (s servedPaths) RoundTrip(request *http.Request) (*http.Response, error) {
	body, known := s[request.URL.Path]
	if !known {
		return &http.Response{StatusCode: 404, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("{}"))}, nil
	}
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func arrServing(paths servedPaths) arrimport.LidarrClient {
	fake := clock.NewFakeAtEpoch()
	return arrimport.NewLidarrClient(httpx.NewClient(fake, httpx.NewGuard(nil, nil, nil),
		httpx.NewLimiter(fake, httpx.Config{Defaults: httpx.Limits{}}, httpx.NoJitter),
		httpx.NewBreaker(fake, httpx.BreakerConfig{FailureThreshold: 100, Cooldown: time.Minute}),
		httpx.ClientConfig{Provider: "arr-filter-test", UserAgent: "test", Transport: paths}), "http://lidarr.local", "key")
}

func TestTakeFiltersKeepsThePersonsOwnAndReplacesTheOnesTakenBefore(t *testing.T) {
	cache := newSetupCache(t)
	registry, err := media.NewRegistry(music.Module{})
	if err != nil {
		t.Fatal(err)
	}
	category, err := cache.CreateCategory(t.Context(), "music", "Records", 1)
	if err != nil {
		t.Fatal(err)
	}
	user, err := cache.CreateUser(t.Context(), clock.NewFakeAtEpoch(), "someone", "x", settings.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	sync := ArrSync{Cache: cache, Registry: registry, WorkFacets: func(string) []library.WorkFacet { return nil }}
	key, _, ok := sync.filterList(category)
	if !ok {
		t.Fatal("music has no list to keep filters in")
	}
	own := `{"id":"mine","name":"Mine","conditions":[{"field":"name","op":"contains","value":"x"}],"quick":{"q":"a"}}`
	if err := cache.SetPreference(t.Context(), user.ID, key, "["+own+"]"); err != nil {
		t.Fatal(err)
	}
	client := arrServing(servedPaths{
		"/api/v1/customfilter": `[
			{"id":4,"type":"artist","label":"Followed","filters":[{"key":"monitored","type":"equal","value":[true]}]},
			{"id":5,"type":"artist","label":"Unknown rule","filters":[{"key":"nextAlbum","type":"equal","value":["x"]}]},
			{"id":6,"type":"history","label":"Elsewhere","filters":[{"key":"monitored","type":"equal","value":[true]}]}]`,
		"/api/v1/tag": `[]`, "/api/v1/qualityprofile": `[]`,
	})
	instance := settings.ArrInstance{ID: 7, App: settings.ArrAppLidarr}
	for range 2 {
		if err := sync.takeFilters(t.Context(), instance, client, []int64{category.ID}, user.ID); err != nil {
			t.Fatal(err)
		}
	}
	got, _, err := cache.GetPreference(t.Context(), user.ID, key)
	want := "[" + own + `,{"id":"arr7-4","name":"Followed","conditions":[{"field":"monitored","op":"is","value":"true"}]}]`
	if err != nil || got != want {
		t.Errorf("saved filters = %s, %v\nwant %s", got, err, want)
	}

	from, err := sync.readFilters(t.Context(), instance, client)
	if err != nil {
		t.Fatal(err)
	}
	previews := sync.previewFilters(from, category)
	if len(previews) != 2 || len(previews[0].Missing) != 0 || len(previews[1].Missing) != 1 || previews[1].Missing[0] != "nextAlbum" {
		t.Errorf("preview = %+v, want Followed taken and the unknown rule named", previews)
	}
}
