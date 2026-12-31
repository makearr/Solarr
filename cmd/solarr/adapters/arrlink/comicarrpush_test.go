package arrlink

import (
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/cmd/solarr/adapters/adaptertest"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/importing/arrmap"
)

type comicarrApp struct {
	answers map[string]string
	writes  []string
}

func (c *comicarrApp) RoundTrip(request *http.Request) (*http.Response, error) {
	header := make(http.Header)
	body := c.answers[request.URL.Path]
	switch {
	case request.URL.Path == "/api/auth/login":
		header.Set("Set-Cookie", "session=1")
		body = `{"success":true}`
	case request.Method != http.MethodGet:
		var sent []byte
		if request.Body != nil {
			sent, _ = io.ReadAll(request.Body)
		}
		c.writes = append(c.writes, strings.TrimSpace(request.URL.Path+" "+string(sent)))
		body = `{}`
	}
	return &http.Response{StatusCode: 200, Header: header, Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
}

// An issue met for the first time is only noted; later only what changed here is sent, and an issue that records what
// happened to it (downloaded) is never touched.
func TestPusherComics_SendsOnlyWhatChangedHereAndLeavesHistoryStates(t *testing.T) {
	opened := adaptertest.NewLibrary(t)
	ids, err := library.NewIdentity(opened).ResolveWorks(t.Context(), time.Unix(1_700_000_000, 0), []library.WorkLink{
		{Provider: "comicvine", ExternalID: "901", Confidence: 1, Work: library.WorkIdentity{MediaType: "comic", CanonicalTitle: "Lantern Wardens", SortTitle: "Lantern Wardens"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`INSERT INTO work_part (id, work_id, media_ref, sort_key, monitored) VALUES (1, 1, 'issue:1', '1', 1), (2, 1, 'issue:2', '2', 1)`,
	} {
		if _, err := opened.WriteDB().ExecContext(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	desired, links := library.NewDesired(opened), library.NewArrLinks(opened)
	if _, err := desired.EnsureAlbumItem(t.Context(), library.AlbumRequest{WorkID: ids[0], CategoryID: 1, ProfileID: 1, Monitored: true}); err != nil {
		t.Fatal(err)
	}
	if err := links.Link(t.Context(), 5, library.ArrLink{SourceKind: arrmap.LinkSeries, SourceID: "901", LocalKind: "work", LocalID: ids[0]}); err != nil {
		t.Fatal(err)
	}
	app := &comicarrApp{answers: map[string]string{
		"/api/config":     `{}`,
		"/api/series":     `[{"ComicID":"901","Status":"Paused"}]`,
		"/api/series/901": `{"issues":[{"id":"11","number":"1","status":"Skipped"},{"id":"12","number":"2","status":"Downloaded"}]}`,
	}}
	send := func() {
		t.Helper()
		stored, err := links.ForInstance(t.Context(), 5)
		if err != nil {
			t.Fatal(err)
		}
		byKind := map[string]map[string]library.ArrLink{arrmap.LinkSeries: {}, arrmap.LinkIssue: {}}
		for _, link := range stored {
			byKind[link.SourceKind][link.SourceID] = link
		}
		client := lidarrKeyed(app, "reader:secret")
		push := &pusher{sync: ArrSync{Desired: desired, Links: links}, instanceID: 5, client: client, links: byKind}
		if err := push.comics(t.Context()); err != nil {
			t.Fatal(err)
		}
	}

	send()
	if want := []string{"/api/series/901/resume"}; !reflect.DeepEqual(app.writes, want) {
		t.Fatalf("first send wrote %q, want %q", app.writes, want)
	}
	app.answers["/api/series"] = `[{"ComicID":"901","Status":"Active"}]`
	app.writes = nil
	send()
	if len(app.writes) != 0 {
		t.Fatalf("nothing changed here, yet wrote %q", app.writes)
	}
	if err := desired.SetPartsMonitored(t.Context(), ids[0], []int64{1, 2}, false); err != nil {
		t.Fatal(err)
	}
	if err := desired.SetPartsMonitored(t.Context(), ids[0], []int64{1}, true); err != nil {
		t.Fatal(err)
	}
	app.answers["/api/series/901"] = `{"issues":[{"id":"11","number":"1","status":"Skipped"},{"id":"12","number":"2","status":"Downloaded"}]}`
	app.writes = nil
	send()
	if len(app.writes) != 0 {
		t.Fatalf("issue 1 is as noted and issue 2 was downloaded, yet wrote %q", app.writes)
	}
	if err := desired.SetPartsMonitored(t.Context(), ids[0], []int64{2}, true); err != nil {
		t.Fatal(err)
	}
	send()
	if len(app.writes) != 0 {
		t.Fatalf("wanting a downloaded issue again wrote %q", app.writes)
	}
	if err := desired.SetPartsMonitored(t.Context(), ids[0], []int64{1}, false); err != nil {
		t.Fatal(err)
	}
	app.answers["/api/series/901"] = `{"issues":[{"id":"11","number":"1","status":"Wanted"}]}`
	app.writes = nil
	send()
	if want := []string{`/api/series/issues/11/status {"status":"Skipped"}`}; !reflect.DeepEqual(app.writes, want) {
		t.Errorf("after unmonitoring issue 1 wrote %q, want %q", app.writes, want)
	}
}
