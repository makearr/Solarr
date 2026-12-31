package arrimport_test

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/importing/arrimport"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

// albumShelf answers albums by id and refuses a whole batch naming one it lost, as the *Arrs do.
type albumShelf struct {
	lost  string
	asked []string
}

func (s *albumShelf) RoundTrip(request *http.Request) (*http.Response, error) {
	status := 200
	var body string
	ids := request.URL.Query()["albumIds"]
	switch {
	case len(ids) > 0:
		s.asked = append(s.asked, "batch")
		var rows []string
		for _, id := range ids {
			if id == s.lost {
				status = 500
			}
			rows = append(rows, `{"id":`+id+`}`)
		}
		body = "[" + strings.Join(rows, ",") + "]"
	default:
		id := request.URL.Path[strings.LastIndex(request.URL.Path, "/")+1:]
		s.asked = append(s.asked, id)
		body = `{"id":` + id + `}`
		if id == s.lost {
			status = 404
		}
	}
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestAlbumsByID_ReadsOnlyWhatIsNamedAndSkipsWhatIsGone(t *testing.T) {
	many := make([]int64, 150)
	for at := range many {
		many[at] = int64(at + 1)
	}
	for name, one := range map[string]struct {
		ids   []int64
		lost  string
		found int
		asked int
	}{
		"nothing named":    {nil, "", 0, 0},
		"two batches":      {many, "", 150, 2},
		"one of them gone": {[]int64{1, 2, 3}, "2", 2, 4},
	} {
		shelf := &albumShelf{lost: one.lost}
		// The system clock: the limiter backs off after the refusal, which a clock nothing advances never ends.
		system := clock.NewSystem()
		limiter := httpx.NewLimiter(system, httpx.Config{Defaults: httpx.Limits{}}, httpx.NoJitter)
		breaker := httpx.NewBreaker(system, httpx.BreakerConfig{FailureThreshold: 100, Cooldown: time.Minute})
		client := arrimport.NewLidarrClient(httpx.NewClient(system, httpx.NewGuard(nil, nil, nil), limiter, breaker, httpx.ClientConfig{
			Provider: "lidarr-test", UserAgent: "test", Transport: shelf,
		}), "http://lidarr.local", "key")
		albums, err := client.AlbumsByID(t.Context(), one.ids)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		// A refused request may be tried again by the transport; only what was asked matters.
		if len(albums) != one.found || len(slices.Compact(shelf.asked)) > one.asked {
			t.Errorf("%s: %d albums, asked %v", name, len(albums), shelf.asked)
		}
		if one.lost != "" && slices.ContainsFunc(albums, func(album arrimport.LidarrAlbum) bool { return album.ID == 2 }) {
			t.Errorf("%s: the lost album came back", name)
		}
	}
}
