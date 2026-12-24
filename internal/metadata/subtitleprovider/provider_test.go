package subtitleprovider

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/platform/httpx"
)

// plain sends requests straight to a test server, as the real client's guard would refuse a loopback address; a refusal is an error, as there.
type plain struct{}

func (p plain) Do(_ context.Context, request *http.Request) (*http.Response, error) {
	response, err := http.DefaultClient.Do(request)
	if err == nil && response.StatusCode != http.StatusOK {
		_ = response.Body.Close()
		return nil, &httpx.StatusError{Status: response.StatusCode}
	}
	return response, err
}

func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for name, content := range files {
		file, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestOpenSubtitles_SearchesWithTheHashAndDownloadsThroughTheLink(t *testing.T) {
	var searched map[string]string
	var downloaded map[string]any
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/files/77.srt" && r.Header.Get("Api-Key") != "key1" {
			http.Error(w, "no key", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/login":
			_, _ = io.WriteString(w, `{"token":"tok"}`)
		case "/subtitles":
			searched = map[string]string{}
			for key, values := range r.URL.Query() {
				searched[key] = values[0]
			}
			if r.Header.Get("Authorization") != "Bearer tok" {
				http.Error(w, "no token", http.StatusUnauthorized)
				return
			}
			_, _ = io.WriteString(w, `{"data":[
{"attributes":{"language":"en","download_count":12,"moviehash_match":true,"release":"Invented.Film.2010.1080p","files":[{"file_id":77,"file_name":"a.srt"}],"feature_details":{"title":"Invented Film","year":2010}}},
{"attributes":{"language":"de","hearing_impaired":true,"foreign_parts_only":true,"files":[{"file_id":78}]}},
{"attributes":{"language":"fr","files":[]}}]}`)
		case "/download":
			_ = json.NewDecoder(r.Body).Decode(&downloaded)
			_, _ = io.WriteString(w, `{"link":"`+server.URL+`/files/77.srt","file_name":"a.srt"}`)
		case "/files/77.srt":
			_, _ = io.WriteString(w, "1\n00:00:01,000 --> 00:00:02,000\nHi\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	provider, err := NewOpenSubtitles(plain{}, "key1:user:secret", "Solarr/test", time.Now)
	if err != nil {
		t.Fatal(err)
	}
	provider.base = server.URL

	found, err := provider.Search(t.Context(), Query{Hash: "8e245d9679d31e12", Title: "Invented Film", Year: 2010, IMDb: 12345, TMDb: 603, Languages: []string{"en", "de"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []Candidate{
		{Provider: "opensubtitles", ID: "77", Language: "en", HashMatch: true, Release: "Invented.Film.2010.1080p", Downloads: 12, FeatureTitle: "Invented Film", FeatureYear: 2010},
		{Provider: "opensubtitles", ID: "78", Language: "de", Forced: true, HearingImpaired: true},
	}
	if !reflect.DeepEqual(found, want) {
		t.Errorf("candidates = %+v, want %+v", found, want)
	}
	if searched["moviehash"] != "8e245d9679d31e12" || searched["languages"] != "en,de" || searched["imdb_id"] != "12345" || searched["tmdb_id"] != "603" || searched["query"] != "" || searched["type"] != "movie" {
		t.Errorf("search query = %v", searched)
	}
	got, err := provider.Download(t.Context(), found[0])
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "a.srt" || !strings.Contains(string(got.Data), "00:00:01,000") || downloaded["file_id"] != float64(77) {
		t.Errorf("download = %+v, request %v", got, downloaded)
	}
}

func TestOpenSubtitles_ARefusedKeyIsUnauthorizedAndNeedsAllThreeParts(t *testing.T) {
	if _, err := NewOpenSubtitles(plain{}, "only-a-key", "", time.Now); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("err = %v, want ErrUnauthorized", err)
	}
}

func TestSubdl_SearchesByImdbIDAndRefusesAForeignDownloadPath(t *testing.T) {
	var asked url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/subtitle/1-2.zip" {
			_, _ = w.Write(zipOf(t, map[string]string{"film.srt": "text"}))
			return
		}
		asked = r.URL.Query()
		_, _ = io.WriteString(w, `{"status":true,"subtitles":[{"release_name":"Invented.Film.2010","language":"EN","url":"/subtitle/1-2.zip","hi":true},{"release_name":"bad","language":"EN","url":"http://elsewhere/x.zip"}]}`)
	}))
	defer server.Close()
	provider, err := NewSubdl(plain{}, " k ", "")
	if err != nil {
		t.Fatal(err)
	}
	provider.search, provider.download = server.URL+"/api", server.URL
	found, err := provider.Search(t.Context(), Query{IMDb: 1234567, Languages: []string{"en"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []Candidate{{Provider: "subdl", ID: "/subtitle/1-2.zip", Language: "en", HearingImpaired: true, Release: "Invented.Film.2010"}}
	if !reflect.DeepEqual(found, want) {
		t.Errorf("candidates = %+v, want %+v", found, want)
	}
	if asked.Get("imdb_id") != "tt1234567" || asked.Get("api_key") != "k" || asked.Get("languages") != "EN" {
		t.Errorf("query = %v", asked)
	}
	got, err := provider.Download(t.Context(), found[0])
	if err != nil || got.Name != "film.srt" || string(got.Data) != "text" {
		t.Errorf("download = %+v, %v", got, err)
	}
	if _, err := provider.Download(t.Context(), Candidate{ID: "http://elsewhere/x.zip"}); err == nil {
		t.Error("a foreign path must be refused")
	}
}

// An episode is searched under its series' ids as the parent, with the season and episode numbers.
func TestOpenSubtitles_AnEpisodeUsesTheSeriesIDsAsParent(t *testing.T) {
	var searched url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" {
			_, _ = io.WriteString(w, `{"token":"tok"}`)
			return
		}
		searched = r.URL.Query()
		_, _ = io.WriteString(w, `{"data":[]}`)
	}))
	defer server.Close()
	provider, _ := NewOpenSubtitles(plain{}, "k:u:p", "", time.Now)
	provider.base = server.URL
	if _, err := provider.Search(t.Context(), Query{Title: "Invented Show", Year: 2011, IMDb: 777, TMDb: 88, Season: 2, Episode: 5, Languages: []string{"en"}}); err != nil {
		t.Fatal(err)
	}
	if searched.Get("parent_imdb_id") != "777" || searched.Get("parent_tmdb_id") != "88" || searched.Get("imdb_id") != "" || searched.Get("type") != "episode" ||
		searched.Get("season_number") != "2" || searched.Get("episode_number") != "5" || searched.Get("query") != "" || searched.Has("year") {
		t.Errorf("query = %v", searched)
	}
}

