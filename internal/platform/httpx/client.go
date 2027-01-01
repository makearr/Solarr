package httpx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
)

// defaultTimeout bounds a single request. Indexer searches are the slow case and
// ADR-37's group deadline sits above this.
const defaultTimeout = 30 * time.Second

// defaultMaxRedirects is deliberately low. Every hop is re-validated, and a long
// redirect chain from a user-supplied URL is a probe, not a feature.
const defaultMaxRedirects = 5

// sourceURL is where the corresponding source lives (AGPL §13).
const sourceURL = "https://github.com/makearr/Solarr"

// UserAgent builds the identifying header. MusicBrainz blocks generic agents, so
// this is a functional requirement rather than politeness.
func UserAgent(version string) string {
	return fmt.Sprintf("Solarr/%s ( %s )", version, sourceURL)
}

// ClientConfig describes one provider's client.
type ClientConfig struct {
	// Provider is the rate-limit and breaker bucket key. Every subsystem talking
	// to the same provider must use the same value, or ADR-13 is defeated.
	Provider     string
	UserAgent    string
	Timeout      time.Duration
	MaxRedirects int
	// Transport is injected in tests. When nil the guard's dialer is used, which
	// is what makes the SSRF check unavoidable in production.
	Transport http.RoundTripper
	// Proxy is ADR-58's global egress proxy, read live on every request. Nil
	// means this client never proxies -- the common case for a test.
	Proxy LiveProxyPolicy
	// LiveUserAgent, when set, is read on every request and replaces UserAgent.
	LiveUserAgent func() string
	// RejectedKeyOpens makes a 401 or 403 count towards the breaker; off for a service the user runs, whose settings they
	// fix and test again straight away.
	RejectedKeyOpens bool
	// RetryTransient asks once more after a dropped connection or a timeout; only for clients whose every request is a read.
	RetryTransient bool
	// AnswerFailed reads the start of a 200 answer and says it is a failure all the same: a GraphQL server reports its
	// own errors that way, and the breaker has to count them.
	AnswerFailed func(start []byte) bool
	// KeepErrorBody hands the start of a refusal to the caller, for an API that says why only in the body.
	KeepErrorBody bool
	// KeyRefused reads a refusal's body for an API that turns a wrong key away with another status than 401 or 403; the
	// breaker opens at once. Needs KeepErrorBody.
	KeyRefused func(body []byte) bool
	// Meter, when set, is told each answer's timing.
	Meter Meter
	// Jar keeps the cookies a site sets, redirects included; nil keeps none.
	Jar http.CookieJar
}

// Client is the only way out of the process (Invariant 28). One per provider,
// sharing the limiter and breaker registries.
type Client struct {
	provider         string
	userAgent        string
	liveUserAgent    func() string
	rejectedKeyOpens bool
	retryTransient   bool
	answerFailed     func(start []byte) bool
	keepErrorBody    bool
	keyRefused       func(body []byte) bool
	timeout          time.Duration
	inner            *http.Client
	limiter          *Limiter
	breaker          *Breaker
	guard            *Guard
	clock            clock.Clock
	// proxy nil means this client never proxies (see checkProxiedDestination).
	proxy LiveProxyPolicy
	// routedBy is the proxy policy the pooled connections were opened under.
	routedBy atomic.Value
}

