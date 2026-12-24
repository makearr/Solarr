package sabnzbd_test

import (
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/download"
	"github.com/makearr/Solarr/internal/acquiring/sabnzbd"
)

// byMode answers SABnzbd's one endpoint by its mode, and get_config by its section.
type byMode map[string]string

func (b byMode) RoundTrip(request *http.Request) (*http.Response, error) {
	query := request.URL.Query()
	key := query.Get("mode")
	if key == "get_config" {
		key += " " + query.Get("section")
	}
	body, found := b[key]
	status := http.StatusOK
	if !found {
		status = http.StatusInternalServerError
	}
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
}

func holdingsAnswers() byMode {
	return byMode{
		"queue": `{"queue":{"noofslots_total":1,"slots":[{"nzo_id":"q1","filename":"Lantern","cat":"solarr-music","status":"Downloading"}]}}`,
		"history": `{"history":{"noofslots":2,"slots":[{"nzo_id":"h1","name":"Orchard","category":"solarr-music","status":"Completed","storage":"/done/own/Orchard"},
			{"nzo_id":"h2","name":"Harbour","category":"tv","status":"Failed","storage":"/done/tv/Harbour"}]}}`,
		"get_config misc": `{"config":{"misc":{"complete_dir":"/done"}}}`,
		"get_config categories": `{"config":{"categories":[{"name":"*","dir":""},{"name":"Solarr-Music","dir":"own"},
			{"name":"tv","dir":"/elsewhere/tv"},{"name":"flat","dir":"flat*"},{"name":"none","dir":""}]}}`,
	}
}

func holdings(t *testing.T, answers byMode) (download.Holdings, error) {
	t.Helper()
	return sabnzbd.Downloader{Client: sabnzbd.NewClient(newTestClient(t, answers), "http://sabnzbd.local:8080", "key")}.Holdings(t.Context())
}

func TestDownloader_HoldingsListsEveryJobAndEachCategorysFolder(t *testing.T) {
	got, err := holdings(t, holdingsAnswers())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"solarr-music": "/done/own", "tv": "/elsewhere/tv"}
	if !maps.Equal(got.CategoryFolders, want) || got.DefaultFolder != "/done" {
		t.Errorf("folders %v, default %q", got.CategoryFolders, got.DefaultFolder)
	}
	var names, paths []string
	for _, item := range got.Downloads {
		names, paths = append(names, item.Name), append(paths, item.Path)
	}
	// A failed job's folder stays claimed too.
	if !slices.Equal(names, []string{"Lantern", "Orchard", "Harbour"}) || !slices.Equal(paths, []string{"", "/done/own/Orchard", "/done/tv/Harbour"}) {
		t.Errorf("names %v, paths %v", names, paths)
	}
}

func TestDownloader_HoldingsRefusesAPartialAnswer(t *testing.T) {
	for mode := range holdingsAnswers() {
		answers := holdingsAnswers()
		delete(answers, mode)
		if _, err := holdings(t, answers); err == nil {
			t.Errorf("no answer to %s: no error", mode)
		}
	}
	for mode, short := range map[string]string{
		"queue":   `{"queue":{"noofslots_total":2,"slots":[{"nzo_id":"q1"}]}}`,
		"history": `{"history":{"noofslots":2,"slots":[{"nzo_id":"h1"}]}}`,
	} {
		answers := holdingsAnswers()
		answers[mode] = short
		if _, err := holdings(t, answers); err == nil {
			t.Errorf("a %s cut short: no error", mode)
		}
	}
}
