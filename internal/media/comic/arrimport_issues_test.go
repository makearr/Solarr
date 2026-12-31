package comic

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/arrimport"
	"github.com/makearr/Solarr/internal/importing/arrmap"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

type comicarrIssues struct{ series, issues string }

func (c comicarrIssues) RoundTrip(request *http.Request) (*http.Response, error) {
	body, header := c.series, make(http.Header)
	switch request.URL.Path {
	case "/api/auth/login":
		body, header = `{"success":true}`, http.Header{"Set-Cookie": {"session=abc; Path=/"}}
	case "/api/config":
		body = `{"version":"0.68.2"}`
	case "/api/series/4050":
		body = c.issues
	}
	return &http.Response{StatusCode: 200, Header: header, Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
}

// addsHeld answers every add with one work, as if it had just been made.
type addsHeld int64

func (addsHeld) LookupWorks(context.Context, media.AddLookup) ([]media.AddCandidate, error) {
	return nil, nil
}

func (a addsHeld) AddWork(context.Context, media.AddRequest) (media.AddResult, error) {
	return media.AddResult{WorkID: int64(a), Created: true}, nil
}

func TestComicarrImportCarriesWantedAndSkippedIssues(t *testing.T) {
	for _, test := range []struct {
		name, status string
		want         map[string]bool
	}{
		{"running", "Active", map[string]bool{"issue:1": false, "issue:1.5": true, "issue:2": true, "annual:Annual 1": false}},
		{"paused", "Paused", map[string]bool{"issue:1": false, "issue:1.5": false, "issue:2": true, "annual:Annual 1": false}},
	} {
		t.Run(test.name, func(t *testing.T) {
			service := comicService(t, Sources{ComicVine: fakeComicVine{issues: lanternIssues}})
			added, err := service.Add(t.Context(), AddRequest{IDs: map[string]string{ProviderComicVine: "4050"}, CategoryID: 1, ProfileID: 1, Monitor: MonitorFirst})
			if err != nil {
				t.Fatal(err)
			}
			parts, err := service.Desired.PartsByRef(t.Context(), added.WorkID)
			if err != nil {
				t.Fatal(err)
			}
			// Issue 2 is downloaded at Comicarr and wanted here: that status says nothing, so it stays.
			if err := service.Desired.SetPartMonitored(t.Context(), added.WorkID, parts["issue:2"].ID, true); err != nil {
				t.Fatal(err)
			}
			transport := comicarrIssues{
				series: `[{"ComicID":"4050","ComicName":"Lantern Wardens","ComicYear":"2019","Status":"` + test.status + `","ContentType":"comic"}]`,
				issues: `{"issues":[{"id":"a","number":"1","status":"Skipped"},{"id":"b","number":"1.5","status":"Wanted"},{"id":"c","number":"2","status":"Downloaded"}]}`,
			}
			fake := clock.NewFakeAtEpoch()
			client := httpx.NewClient(fake, httpx.NewGuard(nil, nil, nil), httpx.NewLimiter(fake, httpx.Config{Defaults: httpx.Limits{}}, httpx.NoJitter),
				httpx.NewBreaker(fake, httpx.BreakerConfig{FailureThreshold: 100, Cooldown: time.Minute}),
				httpx.ClientConfig{Provider: "comicarr-test", UserAgent: "test", Transport: transport})
			run := arrmap.Run{
				Client:   arrimport.NewLidarrClient(client, "http://comicarr.local", "reader:secret"),
				Place:    func(string) (int64, bool) { return 1, true },
				Progress: func(int64, int64) {},
				Options:  arrmap.Options{Monitored: true, Unmonitored: true},
			}
			run.Record = func(context.Context, library.NewArrImportItem) error { return nil }
			manager := ManagerImport{App: settings.ArrAppComicarr, Adding: addsHeld(added.WorkID), Monitors: arrmap.Monitors{Desired: service.Desired}}
			if _, err := manager.Import(t.Context(), run); err != nil {
				t.Fatal(err)
			}
			parts, err = service.Desired.PartsByRef(t.Context(), added.WorkID)
			if err != nil {
				t.Fatal(err)
			}
			for ref, want := range test.want {
				if parts[ref].Monitored != want {
					t.Errorf("%s monitored = %v, want %v", ref, parts[ref].Monitored, want)
				}
			}
		})
	}
}
