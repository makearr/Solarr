package instancelink_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/instancelink"
)

// G18: a fetched call reaches the federation protocol and nothing else, however the path is spelled.
func TestLinked(t *testing.T) {
	for path, want := range map[string]bool{
		"/api/v1/federation/hello":                true,
		"/api/v1/federation/files/4?x=1":          true,
		"/api/v1/federation/link/poll":            false,
		"/api/v1/federation/link":                 false,
		"/api/v1/federation/../settings/auth":     false,
		"/api/v1/federation/%2e%2e/settings/auth": false,
		"/api/v1/federation//hello":               false,
		"/api/v1/settings/auth":                   false,
		"/api/v1/federationx":                     false,
		"/other/api/v1/federation/hello":          false,
	} {
		if got := instancelink.Linked(path); got != want {
			t.Errorf("Linked(%q) = %v, want %v", path, got, want)
		}
	}
}

// A call travels: queued by one side, fetched and run by the other, its answer streamed back with status and headers.
func TestReverseCarriesACall(t *testing.T) {
	link := instancelink.NewReverse(clock.NewSystem())
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "mnx_local" || r.Header.Get("Range") != "bytes=2-" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("X-Seen", r.URL.Path)
		w.WriteHeader(http.StatusPartialContent)
		_, _ = io.WriteString(w, strings.Repeat("a", 100000))
	})
	served := make(chan error, 1)
	go func() {
		calls, err := link.Poll(context.Background())
		if err != nil || len(calls) != 1 {
			served <- err
			return
		}
		served <- instancelink.Run(context.Background(), handler, http.Header{"X-Api-Key": {"mnx_local"}}, calls[0],
			func(status int, header http.Header, body io.Reader) error {
				return link.Answer(context.Background(), calls[0].ID, status, header, body)
			})
	}()
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://reverse.invalid/api/v1/federation/files/1", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Range", "bytes=2-")
	request.Header.Set("X-Api-Key", "mnx_theirs")
	response, err := link.RoundTrip(request)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if err != nil || response.StatusCode != http.StatusPartialContent || len(body) != 100000 || response.Header.Get("X-Seen") != "/api/v1/federation/files/1" {
		t.Fatalf("answer %d, %d bytes, %v, %v", response.StatusCode, len(body), response.Header, err)
	}
	if err := <-served; err != nil {
		t.Fatal(err)
	}
	if !link.Open() {
		t.Error("the link closed right after a poll")
	}
}

// A caller that gives up leaves nothing queued, and a late answer is turned down.
func TestReverseAbandonedCall(t *testing.T) {
	link := instancelink.NewReverse(clock.NewSystem())
	ctx, cancel := context.WithCancel(t.Context())
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://reverse.invalid/api/v1/federation/hello", nil)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, err := link.RoundTrip(request); err == nil {
		t.Fatal("no error")
	}
	if err := link.Answer(t.Context(), "1", 200, nil, strings.NewReader("")); !errors.Is(err, instancelink.ErrLinkGone) {
		t.Errorf("late answer = %v", err)
	}
}
