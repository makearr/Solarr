package httpx_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

// roundTripper is the fake provider. ADR-17 requires the fakes to model failure,
// so this one returns statuses and transport errors on demand.
type roundTripper struct {
	responses []*http.Response
	errs      []error
	calls     int
	requests  []*http.Request
	// build, when set, answers every call instead of responses -- for a test
	// that needs the response body to see the real per-request context Do
	// constructs (request.Context()), not a canned *http.Response built
	// before that context exists.
	build func(*http.Request) *http.Response
}

func (r *roundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	index := min(r.calls, len(r.responses)-1)
	r.calls++
	r.requests = append(r.requests, request)

	if r.build != nil {
		return r.build(request), nil
	}
	if index < len(r.errs) && r.errs[index] != nil {
		return nil, r.errs[index]
	}
	if index < 0 || index >= len(r.responses) {
		return nil, errors.New("fake: no response configured")
	}
	return r.responses[index], nil
}

func respond(status int, headers map[string]string) *http.Response {
	response := &http.Response{
		StatusCode: status,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader("body")),
	}
	for key, value := range headers {
		response.Header.Set(key, value)
	}
	return response
}

func newTestClient(t *testing.T, transport http.RoundTripper) (*httpx.Client, *httpx.Limiter, *httpx.Breaker, *clock.Fake) {
	t.Helper()
	fake := clock.NewFakeAtEpoch()
	guard := httpx.NewGuard(fakeResolver{}, refusingDial, nil)
	limiter := httpx.NewLimiter(fake, httpx.Config{Defaults: httpx.Limits{}}, httpx.NoJitter)
	breaker := httpx.NewBreaker(fake, httpx.BreakerConfig{FailureThreshold: 2, Cooldown: time.Minute})

	client := httpx.NewClient(fake, guard, limiter, breaker, httpx.ClientConfig{
		Provider:  "indexer",
		UserAgent: httpx.UserAgent("1.2.3"),
		Transport: transport,
	})
	return client, limiter, breaker, fake
}

// Invariant 65: a proxied request's own destination is still validated, even
// though DialContext never sees it -- proven by the transport never firing.
func TestClient_ProxiedRequestStillChecksItsOwnDestination(t *testing.T) {
	fake := clock.NewFakeAtEpoch()
	guard := httpx.NewGuard(fakeResolver{"internal-service.invalid": {mustParseAddr(t, "192.168.1.50")}}, refusingDial, nil)
	limiter := httpx.NewLimiter(fake, httpx.Config{Defaults: httpx.Limits{}}, httpx.NoJitter)
	breaker := httpx.NewBreaker(fake, httpx.BreakerConfig{FailureThreshold: 2, Cooldown: time.Minute})
	transport := &roundTripper{responses: []*http.Response{respond(http.StatusOK, nil)}}

	proxyURL := mustParseURL(t, "socks5://10.0.0.5:1080")
	client := httpx.NewClient(fake, guard, limiter, breaker, httpx.ClientConfig{
		Provider: "indexer", Transport: transport,
		Proxy: func() httpx.ProxyPolicy { return httpx.ProxyPolicy{URL: proxyURL} },
	})

	_, err := client.Get(t.Context(), "https://internal-service.invalid/api")
	if !errors.Is(err, httpx.ErrBlockedAddress) {
		t.Fatalf("Get = %v, want ErrBlockedAddress", err)
	}
	if transport.calls != 0 {
		t.Errorf("the fake transport was called %d times, want 0 -- the destination check must run before the round trip", transport.calls)
	}
}

// With no proxy in force the dial classifies the address itself; a second lookup per request timed
// out against a flaky resolver and failed requests the dial would have allowed (2026-09-27).
func TestClient_AnUnproxiedRequestIsNotResolvedTwice(t *testing.T) {
	fake := clock.NewFakeAtEpoch()
	guard := httpx.NewGuard(fakeResolver{}, refusingDial, nil)
	limiter := httpx.NewLimiter(fake, httpx.Config{Defaults: httpx.Limits{}}, httpx.NoJitter)
	breaker := httpx.NewBreaker(fake, httpx.BreakerConfig{FailureThreshold: 2, Cooldown: time.Minute})
	transport := &roundTripper{responses: []*http.Response{respond(http.StatusOK, nil)}}

	client := httpx.NewClient(fake, guard, limiter, breaker, httpx.ClientConfig{
		Provider: "indexer", Transport: transport,
		Proxy: func() httpx.ProxyPolicy { return httpx.ProxyPolicy{} },
	})

	response, err := client.Get(t.Context(), "https://metadata.invalid/api")
	if err != nil {
		t.Fatalf("Get = %v, want the request sent unresolved for the dial to check", err)
	}
	_ = response.Body.Close()
	if transport.calls != 1 {
		t.Errorf("transport called %d times, want 1", transport.calls)
	}
}