func TestOpenSubtitles_LogsInAgainOnceTheTokenIsOldOrRefused(t *testing.T) {
	logins, refuse := 0, false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/login":
			logins++
			_, _ = io.WriteString(w, `{"token":"tok"}`)
		case refuse:
			http.Error(w, "expired", http.StatusUnauthorized)
		default:
			_, _ = io.WriteString(w, `{"data":[]}`)
		}
	}))
	defer server.Close()
	at := time.Unix(1_700_000_000, 0)
	provider, err := NewOpenSubtitles(plain{}, "k:u:p", "", func() time.Time { return at })
	if err != nil {
		t.Fatal(err)
	}
	provider.base = server.URL
	search := func() error {
		_, err := provider.Search(t.Context(), Query{Title: "Invented Film", Languages: []string{"en"}})
		return err
	}
	if first, second := search(), search(); first != nil || second != nil || logins != 1 {
		t.Fatalf("two searches = %v, %v with %d logins, want one login", first, second, logins)
	}
	at = at.Add(tokenLife)
	if err := search(); err != nil || logins != 2 {
		t.Fatalf("a search with an old token = %v with %d logins, want a second login", err, logins)
	}
	refuse = true
	if err := search(); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("a refused search = %v, want ErrUnauthorized", err)
	}
	refuse = false
	if err := search(); err != nil || logins != 3 {
		t.Errorf("the search after a refusal = %v with %d logins, want a third login", err, logins)
	}
}