// NewClient builds a client for one provider.
func NewClient(c clock.Clock, guard *Guard, limiter *Limiter, breaker *Breaker, config ClientConfig) *Client {
	timeout := config.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	maxRedirects := config.MaxRedirects
	if maxRedirects <= 0 {
		maxRedirects = defaultMaxRedirects
	}

	transport := config.Transport
	if transport == nil {
		transport = NewTransport(guard, config.Proxy)
	}
	if config.Meter != nil {
		transport = meteredTransport{inner: transport, meter: config.Meter, provider: config.Provider, clock: c}
	}

	return &Client{
		provider:         config.Provider,
		userAgent:        config.UserAgent,
		liveUserAgent:    config.LiveUserAgent,
		rejectedKeyOpens: config.RejectedKeyOpens,
		retryTransient:   config.RetryTransient,
		answerFailed:     config.AnswerFailed,
		keepErrorBody:    config.KeepErrorBody,
		keyRefused:       config.KeyRefused,
		timeout:          timeout,
		limiter:          limiter,
		breaker:          breaker,
		guard:            guard,
		clock:            c,
		proxy:            config.Proxy,
		inner: &http.Client{
			Transport: transport,
			Jar:       config.Jar,
			CheckRedirect: func(request *http.Request, via []*http.Request) error {
				// An indexer answers a torrent download with a redirect to a magnet link: not a page to fetch.
				if request.URL.Scheme == "magnet" {
					return &MagnetRedirect{Link: request.URL.String()}
				}
				if len(via) >= maxRedirects {
					return fmt.Errorf("httpx: stopped after %d redirects", maxRedirects)
				}
				if err := guard.CheckURL(request.URL); err != nil {
					return err
				}
				if leavesOrigin(via[0].URL, request.URL) {
					keepPublicHeaders(request.Header)
				}
				return checkProxiedDestination(request.Context(), guard, config.Proxy, request)
			},
		},
	}
}

// NewTransport builds a transport that can only reach publicly routable
// addresses. proxy is nil for a transport that never proxies.
func NewTransport(guard *Guard, proxy LiveProxyPolicy) *http.Transport {
	transport := &http.Transport{
		DialContext:           guard.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   4,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
	if proxy != nil {
		transport.Proxy = ProxyFunc(proxy)
		transport.DialContext = ProxyDial(guard, proxy)
	}
	return transport
}

// CookieJar is the jar the client keeps a site's cookies in; nil when it keeps none.
func (c *Client) CookieJar() http.CookieJar { return c.inner.Jar }

// MagnetRedirect is a server answering with a redirect to a magnet link, which is the release itself rather than an
// error; the caller takes Link as what it asked to download.
type MagnetRedirect struct{ Link string }

func (e *MagnetRedirect) Error() string { return "httpx: redirected to a magnet link" }

// Do sends a request through the guard, the breaker and the rate limiter (§11.3).
func (c *Client) Do(ctx context.Context, request *http.Request) (*http.Response, error) {
	if err := c.guard.CheckURL(request.URL); err != nil {
		return nil, err
	}
	if err := c.checkProxiedDestination(ctx, request); err != nil {
		return nil, err
	}
	c.dropConnectionsOnProxyChange()
	if err := c.breaker.Allow(c.provider); err != nil {
		Heed(ctx, err)
		return nil, err
	}

	release, err := c.limiter.Acquire(ctx, c.provider)
	if err != nil {
		// The request never happened, so it is not evidence about the provider either way:
		// failure would let a cancelled shutdown open every circuit, success would close one still down.
		c.breaker.Abandon(c.provider)
		Heed(ctx, err)
		return nil, err
	}
	defer release()

	timedOut, cancel := context.WithTimeout(ctx, c.timeout)

	userAgent := c.userAgent
	if c.liveUserAgent != nil {
		userAgent = c.liveUserAgent()
	}
	if userAgent != "" && request.Header.Get("User-Agent") == "" {
		request.Header.Set("User-Agent", userAgent)
	}

	response, err := c.inner.Do(request.WithContext(timedOut))
	if c.retryTransient && err != nil && transient(err) && ctx.Err() == nil {
		cancel()
		var rewound bool
		if timedOut, cancel, rewound = c.rewindForRetry(ctx, request); rewound {
			response, err = c.inner.Do(request.WithContext(timedOut))
		}
	}
	var magnet *MagnetRedirect
	if errors.As(err, &magnet) {
		cancel()
		c.limiter.Observe(c.provider, Outcome{Success: true})
		c.breaker.Observe(c.provider, true)
		return nil, magnet
	}
	if err != nil {
		cancel()
		// The caller gave up (shutdown, a closed page): says nothing of the provider; the request's own timeout still counts.
		if ctx.Err() != nil {
			c.breaker.Abandon(c.provider)
		} else {
			c.limiter.Observe(c.provider, Outcome{Success: false})
			c.breaker.Observe(c.provider, false)
			unheard(ctx, c.provider, time.Time{})
		}
		redacted := RedactURL(request.URL)
		return nil, fmt.Errorf("httpx: %s %s: %w", request.Method, redacted,
			redactRequestError(err, redacted))
	}

	class := ClassifyStatus(response.StatusCode)
	retryAfter := ParseRetryAfter(response.Header.Get("Retry-After"), c.clock.Now())
	c.limiter.Observe(c.provider, Outcome{Success: class != ClassRetryable, RetryAfter: retryAfter})
	// A terminal status says our request was wrong, not that the provider is unhealthy, so it does not count towards the
	// breaker, except a refused key: asking again cannot succeed.
	if c.rejectedKeyOpens && (response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden) {
		c.breaker.ObserveRejected(c.provider)
	} else {
		c.breaker.Observe(c.provider, class != ClassRetryable && !c.failedAnswer(response))
	}

	if class == ClassSuccess {
		// cancel is deferred to the body's Close, not run here: cancelling on return raced the caller's read against net/http noticing the context, giving intermittent "context canceled" on slow or large responses (todo 4.17).
		response.Body = &cancelOnCloseBody{ReadCloser: response.Body, cancel: cancel}
		return response, nil
	}
	// The body of an error response is discarded unless asked for, and a failed read or close of it says nothing useful.
	var refusal []byte
	if c.keepErrorBody {
		refusal, _ = io.ReadAll(io.LimitReader(response.Body, errorBodyBytes))
	}
	cancel()
	_ = response.Body.Close()
	if c.keyRefused != nil && c.keyRefused(refusal) {
		c.breaker.Refuse(c.provider)
	}
	if class == ClassRetryable {
		var until time.Time
		if retryAfter > 0 {
			until = c.clock.Now().Add(retryAfter)
		}
		unheard(ctx, c.provider, until)
	}
	return nil, &StatusError{
		Body:       refusal,
		Provider:   c.provider,
		URL:        RedactURL(request.URL),
		Status:     response.StatusCode,
		Class:      class,
		RetryAfter: retryAfter,
		Header:     response.Header,
	}
}

// errorBodyBytes is how much of a refusal is kept: the reason is a short text at its start.
const errorBodyBytes = 4 << 10

// answerPeekBytes is how much of an answer AnswerFailed sees; a server's own error is short and comes first.
const answerPeekBytes = 64 << 10

// failedAnswer lets AnswerFailed read the start of a successful answer, which the caller still reads whole.
func (c *Client) failedAnswer(response *http.Response) bool {
	if c.answerFailed == nil || response.StatusCode < 200 || response.StatusCode >= 300 {
		return false
	}
	start, err := io.ReadAll(io.LimitReader(response.Body, answerPeekBytes))
	response.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(start), response.Body), response.Body}
	return err == nil && c.answerFailed(start)
}