func mustParseAddr(t *testing.T, raw string) netip.Addr {
	t.Helper()
	addr, err := netip.ParseAddr(raw)
	if err != nil {
		t.Fatalf("netip.ParseAddr(%q): %v", raw, err)
	}
	return addr
}

func TestClient_SendsTheIdentifyingUserAgent(t *testing.T) {
	transport := &roundTripper{responses: []*http.Response{respond(http.StatusOK, nil)}}
	client, _, _, _ := newTestClient(t, transport)

	response, err := client.Get(t.Context(), "https://indexer.invalid/api")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	_ = response.Body.Close()

	// MusicBrainz blocks generic agents, so this is functional (ADR-29).
	got := transport.requests[0].Header.Get("User-Agent")
	if want := "Solarr/1.2.3 ( https://github.com/makearr/Solarr )"; got != want {
		t.Errorf("User-Agent = %q, want %q", got, want)
	}
}

// A settings change must reach the next request without rebuilding the client.
func TestClient_LiveUserAgentIsReadOnEveryRequest(t *testing.T) {
	transport := &roundTripper{responses: []*http.Response{respond(http.StatusOK, nil), respond(http.StatusOK, nil)}}
	agent := "Lidarr/2.9.6.4552"
	fake := clock.NewFakeAtEpoch()
	client := httpx.NewClient(fake, httpx.NewGuard(fakeResolver{}, refusingDial, nil),
		httpx.NewLimiter(fake, httpx.Config{Defaults: httpx.Limits{}}, httpx.NoJitter),
		httpx.NewBreaker(fake, httpx.BreakerConfig{}), httpx.ClientConfig{
			Provider: "live-agent", UserAgent: "static", Transport: transport,
			LiveUserAgent: func() string { return agent },
		})

	var got []string
	for _, next := range []string{"Lidarr/2.9.6.4552", "Lidarr/3.0.0"} {
		agent = next
		response, err := client.Get(t.Context(), "https://metadata.invalid/ws/2/artist")
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		_ = response.Body.Close()
		got = append(got, transport.requests[len(transport.requests)-1].Header.Get("User-Agent"))
	}
	if want := []string{"Lidarr/2.9.6.4552", "Lidarr/3.0.0"}; !slices.Equal(got, want) {
		t.Errorf("User-Agents sent = %v, want %v", got, want)
	}
}

func TestClient_RejectsANonHTTPSchemeBeforeAnythingElse(t *testing.T) {
	transport := &roundTripper{responses: []*http.Response{respond(http.StatusOK, nil)}}
	client, _, _, _ := newTestClient(t, transport)

	if _, err := client.Get(t.Context(), "file:///etc/passwd"); !errors.Is(err, httpx.ErrBlockedScheme) {
		t.Fatalf("Get(file://) = %v, want ErrBlockedScheme", err)
	}
	if transport.calls != 0 {
		t.Errorf("the transport was reached %d times for a blocked scheme", transport.calls)
	}
}

func TestClient_TerminalStatusDoesNotOpenTheBreaker(t *testing.T) {
	transport := &roundTripper{responses: []*http.Response{respond(http.StatusNotFound, nil)}}
	client, _, breaker, _ := newTestClient(t, transport)

	for range 5 {
		_, err := client.Get(t.Context(), "https://indexer.invalid/missing")
		var status *httpx.StatusError
		if !errors.As(err, &status) {
			t.Fatalf("Get = %v, want a StatusError", err)
		}
		if status.Class != httpx.ClassTerminal {
			t.Errorf("Class = %q, want terminal", status.Class)
		}
		if status.Retryable() {
			t.Error("a 404 reported itself as retryable")
		}
	}

	// A 404 says our request was wrong, not that the indexer is unhealthy.
	if got := breaker.State("indexer").State; got != httpx.BreakerClosed {
		t.Errorf("breaker = %q after five 404s, want closed", got)
	}
}

