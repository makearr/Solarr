package instancelink_test

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
	"github.com/makearr/Solarr/internal/platform/instancelink"
)

func newClient(t *testing.T, base string) *instancelink.Client {
	t.Helper()
	cl := clock.NewSystem()
	client, err := instancelink.New(instancelink.Config{
		BaseURL: base, Key: "mnx_secret", Clock: cl,
		Limiter: httpx.NewLimiter(cl, httpx.Config{Defaults: httpx.Limits{}}, httpx.NoJitter),
		Breaker: httpx.NewBreaker(cl, httpx.BreakerConfig{}),
	})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func hello(protocol int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/sub/api/v1/federation/hello" || r.Header.Get("X-Api-Key") != "mnx_secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "i", "name": "n", "version": "v", "protocol": protocol, "time": "2030-01-01T00:00:00Z", "accept_changes": true})
	}
}

// The key goes along, the address's sub-path is kept, and another wire version is told apart.
func TestHello(t *testing.T) {
	server := httptest.NewServer(hello(nodes.Protocol))
	defer server.Close()
	got, err := newClient(t, server.URL+"/sub/").Hello(t.Context())
	if err != nil || got.Id != "i" || got.Name != "n" || !got.AcceptChanges {
		t.Fatalf("hello = %+v %v", got, err)
	}

	newer := httptest.NewServer(hello(nodes.Protocol + 1))
	defer newer.Close()
	if _, err := newClient(t, newer.URL+"/sub").Hello(t.Context()); !errors.Is(err, instancelink.ErrIncompatible) {
		t.Errorf("another protocol = %v", err)
	}
	if _, err := newClient(t, server.URL).Hello(t.Context()); !errors.Is(err, instancelink.ErrRefused) {
		t.Errorf("a refused key = %v", err)
	}
}

// Only the configured host may be on a private address: a redirect to another one is not followed.
func TestHello_APrivateAddressOnlyForTheConfiguredHost(t *testing.T) {
	other := httptest.NewServer(hello(nodes.Protocol))
	defer other.Close()
	_, port, err := net.SplitHostPort(strings.TrimPrefix(other.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.RedirectHandler("http://localhost:"+port+"/sub/api/v1/federation/hello", http.StatusFound))
	defer server.Close()
	if _, err := newClient(t, server.URL+"/sub").Hello(t.Context()); !errors.Is(err, httpx.ErrBlockedAddress) {
		t.Errorf("a redirect to another private host = %v, want blocked", err)
	}
}

func TestNew_RefusesWhatIsNoAddress(t *testing.T) {
	for _, base := range []string{"", "host:5454", "ftp://host", "http://"} {
		if _, err := instancelink.New(instancelink.Config{BaseURL: base}); err == nil {
			t.Errorf("New(%q) accepted", base)
		}
	}
}