// transientRetryPause is long enough for a reset connection to be replaced and short enough not to hold a scan worker.
const transientRetryPause = 500 * time.Millisecond

// rewindForRetry waits out the pause and prepares request to be sent again with a fresh timeout; false leaves the first
// failure standing, with cancel safe to call.
func (c *Client) rewindForRetry(ctx context.Context, request *http.Request) (context.Context, context.CancelFunc, bool) {
	if request.Body != nil && request.GetBody == nil {
		return ctx, func() {}, false
	}
	if err := c.clock.Sleep(ctx, transientRetryPause); err != nil {
		return ctx, func() {}, false
	}
	if request.GetBody != nil {
		body, err := request.GetBody()
		if err != nil {
			return ctx, func() {}, false
		}
		request.Body = body
	}
	timedOut, cancel := context.WithTimeout(ctx, c.timeout)
	return timedOut, cancel, true
}

// transient says a request failed on the way, not by the provider's answer: a dropped connection or a timeout.
func transient(err error) bool {
	var timeout interface{ Timeout() bool }
	return errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &timeout) && timeout.Timeout())
}

// cancelOnCloseBody ties a Do call's own request-scoped timeout to the
// response body's lifetime instead of Do's own stack frame -- see the
// comment where this is constructed.
type cancelOnCloseBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *cancelOnCloseBody) Close() error {
	defer b.cancel()
	return b.ReadCloser.Close()
}