func TestClient_RetryableStatusOpensTheBreaker(t *testing.T) {
	transport := &roundTripper{responses: []*http.Response{respond(http.StatusBadGateway, nil)}}
	client, _, breaker, fake := newTestClient(t, transport)

	for attempt := range 2 {
		if _, err := client.Get(t.Context(), "https://indexer.invalid/api"); err == nil {
			t.Fatalf("attempt %d on a 502 returned no error", attempt)
		}
		// A retryable failure also pauses the provider in the limiter, so the breaker's threshold is
		// only reached once that backoff has elapsed.
		fake.Advance(5 * time.Second)
	}

	if got := breaker.State("indexer").State; got != httpx.BreakerOpen {
		t.Fatalf("breaker = %q after two 502s with a threshold of 2, want open", got)
	}
	if _, err := client.Get(t.Context(), "https://indexer.invalid/api"); !errors.Is(err, httpx.ErrCircuitOpen) {
		t.Errorf("Get with the circuit open = %v, want ErrCircuitOpen", err)
	}
	if transport.calls != 2 {
		t.Errorf("the transport was called %d times; an open circuit must skip the provider entirely", transport.calls)
	}
}

// The breaker is consulted before the rate limiter, so a skipped provider costs nothing: no
// rate token is spent and no backoff is waited out (§11.3).
func TestClient_OpenCircuitReturnsWithoutWaitingOutTheBackoff(t *testing.T) {
	transport := &roundTripper{responses: []*http.Response{respond(http.StatusBadGateway, nil)}}
	client, limiter, _, fake := newTestClient(t, transport)

	for range 2 {
		_, _ = client.Get(t.Context(), "https://indexer.invalid/api")
		fake.Advance(5 * time.Second)
	}
	// Leave the limiter paused, so waiting on it would block indefinitely here.
	limiter.Observe("indexer", httpx.Outcome{Success: false, RetryAfter: time.Hour})

	done := make(chan error, 1)
	go func() {
		_, err := client.Get(t.Context(), "https://indexer.invalid/api")
		done <- err
	}()

	select {
	case err := <-done:
		if !errors.Is(err, httpx.ErrCircuitOpen) {
			t.Errorf("Get = %v, want ErrCircuitOpen", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Get blocked on the limiter despite an open circuit")
	}
}

func TestClient_RetryAfterReachesTheLimiter(t *testing.T) {
	transport := &roundTripper{responses: []*http.Response{
		respond(http.StatusTooManyRequests, map[string]string{"Retry-After": "120"}),
	}}
	client, limiter, _, fake := newTestClient(t, transport)

	_, err := client.Get(t.Context(), "https://indexer.invalid/api")
	var status *httpx.StatusError
	if !errors.As(err, &status) {
		t.Fatalf("Get = %v, want a StatusError", err)
	}
	if status.RetryAfter != 2*time.Minute {
		t.Errorf("StatusError.RetryAfter = %v, want 2m", status.RetryAfter)
	}
	if want := fake.Now().Add(2 * time.Minute); !limiter.State("indexer").PausedUntil.Equal(want) {
		t.Errorf("limiter PausedUntil = %v, want %v", limiter.State("indexer").PausedUntil, want)
	}
}

func TestClient_TransportErrorCountsAgainstTheProvider(t *testing.T) {
	transport := &roundTripper{
		responses: []*http.Response{nil},
		errs:      []error{errors.New("connection reset")},
	}
	client, _, breaker, fake := newTestClient(t, transport)

	for range 2 {
		if _, err := client.Get(t.Context(), "https://indexer.invalid/api"); err == nil {
			t.Fatal("Get returned no error on a transport failure")
		}
		fake.Advance(5 * time.Second) // past the limiter's backoff, inside the breaker's cooldown
	}
	if got := breaker.State("indexer").State; got != httpx.BreakerOpen {
		t.Errorf("breaker = %q after two transport errors, want open", got)
	}
}

// A cancelled shutdown must not look like a provider outage, or every circuit
// opens on the way down and the next start is degraded for no reason.
func TestClient_CancellationIsNotEvidenceAgainstTheProvider(t *testing.T) {
	transport := &roundTripper{responses: []*http.Response{respond(http.StatusOK, nil)}}
	fake := clock.NewFakeAtEpoch()
	guard := httpx.NewGuard(fakeResolver{}, refusingDial, nil)
	limiter := httpx.NewLimiter(fake, httpx.Config{
		Defaults: httpx.Limits{MinInterval: time.Hour},
	}, httpx.NoJitter)
	breaker := httpx.NewBreaker(fake, httpx.BreakerConfig{FailureThreshold: 1, Cooldown: time.Minute})
	client := httpx.NewClient(fake, guard, limiter, breaker, httpx.ClientConfig{
		Provider: "indexer", Transport: transport,
	})

	first, err := client.Get(t.Context(), "https://indexer.invalid/api")
	if err != nil {
		t.Fatalf("first Get: %v", err)
	}
	_ = first.Body.Close()

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := client.Get(ctx, "https://indexer.invalid/api")
		done <- err
	}()

	fake.BlockUntilWaiters(1)
	cancel()

	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Get = %v, want context.Canceled", err)
	}
	if got := breaker.State("indexer").State; got != httpx.BreakerClosed {
		t.Errorf("breaker = %q after a cancellation, want closed", got)
	}
}

