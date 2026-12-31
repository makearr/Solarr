package app

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/internal/platform/secrets"
	"github.com/makearr/Solarr/internal/service/federation"
)

// A file the other instance cannot send is told apart, so that the page can say it in words.
func TestPeerProblem(t *testing.T) {
	wall := clock.NewSystem()
	for status, want := range map[int]library.PeerProblem{http.StatusNotFound: library.PeerFileGone, http.StatusForbidden: library.PeerNotShared} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
		client, err := instancelink.New(instancelink.Config{
			BaseURL: server.URL, Key: secrets.Secret("key"), Clock: wall, Limiter: httpx.NewLimiter(wall, httpx.Config{}, nil),
			Breaker: httpx.NewBreaker(wall, httpx.BreakerConfig{FailureThreshold: 1 << 30}),
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = client.File(t.Context(), 1, 0)
		server.Close()
		if got := peerProblem(fmt.Errorf("fetch: %w", err)); got != want {
			t.Errorf("status %d: %q (%v), want %q", status, got, err, want)
		}
	}
	for err, want := range map[error]library.PeerProblem{
		federation.ErrOffline: library.PeerAway, federation.ErrDamaged: library.PeerFileDamaged, errors.New("disk full"): "",
	} {
		if got := peerProblem(err); got != want {
			t.Errorf("%v: %q, want %q", err, got, want)
		}
	}
}