func TestSubdl_AnEpisodeSendsTmdbIDAndNumbers(t *testing.T) {
	var asked url.Values
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { asked = r.URL.Query() }))
	defer server.Close()
	provider, _ := NewSubdl(plain{}, "k", "")
	provider.search = server.URL
	_, _ = provider.Search(t.Context(), Query{TMDb: 88, Season: 2, Episode: 5, Languages: []string{"en"}})
	if asked.Get("tmdb_id") != "88" || asked.Get("type") != "tv" || asked.Get("season_number") != "2" || asked.Get("episode_number") != "5" || asked.Get("film_name") != "" {
		t.Errorf("query = %v", asked)
	}
}

func TestSubsource_FindsTheTitleByImdbThenListsAndDownloadsItsSubtitles(t *testing.T) {
	var titleAsked, listAsked url.Values
	var key string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key = r.Header.Get("X-API-Key")
		switch r.URL.Path {
		case "/movies/search":
			titleAsked = r.URL.Query()
			_, _ = io.WriteString(w, `{"success":true,"data":[{"title":"Other","releaseYear":1999,"movieId":5},{"title":"Invented Film","releaseYear":2010,"movieId":77}]}`)
		case "/subtitles":
			listAsked = r.URL.Query()
			_, _ = io.WriteString(w, `{"success":true,"data":[{"subtitleId":901,"language":"english","releaseInfo":"Invented.Film.2010","hearingImpaired":true},{"language":"english"}]}`)
		case "/subtitles/901/download":
			_, _ = w.Write(zipOf(t, map[string]string{"film.srt": "text"}))
		}
	}))
	defer server.Close()
	provider, err := NewSubsource(plain{}, " k ", "")
	if err != nil {
		t.Fatal(err)
	}
	provider.base = server.URL
	found, err := provider.Search(t.Context(), Query{IMDb: 1234567, Year: 2010, Languages: []string{"en", "xx"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []Candidate{{Provider: "subsource", ID: "901", Language: "en", HearingImpaired: true, Release: "Invented.Film.2010"}}
	if !reflect.DeepEqual(found, want) {
		t.Errorf("candidates = %+v, want %+v", found, want)
	}
	if titleAsked.Get("searchType") != "imdb" || titleAsked.Get("imdb") != "tt1234567" || listAsked.Get("movieId") != "77" || listAsked.Get("language") != "english" || key != "k" {
		t.Errorf("title query %v, list query %v, key %q", titleAsked, listAsked, key)
	}
	got, err := provider.Download(t.Context(), found[0])
	if err != nil || got.Name != "film.srt" {
		t.Errorf("download = %+v, %v", got, err)
	}
	if _, err := provider.Download(t.Context(), Candidate{ID: "../x"}); err == nil {
		t.Error("a path in the id must be refused")
	}
}

func TestSubsource_AnEpisodeSearchesByNameWithSeasonAndEpisode(t *testing.T) {
	var titleAsked, listAsked url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/movies/search" {
			titleAsked = r.URL.Query()
			_, _ = io.WriteString(w, `{"data":[{"movieId":"abc"}]}`)
			return
		}
		listAsked = r.URL.Query()
		_, _ = io.WriteString(w, `{"data":[]}`)
	}))
	defer server.Close()
	provider, _ := NewSubsource(plain{}, "k", "")
	provider.base = server.URL
	if _, err := provider.Search(t.Context(), Query{Title: "Invented Show", Season: 2, Episode: 5, Languages: []string{"en"}}); err != nil {
		t.Fatal(err)
	}
	if titleAsked.Get("searchType") != "text" || titleAsked.Get("q") != "invented show" || titleAsked.Get("season") != "2" ||
		listAsked.Get("movieId") != "abc" || listAsked.Get("seasonNumber") != "2" || listAsked.Get("episodeNumber") != "5" {
		t.Errorf("title query %v, list query %v", titleAsked, listAsked)
	}
}