// ctxAwareBody stands in for what net/http's own response body really does:
// a Read after its request's context is cancelled fails with that context's
// own error, exactly like a real connection's body reader watches for
// cancellation. respond()'s own strings.Reader body does not model this at
// all, which is why this bug (found live against a real MusicBrainz
// response, todo 4.17's Discover search) had nothing to catch it before.
type ctxAwareBody struct {
	ctx    context.Context
	data   string
	served bool
}

func (b *ctxAwareBody) Read(p []byte) (int, error) {
	if err := b.ctx.Err(); err != nil {
		return 0, err
	}
	if b.served {
		return 0, io.EOF
	}
	b.served = true
	return copy(p, b.data), nil
}

func (b *ctxAwareBody) Close() error { return nil }

// Do must not cancel its own request-scoped timeout until the caller is done
// with the response body -- a caller always reads the body *after* Do
// returns (getJSON's own shape: `response, err := client.Get(...)` then
// `io.ReadAll(response.Body)`), so cancelling on Do's own return raced that
// read against the cancellation signal. Mutation-tested: reverting the fix
// (restoring a bare `defer cancel()` right after the timeout is created)
// fails this test with "context canceled" -- exactly the live failure.
func TestClient_ResponseBodyStaysReadableAfterDoReturns(t *testing.T) {
	// The body is built once RoundTrip sees the real (per-request) context Do
	// constructs, not the caller's own outer one -- WithContext on the
	// request is what carries it, so the body has to be built inside build.
	transport := &roundTripper{build: func(request *http.Request) *http.Response {
		return &http.Response{
			StatusCode: http.StatusOK, Header: make(http.Header),
			Body: &ctxAwareBody{ctx: request.Context(), data: "released"},
		}
	}}
	client, _, _, _ := newTestClient(t, transport)

	response, err := client.Get(t.Context(), "https://indexer.invalid/api")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	defer func() { _ = response.Body.Close() }()

	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read response body after Do returned: %v, want no error", err)
	}
	if string(body) != "released" {
		t.Errorf("body = %q, want %q", body, "released")
	}
}

