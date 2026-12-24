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
				{"type":"writer","artist":{"id":"w1","name":"Wim Ash"}},
				{"type":"composer","artist":{"id":"w1","name":"Wim Ash"}},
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
		{Recording: "rec1", Role: RoleComposer, Name: "Wim Ash", ArtistID: "w1"},
		{Recording: "rec1", Role: RoleLyricist, Name: "Lou Fenn", ArtistID: "l1"},
		{Recording: "rec1", Role: RoleOriginalDate, Name: "1987-03-01"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("credits = %+v\nwant %+v", got, want)
	}
	if !strings.Contains(asked, "/release/abc?") || !strings.Contains(asked, "recording-level-rels") || !strings.Contains(asked, "work-level-rels") {
		t.Errorf("asked %q", asked)
	}
}
