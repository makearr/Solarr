package sabnzbd_test

import (
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/download"
	"github.com/makearr/Solarr/internal/acquiring/sabnzbd"
)

// modeTransport answers each SABnzbd mode with its own body.
type modeTransport map[string]string

func (m modeTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusOK, Header: make(http.Header),
		Body: io.NopCloser(strings.NewReader(m[request.URL.Query().Get("mode")])), Request: request,
	}, nil
}

// The queue and the history become one list in Solarr's states; only a completed download has a path.
func TestDownloader_MapsQueueAndHistory(t *testing.T) {
	client := sabnzbd.NewClient(newTestClient(t, modeTransport{"queue": queueFixtureJSON, "history": historyFixtureJSON}),
		"http://sabnzbd.local:8080", "key")

	downloads, err := sabnzbd.Downloader{Client: client}.Downloads(t.Context(), "music")
	if err != nil {
		t.Fatalf("Downloads: %v", err)
	}
	var got []string
	for _, entry := range downloads {
		got = append(got, entry.ClientRef+" "+string(entry.State)+" "+entry.Path)
	}
	want := []string{
		"SABnzbd_nzo_abc123 downloading ",
		"SABnzbd_nzo_def456 queued ",
		"SABnzbd_nzo_abc123 completed /downloads/complete/Heka-Zanuvode-1988-FLAC",
		"SABnzbd_nzo_def456 failed ",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("downloads = %q, want %q", got, want)
	}
	if downloads[3].Error != "Repair failed, not enough repair blocks" || downloads[3].State != download.StateFailed {
		t.Errorf("failed download = %+v, want its reason", downloads[3])
	}
}

// While SABnzbd fetches the NZB the job's filename is the fetch URL, API key included: never a name.
func TestDownloader_AGrabbingJobHasNoNameYet(t *testing.T) {
	queue := `{"queue":{"slots":[{"nzo_id":"SABnzbd_nzo_x","filename":"Trying to fetch NZB from http://p/1/download?apikey=secret",
		"cat":"music","mb":"0","mbleft":"0","percentage":"0","status":"Grabbing"}]}}`
	client := sabnzbd.NewClient(newTestClient(t, modeTransport{"queue": queue, "history": `{"history":{"slots":[]}}`}),
		"http://sabnzbd.local:8080", "key")

	downloads, err := sabnzbd.Downloader{Client: client}.Downloads(t.Context(), "music")
	if err != nil {
		t.Fatalf("Downloads: %v", err)
	}
	want := []download.Download{{ClientRef: "SABnzbd_nzo_x", Category: "music", State: download.StateQueued}}
	if !reflect.DeepEqual(downloads, want) {
		t.Errorf("downloads = %+v, want %+v", downloads, want)
	}
}

// A finished download that has left the newest history entries is still found, because the job is asked for by id.
func TestDownloader_AsksForNamedJobsInTheQueueAndInHistory(t *testing.T) {
	var asked []string
	transport := askedTransport{bodies: modeTransport{"queue": `{"queue":{"slots":[]}}`, "history": historyFixtureJSON}, asked: &asked}
	client := sabnzbd.NewClient(newTestClient(t, transport), "http://sabnzbd.local:8080", "key")

	downloads, err := sabnzbd.Downloader{Client: client}.DownloadsByRef(t.Context(), []string{"SABnzbd_nzo_abc123", "SABnzbd_nzo_def456"})
	if err != nil {
		t.Fatalf("DownloadsByRef: %v", err)
	}
	want := []string{"queue nzo_ids=SABnzbd_nzo_abc123,SABnzbd_nzo_def456 limit=", "history nzo_ids=SABnzbd_nzo_abc123,SABnzbd_nzo_def456 limit=1000"}
	if !reflect.DeepEqual(asked, want) {
		t.Errorf("asked %q, want %q", asked, want)
	}
	if len(downloads) == 0 {
		t.Error("no downloads came back")
	}
}

type askedTransport struct {
	bodies modeTransport
	asked  *[]string
}

func (r askedTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	query := request.URL.Query()
	*r.asked = append(*r.asked, query.Get("mode")+" nzo_ids="+query.Get("nzo_ids")+" limit="+query.Get("limit"))
	return r.bodies.RoundTrip(request)
}