func TestClassifyStatus(t *testing.T) {
	cases := []struct {
		status int
		want   httpx.ResponseClass
	}{
		{200, httpx.ClassSuccess},
		{201, httpx.ClassSuccess},
		{204, httpx.ClassSuccess},
		{301, httpx.ClassTerminal},
		{400, httpx.ClassTerminal},
		{401, httpx.ClassTerminal},
		{403, httpx.ClassTerminal},
		{404, httpx.ClassTerminal},
		{408, httpx.ClassRetryable},
		{429, httpx.ClassRetryable},
		{500, httpx.ClassRetryable},
		{502, httpx.ClassRetryable},
		{503, httpx.ClassRetryable},
	}

	for _, testCase := range cases {
		if got := httpx.ClassifyStatus(testCase.status); got != testCase.want {
			t.Errorf("ClassifyStatus(%d) = %q, want %q", testCase.status, got, testCase.want)
		}
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, time.March, 1, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		header string
		want   time.Duration
	}{
		{"", 0},
		{"120", 2 * time.Minute},
		{"0", 0},
		{"-5", 0},
		{"nonsense", 0},
		{"Sun, 01 Mar 2026 12:05:00 GMT", 5 * time.Minute},
		{"Sun, 01 Mar 2026 11:00:00 GMT", 0}, // already past
	}

	for _, testCase := range cases {
		if got := httpx.ParseRetryAfter(testCase.header, now); got != testCase.want {
			t.Errorf("ParseRetryAfter(%q) = %v, want %v", testCase.header, got, testCase.want)
		}
	}
}

// closeCountingTransport counts the idle-connection closes http.Client passes on.
type closeCountingTransport struct {
	roundTripper
	closes int
}

func (c *closeCountingTransport) CloseIdleConnections() { c.closes++ }

// A proxy change reroutes the very next request: pooled connections from the old route are
// dropped, since HTTP/2 would otherwise keep reusing them (found live against a SOCKS5 proxy).
func TestClient_DropsPooledConnectionsWhenTheProxyChanges(t *testing.T) {
	fake := clock.NewFakeAtEpoch()
	guard := httpx.NewGuard(fakeResolver{}, refusingDial, nil)
	limiter := httpx.NewLimiter(fake, httpx.Config{Defaults: httpx.Limits{}}, httpx.NoJitter)
	breaker := httpx.NewBreaker(fake, httpx.BreakerConfig{FailureThreshold: 2, Cooldown: time.Minute})
	transport := &closeCountingTransport{roundTripper: roundTripper{build: func(*http.Request) *http.Response {
		return respond(http.StatusOK, nil)
	}}}
	policy := httpx.ProxyPolicy{}
	client := httpx.NewClient(fake, guard, limiter, breaker, httpx.ClientConfig{
		Provider: "metadata", Transport: transport, Proxy: func() httpx.ProxyPolicy { return policy },
	})
	get := func() {
		response, err := client.Get(t.Context(), "https://93.184.216.34/ws")
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		_ = response.Body.Close()
	}

	get()
	get()
	policy = httpx.ProxyPolicy{URL: mustParseURL(t, "socks5://10.0.0.5:1080")}
	get()
	get()
	policy = httpx.ProxyPolicy{}
	get()
	if transport.closes != 2 {
		t.Errorf("idle connections closed %d times, want 2: once per change, never on an unchanged policy", transport.closes)
	}
}

func TestClient_ARefusedKeyOpensTheBreakerOnlyWhereAskedTo(t *testing.T) {
	for _, c := range []struct {
		name  string
		opens bool
		want  httpx.BreakerState
	}{{"metadata provider", true, httpx.BreakerOpen}, {"the user's own service", false, httpx.BreakerClosed}} {
		transport := &roundTripper{responses: []*http.Response{respond(http.StatusUnauthorized, nil)}}
		fake := clock.NewFakeAtEpoch()
		breaker := httpx.NewBreaker(fake, httpx.BreakerConfig{FailureThreshold: 2})
		client := httpx.NewClient(fake, httpx.NewGuard(fakeResolver{}, refusingDial, nil),
			httpx.NewLimiter(fake, httpx.Config{Defaults: httpx.Limits{}}, httpx.NoJitter),
			breaker, httpx.ClientConfig{Provider: "omdb", Transport: transport, RejectedKeyOpens: c.opens})
		for range 3 {
			_, _ = client.Get(t.Context(), "https://omdb.invalid/?apikey=x")
		}
		if got := breaker.State("omdb"); got.State != c.want || got.KeyRejected != c.opens {
			t.Errorf("%s: breaker %+v, want state %q with key rejected %v", c.name, got, c.want, c.opens)
		}
	}
}

// bodyReader reads each request's body as a real connection does, so a retry that does not rewind sends nothing.
type bodyReader struct {
	roundTripper
	bodies []string
}