// dropConnectionsOnProxyChange closes pooled connections once the proxy policy changes: HTTP/2
// pools by destination, not by route, so an open connection kept its old route until idle
// (found 2026-09-24 against a real SOCKS5 proxy).
func (c *Client) dropConnectionsOnProxyChange() {
	if c.proxy == nil {
		return
	}
	current := c.proxy()
	route := fmt.Sprint(current.URL, current.Bypass)
	if previous := c.routedBy.Swap(route); previous != nil && previous != route {
		c.inner.CloseIdleConnections()
	}
}

// checkProxiedDestination validates the destination directly when this
// client proxies at all, since a proxied dial never reaches it otherwise.
func (c *Client) checkProxiedDestination(ctx context.Context, request *http.Request) error {
	return checkProxiedDestination(ctx, c.guard, c.proxy, request)
}

func checkProxiedDestination(ctx context.Context, guard *Guard, proxy LiveProxyPolicy, request *http.Request) error {
	if proxy == nil {
		return nil
	}
	// A direct request's dial classifies the address it connects to; resolving here too cost a lookup per request.
	if current := proxy(); current.URL == nil || bypassed(request.URL.Hostname(), current.Bypass) {
		return nil
	}
	return guard.CheckDestination(ctx, request.URL.Hostname())
}

// Get is the common case.
func (c *Client) Get(ctx context.Context, url string) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("httpx: build request: %w", err)
	}
	return c.Do(ctx, request)
}

// publicHeaders are all a redirect to another host may carry. Every service names its key header differently, and the
// Referer net/http adds is the previous URL with the API key in its query.
var publicHeaders = map[string]bool{
	"User-Agent": true, "Accept": true, "Accept-Language": true, "Accept-Encoding": true, "Content-Type": true, "Range": true,
	"If-None-Match": true, "If-Modified-Since": true,
}

// leavesOrigin says a redirect goes to another host, or drops from https to plain http where anyone on the way can read it.
func leavesOrigin(from, to *url.URL) bool {
	return from.Host != to.Host || (from.Scheme == "https" && to.Scheme == "http")
}

func keepPublicHeaders(header http.Header) {
	for name := range header {
		if !publicHeaders[http.CanonicalHeaderKey(name)] {
			delete(header, name)
		}
	}
}

// ErrNotFound is a 404 GetJSON met: the provider knows nothing under what was asked.
var ErrNotFound = errors.New("httpx: not found")

// IsNotFound says err is the provider answering that it knows nothing under what was asked (404, 410), not an outage.
func IsNotFound(err error) bool {
	if errors.Is(err, ErrNotFound) {
		return true
	}
	var refused *StatusError
	return errors.As(err, &refused) && (refused.Status == http.StatusNotFound || refused.Status == http.StatusGone)
}

// IsOutage says err is the provider being unavailable (network, timeout, an open breaker, 5xx, 429), the only failure a caller
// may wait out; a terminal status (400, 401, 404, ...) means this request cannot be served and asking later changes nothing.
func IsOutage(err error) bool {
	var refused *StatusError
	if errors.As(err, &refused) {
		return refused.Class == ClassRetryable
	}
	return !IsNotFound(err)
}

// ProviderError words a failed request for one provider: a 404 or 410 becomes the provider's own notFound, any other err
// carries its name.
func ProviderError(provider string, err, notFound error) error {
	switch {
	case err == nil:
		return nil
	case IsNotFound(err):
		return notFound
	}
	return fmt.Errorf("%s: %w", provider, err)
}

// GetJSON fetches a URL and decodes its JSON body, read up to limit bytes; a 404 answers ErrNotFound.
func (c *Client) GetJSON(ctx context.Context, address string, limit int64, into any) error {
	response, err := c.Get(ctx, address)
	if err != nil {
		if IsNotFound(err) {
			return ErrNotFound
		}
		return err
	}
	defer func() { _ = response.Body.Close() }()
	shown := address
	if parsed, err := url.Parse(address); err == nil {
		shown = RedactURL(parsed)
	}
	body, err := ReadLimited(response.Body, limit)
	if err != nil {
		return fmt.Errorf("httpx: read %s: %w", shown, err)
	}
	if err := json.Unmarshal(body, into); err != nil {
		return fmt.Errorf("httpx: decode %s: %w", shown, err)
	}
	return nil
}

// Provider reports the bucket key this client shares with its siblings.
func (c *Client) Provider() string { return c.provider }
