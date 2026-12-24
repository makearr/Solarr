package slskd_test

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/clienttest"
	"github.com/makearr/Solarr/internal/acquiring/download"
	"github.com/makearr/Solarr/internal/acquiring/slskd"
	"github.com/makearr/Solarr/internal/platform/clock"
)

const interrupted = `[{"username":"peer","directories":[{"directory":"@@music\\A\\Half","files":[
 {"id":"1","filename":"@@music\\A\\Half\\01.flac","state":"Completed, Succeeded","size":10,"averageSpeed":600000},
 {"id":"2","filename":"@@music\\A\\Half\\02.flac","state":"Completed, Errored","size":20,"bytesRemaining":20,"averageSpeed":1}]},
 {"directory":"@@music\\A\\Done","files":[{"id":"3","filename":"@@music\\A\\Done\\01.flac","state":"Completed, Succeeded","size":5,"averageSpeed":400000}]}]}]`

const halfRef = `peer|@@music\A\Half`

func signedOut() *clienttest.Server {
	return &clienttest.Server{Routes: map[string]clienttest.Route{
		"/api/v0/server":              {Body: `{"isConnected":false,"isLoggedIn":false}`},
		"/api/v0/options":             {Body: `{"directories":{"downloads":"/app/downloads"}}`},
		"/api/v0/transfers/downloads": {Body: interrupted},
	}}
}

// Signed out, what is unfinished waits and is no failure of the release; what arrived stays arrived.
func TestDownloader_UnfinishedDownloadsWaitWhileSignedOut(t *testing.T) {
	server := signedOut()
	got, err := driver(t, server).Downloads(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	for _, one := range got {
		waiting := one.State == download.StateFailed && one.LocalError && one.Error == download.OfflineError
		done := one.State == download.StateCompleted && !one.LocalError
		if finished := one.Name == "Done" || one.Name == "01.flac"; finished != done || finished == waiting {
			t.Errorf("%s: %+v", one.ClientRef, one)
		}
	}
	if _, err := driver(t, server).Add(t.Context(), download.AddRequest{File: []byte(release)}); err == nil || errors.Is(err, download.ErrRefused) {
		t.Errorf("Add while signed out: %v, want an error that is no refusal", err)
	}
	for _, seen := range server.Seen {
		if seen.Method == http.MethodPost {
			t.Errorf("asked a peer while signed out: %s", seen.Path)
		}
	}
}

func TestDownloader_RetryAsksTheSamePeerForTheFailedFiles(t *testing.T) {
	server := &clienttest.Server{Routes: map[string]clienttest.Route{
		"/api/v0/transfers/downloads":               {Body: interrupted},
		"POST /api/v0/transfers/downloads/peer":     {Status: http.StatusCreated},
		"DELETE /api/v0/transfers/downloads/peer/2": {},
	}}
	retrier, ok := driver(t, server).(download.Retrier)
	if !ok {
		t.Fatal("slskd cannot retry")
	}
	if err := retrier.Retry(t.Context(), halfRef); err != nil {
		t.Fatal(err)
	}
	var calls []string
	for _, seen := range server.Seen {
		if seen.Method != http.MethodGet {
			calls = append(calls, seen.Method+" "+seen.Path+" "+seen.Body)
		}
	}
	want := []string{`POST /api/v0/transfers/downloads/peer [{"filename":"@@music\\A\\Half\\02.flac","size":20}]`, "DELETE /api/v0/transfers/downloads/peer/2 "}
	if len(calls) != 2 || calls[0] != want[0] || calls[1] != want[1] {
		t.Errorf("calls %q, want %q", calls, want)
	}
	for name, answer := range map[string]clienttest.Route{
		"an offline peer": {Status: http.StatusInternalServerError},
		"a file gone":     {Status: http.StatusCreated, Body: `{"failed":["02.flac: not shared"]}`},
	} {
		// A fresh client each: after a server error the host is left alone for a while, by the fake clock.
		server := &clienttest.Server{Routes: map[string]clienttest.Route{
			"/api/v0/transfers/downloads": {Body: interrupted}, "POST /api/v0/transfers/downloads/peer": answer,
		}}
		again, ok := driver(t, server).(download.Retrier)
		if !ok {
			t.Fatal("slskd cannot retry")
		}
		if err := again.Retry(t.Context(), halfRef); !errors.Is(err, download.ErrRefused) {
			t.Errorf("%s: %v, want ErrRefused", name, err)
		}
		for _, seen := range server.Seen {
			if seen.Method == http.MethodDelete {
				t.Errorf("%s: the failed transfer was forgotten", name)
			}
		}
	}
}

func TestDownloader_LearnsHowFastAPeerIs(t *testing.T) {
	server := signedOut()
	fake := clock.NewFakeAtEpoch()
	peers := &download.PeerSpeeds{}
	client := slskd.NewClient(httpClient(t, server), "http://slskd:5030", "key")
	if _, err := (slskd.Downloader{Client: client, Peers: peers, Clock: fake}).Downloads(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	if speed, ok := peers.Of("peer", fake.Now().Add(time.Hour)); !ok || speed != 500000 {
		t.Errorf("speed %d %v, want 500000 for an hour", speed, ok)
	}
}