func (b *bodyReader) RoundTrip(request *http.Request) (*http.Response, error) {
	sent, _ := io.ReadAll(request.Body)
	b.bodies = append(b.bodies, string(sent))
	return b.roundTripper.RoundTrip(request)
}

func retryClient(t *testing.T, transport http.RoundTripper, config httpx.ClientConfig) (*httpx.Client, *httpx.Breaker) {
	t.Helper()
	// The real clock: the retry's pause would wait forever on a fake nobody advances.
	wall := clock.NewSystem()
	breaker := httpx.NewBreaker(wall, httpx.BreakerConfig{FailureThreshold: 2})
	config.Provider, config.Transport = "provider", transport
	return httpx.NewClient(wall, httpx.NewGuard(nil, nil, nil), httpx.NewLimiter(wall, httpx.Config{}, httpx.NoJitter), breaker, config), breaker
}

// A dropped connection is asked once more, the body with it, and is no failure of the provider's when that works.
func TestClient_RetriesADroppedConnectionWithItsBody(t *testing.T) {
	transport := &bodyReader{roundTripper: roundTripper{errs: []error{syscall.ECONNRESET, nil}, responses: []*http.Response{nil, respond(http.StatusOK, nil)}}}
	client, breaker := retryClient(t, transport, httpx.ClientConfig{RetryTransient: true})
	request, err := http.NewRequest(http.MethodPost, "https://example.com/graphql", strings.NewReader("query"))
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.Do(t.Context(), request)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	_ = response.Body.Close()
	if transport.calls != 2 || !slices.Equal(transport.bodies, []string{"query", "query"}) {
		t.Errorf("calls = %d, bodies %q", transport.calls, transport.bodies)
	}
	if failures := breaker.State("provider").ConsecutiveFailures; failures != 0 {
		t.Errorf("failures = %d, want none counted", failures)
	}
}

func TestClient_RetriesOnlyOnceAndOnlyWhenAsked(t *testing.T) {
	failing := func() *roundTripper {
		return &roundTripper{errs: []error{syscall.ECONNRESET, syscall.ECONNRESET, syscall.ECONNRESET}, responses: []*http.Response{nil, nil, nil}}
	}
	for retry, wantCalls := range map[bool]int{true: 2, false: 1} {
		transport := failing()
		client, _ := retryClient(t, transport, httpx.ClientConfig{RetryTransient: retry})
		request, _ := http.NewRequest(http.MethodGet, "https://example.com/", nil)
		if _, err := client.Do(t.Context(), request); err == nil {
			t.Fatalf("retry %v: want the failure to stand", retry)
		}
		if transport.calls != wantCalls {
			t.Errorf("retry %v: calls = %d, want %d", retry, transport.calls, wantCalls)
		}
	}
}

// A GraphQL server answers its own errors with 200; only counting them opens the breaker (FansDB, 2026-11-01).
func TestClient_AnAnswerThatFailedCountsTowardsTheBreakerAndStaysReadable(t *testing.T) {
	transport := &roundTripper{build: func(*http.Request) *http.Response { return respond(http.StatusOK, nil) }}
	client, breaker := retryClient(t, transport, httpx.ClientConfig{AnswerFailed: func(start []byte) bool { return string(start) == "body" }})
	for range 2 {
		request, _ := http.NewRequest(http.MethodGet, "https://example.com/", nil)
		response, err := client.Do(t.Context(), request)
		if err != nil {
			t.Fatalf("Do: %v", err)
		}
		body, _ := io.ReadAll(response.Body)
		_ = response.Body.Close()
		if string(body) != "body" {
			t.Errorf("body = %q, want it whole", body)
		}
	}
	if state := breaker.State("provider").State; state != httpx.BreakerOpen {
		t.Errorf("state = %s, want open", state)
	}
}

