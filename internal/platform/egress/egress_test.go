package egress

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

// echo answers every request with one address and counts the requests.
type echo struct{ asked *int }

func (e echo) RoundTrip(*http.Request) (*http.Response, error) {
	*e.asked++
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("203.0.113.7\n")), Header: http.Header{}}, nil
}

// A check that is not enabled stays silent until the status bar asks, then asks at most once per interval.
func TestDemandChecksADisabledProberOncePerInterval(t *testing.T) {
	fake := clock.NewFakeAtEpoch()
	asked := 0
	client := httpx.NewClient(fake, httpx.NewGuard(nil, nil, nil),
		httpx.NewLimiter(fake, httpx.Config{Defaults: httpx.Limits{}}, httpx.NoJitter),
		httpx.NewBreaker(fake, httpx.BreakerConfig{FailureThreshold: 100, Cooldown: time.Minute}),
		httpx.ClientConfig{Provider: "egress-test", UserAgent: "test", Transport: echo{asked: &asked}})
	prober := New(Config{Endpoint: "https://echo.test", Interval: time.Hour, Client: client, Clock: fake})

	prober.Run(context.Background())
	if asked != 0 {
		t.Fatalf("Run on a disabled prober asked %d times, want 0", asked)
	}

	first := prober.Demand(t.Context())
	want := Status{Enabled: true, PublicIP: "203.0.113.7", Source: "https://echo.test", CheckedAt: fake.Now()}
	if first != want || asked != 1 {
		t.Fatalf("first Demand = %+v after %d asks, want %+v after 1", first, asked, want)
	}

	fake.Advance(59 * time.Minute)
	if again := prober.Demand(t.Context()); again != want || asked != 1 {
		t.Fatalf("Demand within the interval = %+v after %d asks, want the cached %+v after 1", again, asked, want)
	}

	fake.Advance(time.Minute)
	want.CheckedAt = fake.Now()
	if later := prober.Demand(t.Context()); later != want || asked != 2 {
		t.Fatalf("Demand after the interval = %+v after %d asks, want %+v after 2", later, asked, want)
	}
}

type failing struct{ asked *int }

func (f failing) RoundTrip(*http.Request) (*http.Response, error) {
	*f.asked++
	return nil, io.ErrUnexpectedEOF
}

func TestDemandAsksAgainSoonAfterAFailureAndKeepsNothingOfACancelledCheck(t *testing.T) {
	fake := clock.NewFakeAtEpoch()
	asked := 0
	client := httpx.NewClient(fake, httpx.NewGuard(nil, nil, nil),
		httpx.NewLimiter(fake, httpx.Config{Defaults: httpx.Limits{}}, httpx.NoJitter),
		httpx.NewBreaker(fake, httpx.BreakerConfig{FailureThreshold: 100, Cooldown: time.Minute}),
		httpx.ClientConfig{Provider: "egress-test", UserAgent: "test", Transport: failing{asked: &asked}})
	prober := New(Config{Endpoint: "https://echo.test", Interval: time.Hour, Client: client, Clock: fake})

	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if got := prober.Demand(cancelled); got != (Status{}) {
		t.Errorf("a cancelled check left %+v, want nothing", got)
	}
	asked = 0
	if got := prober.Demand(t.Context()); got.Err == "" || asked != 1 {
		t.Fatalf("Demand = %+v after %d asks, want a failure after 1", got, asked)
	}
	fake.Advance(4 * time.Minute)
	if prober.Demand(t.Context()); asked != 1 {
		t.Errorf("asked %d times within the retry pause, want 1", asked)
	}
	fake.Advance(time.Minute)
	if prober.Demand(t.Context()); asked != 2 {
		t.Errorf("asked %d times after the retry pause, want 2", asked)
	}
}
