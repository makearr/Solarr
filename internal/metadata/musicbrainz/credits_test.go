package musicbrainz

import (
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

type creditAnswer struct{ asked *string }

func (answer creditAnswer) RoundTrip(request *http.Request) (*http.Response, error) {
	*answer.asked = request.URL.RequestURI()
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{
		"relations":[{"type":"producer","artist":{"id":"p1","name":"Pia Rowe"}},{"type":"distributed","artist":{"id":"x","name":"Shop"}}],
		"media":[{"tracks":[{"recording":{"id":"rec1","first-release-date":"1987-03-01","relations":[
			{"type":"mix","artist":{"id":"m1","name":"Max Ode"}},
			{"type":"performance","work":{"relations":[
				{"type":"writer","artist":{"id":"w1","name":"Wim Ash","sort-name":"Ash, Wim"}},
				{"type":"composer","artist":{"id":"w1","name":"Wim Ash","sort-name":"Ash, Wim"}},
				{"type":"lyricist","artist":{"id":"l1","name":"Lou Fenn"}}]}}
		]}}]}]}`))}, nil
}

func TestReleaseCredits_ReadsReleaseRecordingAndWorkRelations(t *testing.T) {
	wall := clock.NewFakeAtEpoch()
	var asked string
	client := httpx.NewClient(wall, httpx.NewGuard(nil, nil, nil),
		httpx.NewLimiter(wall, httpx.Config{Defaults: httpx.Limits{}}, httpx.NoJitter),
		httpx.NewBreaker(wall, httpx.BreakerConfig{FailureThreshold: 100, Cooldown: time.Minute}),
		httpx.ClientConfig{Provider: "mb-test", UserAgent: "test", Transport: creditAnswer{&asked}})
	got, err := direct{client: client, baseURL: "http://mb.local/ws/2"}.ReleaseCredits(t.Context(), "abc")
	if err != nil {
		t.Fatal(err)
	}
	want := []Credit{
		{Role: RoleProducer, Name: "Pia Rowe", ArtistID: "p1"},
		{Recording: "rec1", Role: RoleMixer, Name: "Max Ode", ArtistID: "m1"},
		{Recording: "rec1", Role: RoleComposer, Name: "Wim Ash", ArtistID: "w1", SortName: "Ash, Wim"},
		{Recording: "rec1", Role: RoleLyricist, Name: "Lou Fenn", ArtistID: "l1"},
		{Recording: "rec1", Role: RoleOriginalDate, Name: "1987-03-01"},
	}
	if !reflect.DeepEqual(got.Credits, want) || len(got.Works) != 0 {
		t.Errorf("credits = %+v\nwant %+v", got, want)
	}
	if !strings.Contains(asked, "/release/abc?") || !strings.Contains(asked, "recording-level-rels") || !strings.Contains(asked, "work-level-rels") {
		t.Errorf("asked %q", asked)
	}
}

// movementAnswer is a release of two movements of one invented work, a single piece and a medley.
type movementAnswer struct{ asked *[]string }

func (answer movementAnswer) RoundTrip(request *http.Request) (*http.Response, error) {
	*answer.asked = append(*answer.asked, request.URL.Path)
	movement := func(recording, work, title, number string) string {
		return `{"recording":{"id":"` + recording + `","relations":[{"type":"performance","work":{"id":"` + work + `","title":"` + title + `","relations":[
			{"type":"composer","artist":{"id":"w1","name":"Wim Ash","sort-name":"Ash, Wim"}},
			{"type":"arrangement","direction":"forward","work":{"id":"other","title":"Elsewhere","relations":[{"type":"composer","artist":{"id":"z","name":"Not Them"}}]}},
			{"type":"parts","direction":"backward","ordering-key":` + number + `,"work":{"id":"suite","title":"Lantern Suite, op. 3"}}]}}]}}`
	}
	body := `{"media":[{"tracks":[` +
		movement("rec1", "part1", "Lantern Suite, op. 3: I. Dusk", "1") + `,` +
		movement("rec2", "part2", "Lantern Suite, op. 3: II. Lamps: a Round", "2") + `,` +
		`{"recording":{"id":"rec3","relations":[{"type":"performance","work":{"id":"song","title":"Salt Index"}}]}},` +
		`{"recording":{"id":"rec4","relations":[{"type":"performance","work":{"id":"a","title":"One"}},{"type":"performance","work":{"id":"b","title":"Two"}}]}}]}]}`
	if strings.HasSuffix(request.URL.Path, "/work/suite") {
		body = `{"relations":[{"type":"parts","direction":"forward","ordering-key":1},{"type":"parts","direction":"forward","ordering-key":2},
			{"type":"parts","direction":"forward","ordering-key":3},{"type":"parts","direction":"backward","ordering-key":9}]}`
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestReleaseCredits_SaysWhichMovementEachRecordingPerforms(t *testing.T) {
	wall := clock.NewFakeAtEpoch()
	var asked []string
	client := httpx.NewClient(wall, httpx.NewGuard(nil, nil, nil),
		httpx.NewLimiter(wall, httpx.Config{Defaults: httpx.Limits{}}, httpx.NoJitter),
		httpx.NewBreaker(wall, httpx.BreakerConfig{FailureThreshold: 100, Cooldown: time.Minute}),
		httpx.ClientConfig{Provider: "mb-test", UserAgent: "test", Transport: movementAnswer{&asked}})
	got, err := direct{client: client, baseURL: "http://mb.local/ws/2"}.ReleaseCredits(t.Context(), "abc")
	if err != nil {
		t.Fatal(err)
	}
	want := []RecordingWork{
		{Recording: "rec1", WorkID: "part1", Work: "Lantern Suite, op. 3", Movement: "Dusk", Number: 1, Total: 3},
		{Recording: "rec2", WorkID: "part2", Work: "Lantern Suite, op. 3", Movement: "Lamps: a Round", Number: 2, Total: 3},
		{Recording: "rec3", WorkID: "song", Work: "Salt Index"},
	}
	if !reflect.DeepEqual(got.Works, want) {
		t.Errorf("works = %+v\nwant %+v", got.Works, want)
	}
	// The parent is asked once, and only the performed work's people are credited.
	if !reflect.DeepEqual(asked, []string{"/ws/2/release/abc", "/ws/2/work/suite"}) {
		t.Errorf("asked %v", asked)
	}
	for _, credit := range got.Credits {
		if credit.Name == "Not Them" {
			t.Errorf("credited an arrangement's composer: %+v", got.Credits)
		}
	}
}