func TestClient_ACredentialHeaderDoesNotFollowARedirectToAnotherHost(t *testing.T) {
	for name, test := range map[string]struct {
		target     string
		wantHeader string
	}{
		"another host":        {"https://other.example/y", ""},
		"same host":           {"https://arr.example/y", "secret"},
		"same host, no https": {"http://arr.example/y", ""},
	} {
		t.Run(name, func(t *testing.T) {
			transport := &roundTripper{responses: []*http.Response{respond(http.StatusFound, map[string]string{"Location": test.target}), respond(http.StatusOK, nil)}}
			client, _, _, _ := newTestClient(t, transport)
			request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://arr.example/x?apikey=secret", nil)
			if err != nil {
				t.Fatal(err)
			}
			credentials := []string{"X-Api-Key", "X-Emby-Token", "ApiKey", "X-Mal-Client-Id", "X-Named-By-A-Spec"}
			for _, name := range credentials {
				request.Header.Set(name, "secret")
			}
			request.Header.Set("Accept", "application/json")

			response, err := client.Do(t.Context(), request)
			if err != nil {
				t.Fatalf("Do: %v", err)
			}
			_ = response.Body.Close()
			followed := transport.requests[len(transport.requests)-1].Header
			for _, name := range credentials {
				if got := followed.Get(name); got != test.wantHeader {
					t.Errorf("%s on the followed request = %q, want %q", name, got, test.wantHeader)
				}
			}
			if test.wantHeader == "" && followed.Get("Referer") != "" {
				t.Errorf("Referer = %q, want none: it carries the key in the query", followed.Get("Referer"))
			}
			if got := followed.Get("Accept"); got != "application/json" {
				t.Errorf("Accept = %q, want it kept", got)
			}
		})
	}
}

// A webhook receiver's redirect is never followed, to the same host or another (MaxRedirects 1 means no hop at all).
func TestClient_OneAllowedRedirectMeansNoRedirectIsFollowed(t *testing.T) {
	for _, target := range []string{"https://hook.example/y", "https://other.example/y"} {
		transport := &roundTripper{responses: []*http.Response{respond(http.StatusFound, map[string]string{"Location": target}), respond(http.StatusOK, nil)}}
		client, _ := retryClient(t, transport, httpx.ClientConfig{MaxRedirects: 1})
		request, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://hook.example/x", strings.NewReader("{}"))
		if response, err := client.Do(t.Context(), request); err == nil {
			_ = response.Body.Close()
			t.Fatalf("%s: want the redirect refused", target)
		}
		if len(transport.requests) != 1 {
			t.Errorf("%s: requests = %d, want 1", target, len(transport.requests))
		}
	}
}

func TestARefusalKeepsItsBodyOnlyWhenAskedTo(t *testing.T) {
	for _, keep := range []bool{true, false} {
		wall := clock.NewSystem()
		client := httpx.NewClient(wall, httpx.NewGuard(nil, nil, nil), httpx.NewLimiter(wall, httpx.Config{}, httpx.NoJitter), httpx.NewBreaker(wall, httpx.BreakerConfig{}),
			httpx.ClientConfig{Provider: "fake", KeepErrorBody: keep, Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusBadRequest, Body: io.NopCloser(strings.NewReader("why")), Header: http.Header{}, Request: r}, nil
			})})
		err := client.GetJSON(t.Context(), "https://api.invalid/x", 100, nil)
		var status *httpx.StatusError
		if !errors.As(err, &status) || (string(status.Body) == "why") != keep || strings.Contains(err.Error(), "why") {
			t.Errorf("keep=%v: err = %v, body = %q", keep, err, status.Body)
		}
	}
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(request *http.Request) (*http.Response, error) { return f(request) }

// An API that names a wrong key only in the body opens the breaker at that one answer.
func TestClient_ABodyThatRefusesTheKeyOpensTheBreakerAtOnce(t *testing.T) {
	transport := &roundTripper{responses: []*http.Response{respond(http.StatusBadRequest, nil)}}
	fake := clock.NewFakeAtEpoch()
	breaker := httpx.NewBreaker(fake, httpx.BreakerConfig{FailureThreshold: 100})
	client := httpx.NewClient(fake, httpx.NewGuard(fakeResolver{}, refusingDial, nil), httpx.NewLimiter(fake, httpx.Config{Defaults: httpx.Limits{}}, httpx.NoJitter),
		breaker, httpx.ClientConfig{Provider: "api", Transport: transport, KeepErrorBody: true, KeyRefused: func([]byte) bool { return true }})
	_, _ = client.Get(t.Context(), "https://api.invalid/")
	if got := breaker.State("api"); got.State != httpx.BreakerOpen || !got.KeyRejected {
		t.Errorf("breaker %+v, want open with the key refused", got)
	}
}
