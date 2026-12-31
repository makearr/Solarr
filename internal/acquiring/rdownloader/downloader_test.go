package rdownloader_test

import (
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/download"
	"github.com/makearr/Solarr/internal/acquiring/rdownloader"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

type server struct {
	answers map[string]string
	writes  []string
}

func (s *server) RoundTrip(request *http.Request) (*http.Response, error) {
	status, body := http.StatusOK, s.answers[request.URL.Path]
	if request.Header.Get("Authorization") != "Bearer tok" {
		status, body = http.StatusUnauthorized, `{}`
	} else if request.Method != http.MethodGet {
		var sent []byte
		if request.Body != nil {
			sent, _ = io.ReadAll(request.Body)
		}
		s.writes = append(s.writes, strings.TrimSpace(request.Method+" "+request.URL.RequestURI()+" "+string(sent)))
	}
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
}

func client(transport http.RoundTripper, token string) rdownloader.Client {
	fake := clock.NewFakeAtEpoch()
	limiter := httpx.NewLimiter(fake, httpx.Config{Defaults: httpx.Limits{}}, httpx.NoJitter)
	breaker := httpx.NewBreaker(fake, httpx.BreakerConfig{FailureThreshold: 100, Cooldown: time.Minute})
	return rdownloader.NewClient(httpx.NewClient(fake, httpx.NewGuard(nil, nil, nil), limiter, breaker, httpx.ClientConfig{
		Provider: "rdownloader-test", UserAgent: "test", Transport: transport,
	}), "http://rd.local", token)
}

func TestDownloadsAreOneProtocolsPackagesWithTheirFilesAndTheHistoryOfClearedOnes(t *testing.T) {
	app := &server{answers: map[string]string{
		"/api/v1/categories": `[{"id":"c1","name":"solarr"}]`,
		"/api/v1/packages": `[
			{"id":"p1","name":"One","kind":"usenet","category_id":"c1","state":"downloading","destination":"/d/One"},
			{"id":"p2","name":"Two","kind":"usenet","category_id":"c1","state":"completed","destination":"/d/Two"},
			{"id":"p3","name":"Held","kind":"usenet","category_id":"c1","state":"queued","destination":"/d/Held"},
			{"id":"p4","name":"Other protocol","kind":"torrent","category_id":"c1","state":"completed","destination":"/d/x"},
			{"id":"p5","name":"Elsewhere","kind":"usenet","state":"completed","destination":"/d/y"}]`,
		"/api/v1/downloads": `[
			{"id":"f1","package_id":"p1","state":"downloading","total_bytes":"100","committed_bytes":"40"},
			{"id":"f2","package_id":"p2","state":"completed","total_bytes":"50","committed_bytes":"50"},
			{"id":"f3","package_id":"p3","state":"paused","total_bytes":"10","committed_bytes":"0"}]`,
		"/api/v1/history": `[
			{"package_id":"p2","name":"Two","kind":"usenet","category":"solarr","outcome":"completed","destination":"/d/Two"},
			{"package_id":"p6","name":"Cleared","kind":"usenet","category":"solarr","outcome":"failed","error_code":"x.y","total_bytes":"7"}]`,
	}}
	got, err := rdownloader.NewUsenet(client(app, "tok")).Downloads(t.Context(), "solarr")
	if err != nil {
		t.Fatal(err)
	}
	want := []download.Download{
		{ClientRef: "p1", Name: "One", Category: "solarr", State: download.StateDownloading, SizeBytes: 100, SizeLeftBytes: 60, NoSeedingTime: true},
		{ClientRef: "p2", Name: "Two", Category: "solarr", State: download.StateCompleted, SizeBytes: 50, Path: "/d/Two", NoSeedingTime: true},
		{ClientRef: "p3", Name: "Held", Category: "solarr", State: download.StatePaused, SizeBytes: 10, SizeLeftBytes: 10, NoSeedingTime: true},
		{ClientRef: "p6", Name: "Cleared", Category: "solarr", State: download.StateFailed, SizeBytes: 7, Error: "rDownloader reports x.y"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("downloads = %+v\nwant %+v", got, want)
	}
}

func TestAddingAndRemoving(t *testing.T) {
	app := &server{answers: map[string]string{
		"/api/v1/categories":                    `[{"id":"c1","name":"Solarr"}]`,
		"/api/v1/nzb/imports":                   `{"id":"n1","state":"imported"}`,
		"/api/v1/nzb/imports/n1/enqueue":        `{"id":"p1"}`,
		"/api/v1/torrents/import":               `{"packages":[{"id":"g1"}]}`,
		"/api/v1/collector/packages/g1/enqueue": `{"id":"p2"}`,
		"/api/v1/downloads":                     `[{"id":"f1","package_id":"p1"},{"id":"f9","package_id":"other"}]`,
	}}
	usenet, torrent := rdownloader.NewUsenet(client(app, "tok")), rdownloader.NewTorrent(client(app, "tok"))
	ref, err := usenet.AddNZB(t.Context(), download.AddRequest{Name: "r", File: []byte("x"), Category: "solarr"})
	if err != nil || ref != "p1" {
		t.Fatalf("AddNZB = %q, %v", ref, err)
	}
	if ref, err := torrent.AddTorrentFile(t.Context(), "hash", download.AddRequest{Name: "t", File: []byte("x")}); err != nil || ref != "p2" {
		t.Fatalf("AddTorrentFile = %q, %v", ref, err)
	}
	app.writes = nil
	if err := usenet.Pause(t.Context(), []string{"p1"}); err != nil {
		t.Fatal(err)
	}
	if err := usenet.Remove(t.Context(), "p1", true); err != nil {
		t.Fatal(err)
	}
	want := []string{`POST /api/v1/downloads/bulk {"action":"pause","ids":["f1"]}`, "DELETE /api/v1/packages/p1?force=true&delete_files=true"}
	if !reflect.DeepEqual(app.writes, want) {
		t.Errorf("writes = %q, want %q", app.writes, want)
	}
	if _, err := usenet.AddNZB(t.Context(), download.AddRequest{Name: "r", File: []byte("x"), Category: "absent"}); err == nil {
		t.Error("a category rDownloader lacks was accepted")
	}
	if _, err := rdownloader.NewUsenet(client(app, "wrong")).Probe(t.Context()); !errors.Is(err, rdownloader.ErrBadToken) {
		t.Errorf("Probe with a wrong token = %v", err)
	}
}

// The shape the real program answers: 64-bit figures as strings, and a queued package whose files wait to be retried.
func TestAStuckPackageShowsWhyItIsRetrying(t *testing.T) {
	app := &server{answers: map[string]string{
		"/api/v1/categories": `[{"id":"c1","name":"solarr"}]`,
		"/api/v1/packages": `[{"id":"p1","name":"Quiet Pier","kind":"usenet","category_id":"c1","state":"queued","nzb_import_id":"n1",
			"destination":"/downloads/solarr/Quiet Pier","completed_at":null,"postprocess":{"stage":null,"percent":null}}]`,
		"/api/v1/downloads": `[
			{"id":"f1","package_id":"p1","state":"retry_wait","total_bytes":"54946941","committed_bytes":"0","retry_count":6,"next_retry_at":"2026-01-01T00:00:00Z",
			 "last_error":{"category":{"kind":"transient","retry_after_seconds":null},"message":"no enabled NNTP server is configured"}},
			{"id":"f2","package_id":"p1","state":"queued","total_bytes":null,"committed_bytes":5,"last_error":null}]`,
		"/api/v1/history": `[{"package_id":"p2","name":"Cleared","kind":"usenet","category":"solarr","outcome":"completed","destination":"/d","total_bytes":"7"}]`,
	}}
	got, err := rdownloader.NewUsenet(client(app, "tok")).Downloads(t.Context(), "solarr")
	if err != nil {
		t.Fatal(err)
	}
	want := []download.Download{
		{ClientRef: "p1", Name: "Quiet Pier", Category: "solarr", State: download.StateQueued, SizeBytes: 54946941, SizeLeftBytes: 54946941,
			Error: "rDownloader reports no enabled NNTP server is configured", NoSeedingTime: true},
		{ClientRef: "p2", Name: "Cleared", Category: "solarr", State: download.StateCompleted, SizeBytes: 7, Path: "/d"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("downloads = %+v\nwant %+v", got, want)
	}
}
