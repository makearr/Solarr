package apiserver_test

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/api/auth"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/internal/platform/secrets"
	"github.com/makearr/Solarr/internal/service/federation"
)

// instance is one in-process Solarr with its pairing side, served over a real listener.
type instance struct {
	authFixture
	service *federation.Service
	handler http.Handler
	url     string
	// key lets another instance in, as its administrator hands it over.
	key secrets.Secret
}

func newInstance(t *testing.T, id string) instance {
	t.Helper()
	fixture := newAuthFixture(t, apiserver.AuthLocal)
	cipher, err := secrets.New([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	fixture.cache.EnableSecrets(cipher)
	wall := clock.NewSystem()
	if err := fixture.cache.EnsureIdentity(t.Context(), wall, id, nil); err != nil {
		t.Fatal(err)
	}
	limiter := httpx.NewLimiter(wall, httpx.Config{}, nil)
	breaker := httpx.NewBreaker(wall, httpx.BreakerConfig{FailureThreshold: math.MaxInt32})
	service := federation.New(federation.Config{
		Settings: fixture.cache, Clock: wall, Name: func() string { return id },
		Dial: func(dialing federation.Dialing) (federation.Remote, error) {
			return instancelink.New(instancelink.Config{
				BaseURL: dialing.BaseURL, Key: dialing.Key, Clock: wall, Limiter: limiter, Breaker: breaker,
				Transport: dialing.Transport, Timeout: dialing.Timeout, InstanceID: id,
			})
		},
		NewKey: auth.GenerateAPIKey,
	})
	server, err := apiserver.New(apiserver.Config{
		Bind: "127.0.0.1", BaseURL: "/", Checker: fakeChecker{}, TVProviders: fakeTVProviders{}, Events: fixture.bus,
		Clock: fixture.clock, Logger: slog.New(slog.DiscardHandler), Federation: service,
		Auth: apiserver.AuthConfig{
			Mode: apiserver.AuthLocal, Sessions: auth.NewSessions([]byte("0123456789abcdef0123456789abcdef"), fixture.clock, time.Hour),
			Transport: testTransport(t), Settings: fixture.cache, Clock: fixture.clock,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	listening := httptest.NewServer(server.Handler())
	t.Cleanup(listening.Close)
	key, hash, err := auth.GenerateAPIKey()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.cache.CreateAPIKey(t.Context(), wall, settings.NewAPIKey{
		UserID: fixture.admin.ID, Name: "for another instance", Hash: hash, Key: key, Purpose: settings.KeyFederation,
	}); err != nil {
		t.Fatal(err)
	}
	return instance{authFixture: fixture, service: service, handler: server.Handler(), url: listening.URL, key: key}
}

func (i instance) peer(t *testing.T) settings.Peer {
	t.Helper()
	peers := i.cache.Snapshot().Peers()
	if len(peers) != 1 {
		t.Fatalf("peers = %+v", peers)
	}
	return peers[0]
}

// One side adds, the other approves, and both are then active, online, and served.
func TestPairing(t *testing.T) {
	here, there := newInstance(t, "here"), newInstance(t, "there")
	if _, err := here.service.Add(t.Context(), there.url, there.key, here.url, here.admin.ID); err != nil {
		t.Fatal(err)
	}
	if here.peer(t).State != settings.PeerWaiting || there.peer(t).State != settings.PeerOffered {
		t.Fatalf("states %s / %s", here.peer(t).State, there.peer(t).State)
	}
	// Not approved yet: the key alone is served nothing but the hello.
	if _, found := there.service.PeerFor(there.peer(t).InboundKeyID, "here"); found {
		t.Error("an offered pairing is served")
	}
	if err := there.service.Approve(t.Context(), there.peer(t).ID); err != nil {
		t.Fatal(err)
	}
	if here.peer(t).State != settings.PeerActive || there.peer(t).State != settings.PeerActive {
		t.Fatalf("states %s / %s", here.peer(t).State, there.peer(t).State)
	}
	here.service.Presence(t.Context())
	there.service.Presence(t.Context())
	if !here.service.Online(here.peer(t).ID) || !there.service.Online(there.peer(t).ID) {
		t.Error("not online after a presence round")
	}
	if _, found := there.service.PeerFor(there.peer(t).InboundKeyID, "somebody-else"); found {
		t.Error("another instance id is served with the same key")
	}
	// Removing takes the key made for the pairing, and keeps the one a person made.
	before := here.peer(t).InboundKeyID
	if err := here.service.Remove(t.Context(), here.peer(t).ID); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := here.cache.InboundKey(t.Context(), before); err == nil {
		t.Error("the pairing's key outlived it")
	}
}

// Declining removes the request; adding oneself is refused.
func TestPairingRefusals(t *testing.T) {
	here, there := newInstance(t, "here"), newInstance(t, "there")
	if _, err := here.service.Add(t.Context(), here.url, here.key, "", here.admin.ID); !errors.Is(err, instancelink.ErrSelf) {
		t.Errorf("adding oneself = %v", err)
	}
	if _, err := here.service.Add(t.Context(), there.url, there.key, here.url, here.admin.ID); err != nil {
		t.Fatal(err)
	}
	if err := there.service.Remove(t.Context(), there.peer(t).ID); err != nil {
		t.Fatal(err)
	}
	if len(there.cache.Snapshot().Peers()) != 0 {
		t.Error("declined request stayed")
	}
	// Declining took the key that only this pairing used, so it lets nobody in any more.
	if _, err := here.service.Add(t.Context(), there.url, there.key, here.url, here.admin.ID); !errors.Is(err, instancelink.ErrRefused) {
		t.Errorf("adding with a declined key = %v", err)
	}
}

// One direction is enough (R6): the side that cannot be connected to adds, learns of the approval by asking, and then
// fetches the calls made to it.
func TestPairingOverOneDirection(t *testing.T) {
	hidden, reachable := newInstance(t, "hidden"), newInstance(t, "reachable")
	if _, err := hidden.service.Add(t.Context(), reachable.url, reachable.key, "", hidden.admin.ID); err != nil {
		t.Fatal(err)
	}
	if err := reachable.service.Approve(t.Context(), reachable.peer(t).ID); err != nil {
		t.Fatal(err)
	}
	if hidden.peer(t).State != settings.PeerWaiting {
		t.Fatalf("hidden is %s before asking again", hidden.peer(t).State)
	}
	hidden.service.Presence(t.Context())
	if hidden.peer(t).State != settings.PeerActive {
		t.Fatalf("hidden is %s", hidden.peer(t).State)
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		hidden.service.Run(ctx, hidden.handler)
	}()
	defer func() { stop(); <-done }()
	link := reachable.service.Link(reachable.peer(t).ID)
	for waited := 0; !link.Open(); waited++ {
		if waited > 500 {
			t.Fatal("the hidden side never polled")
		}
		time.Sleep(10 * time.Millisecond)
	}
	reachable.service.Presence(t.Context())
	status := reachable.service.Status(reachable.peer(t).ID)
	if !status.Online || !status.Reverse {
		t.Errorf("status = %+v", status)
	}
}
