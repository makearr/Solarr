package arrimport_test

import (
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/importing/arrimport"
)

// comicarrFake demands a session for reads and the guard header for writes, as Comicarr does.
type comicarrFake struct {
	responses map[string]string
	writes    []string
}

func (f *comicarrFake) RoundTrip(request *http.Request) (*http.Response, error) {
	answer := func(status int, body string, header http.Header) (*http.Response, error) {
		if header == nil {
			header = make(http.Header)
		}
		return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
	}
	if request.Method != http.MethodGet {
		if request.Header.Get("X-Requested-With") != "ComicarrFrontend" {
			return answer(403, `{}`, nil)
		}
		body := ""
		if request.Body != nil {
			raw, _ := io.ReadAll(request.Body)
			body = string(raw)
		}
		if request.URL.Path == "/api/auth/login" {
			if body != `{"password":"se:cret","username":"reader"}` {
				return answer(401, `{}`, nil)
			}
			return answer(200, `{"success":true}`, http.Header{"Set-Cookie": {"session=abc; Path=/"}})
		}
		f.writes = append(f.writes, request.Method+" "+request.URL.Path+" "+body)
		return answer(200, `{}`, nil)
	}
	if cookie, err := request.Cookie("session"); err != nil || cookie.Value != "abc" {
		return answer(401, `{}`, nil)
	}
	return answer(200, f.responses[request.URL.Path], nil)
}

func TestComicarrReadsSeriesAndWritesMonitoring(t *testing.T) {
	fake := &comicarrFake{responses: map[string]string{
		"/api/config": `{"version":"0.68.2","destination_dir":"/shelf/comics/","manga_destination_dir":"/shelf/manga"}`,
		"/api/series": `[{"ComicID":"901","ComicName":"Lantern Wardens","ComicYear":"2019","Status":"Active","ContentType":"comic","ComicLocation":"/shelf/comics/Lantern Wardens/Volume 01","Have":0},
			{"ComicID":"md-ab-1","ComicName":"Paper Fox","ComicYear":"","Status":"Paused","ContentType":"manga","ComicLocation":"/shelf/manga/Paper Fox","Have":"3"}]`,
	}}
	client := arrimport.NewLidarrClient(newTestClient(t, fake), "http://comicarr.local", "reader:se:cret").Comicarr()

	status, err := client.SystemStatus(t.Context())
	if err != nil || status.Version != "0.68.2" {
		t.Fatalf("status = %+v, %v", status, err)
	}
	got, err := client.Series(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := []arrimport.ComicSeries{
		{ID: "901", Title: "Lantern Wardens", Year: 2019, ComicVine: "901", Monitored: true, Folder: "/shelf/comics/Lantern Wardens/Volume 01", RootFolder: "/shelf/comics"},
		{ID: "md-ab-1", Title: "Paper Fox", MangaDex: "ab-1", Manga: true, HasFiles: true, Folder: "/shelf/manga/Paper Fox", RootFolder: "/shelf/manga"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("series = %+v\nwant %+v", got, want)
	}
	if err := client.SetSeriesMonitored(t.Context(), "901", false); err != nil {
		t.Fatal(err)
	}
	if err := client.SetIssueMonitored(t.Context(), "77", true); err != nil {
		t.Fatal(err)
	}
	wantWrites := []string{"PUT /api/series/901/pause ", `PUT /api/series/issues/77/status {"status":"Wanted"}`}
	if !reflect.DeepEqual(fake.writes, wantWrites) {
		t.Errorf("writes = %q, want %q", fake.writes, wantWrites)
	}
}
