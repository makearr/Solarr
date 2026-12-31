package metacache

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

// Requester is the one method of httpx.Client a read-through cache wraps.
type Requester interface {
	Do(ctx context.Context, request *http.Request) (*http.Response, error)
}

const (
	// DefaultFresh is how long a provider's answer is served without asking again.
	DefaultFresh = 7 * 24 * time.Hour
	// maxCachedBytes bounds one cached body; a larger answer is passed through uncached.
	maxCachedBytes = 32 << 20
	// refreshRetryAfter keeps a failing provider from being asked again on every view of a stale answer.
	refreshRetryAfter = 5 * time.Minute
	// refreshWorkers bounds the background refreshes in flight.
	refreshWorkers = 4
	// NotFoundFresh is how long a 404 is served without asking again: shorter than a real answer, as a title appears at a provider later.
	NotFoundFresh  = 12 * time.Hour
	refreshTimeout = 2 * time.Minute
)

// ReadThroughConfig is what NewReadThrough needs.
type ReadThroughConfig struct {
	Next  Requester
	Cache Cache
	Clock clock.Clock
	// Provider names the cache namespace; one per provider so a key never crosses providers.
	Provider string
	// Fresh is how long an answer is served as it is; zero is DefaultFresh.
	Fresh time.Duration
	// IgnoredParams are query parameters left out of the key, credentials above all.
	IgnoredParams []string
	// CachePosts keeps POST answers too, keyed by body: for a query API (GraphQL) whose POSTs only read.
	CachePosts bool
	// Refused spots a 200 whose body is the provider's refusal, which is passed on and never kept.
	Refused func(body []byte) bool
	// Bypass names the requests asked live every time (a connection test).
	Bypass func(request *http.Request) bool
}

// ReadThrough answers a provider's GETs from cache/metadata.db: a fresh answer at once, a stale one at once with a background refresh, and the last good one when the provider fails.
type ReadThrough struct {
	next     Requester
	cache    Cache
	clock    clock.Clock
	provider string
	fresh    time.Duration
	ignored  map[string]bool
	bypass   func(request *http.Request) bool
	refused  func(body []byte) bool
	posts    bool

	mu        sync.Mutex
	refreshes map[string]time.Time
	workers   chan struct{}
	pending   sync.WaitGroup
}

// NewReadThrough builds the cache in front of config.Next.
func NewReadThrough(config ReadThroughConfig) *ReadThrough {
	fresh := config.Fresh
	if fresh <= 0 {
		fresh = DefaultFresh
	}
	ignored := map[string]bool{}
	for _, name := range config.IgnoredParams {
		ignored[name] = true
	}
	return &ReadThrough{
		next: config.Next, cache: config.Cache, clock: config.Clock, provider: config.Provider, fresh: fresh,
		ignored: ignored, bypass: config.Bypass, refused: config.Refused, posts: config.CachePosts, refreshes: map[string]time.Time{}, workers: make(chan struct{}, refreshWorkers),
	}
}

type liveKey struct{}

// Live marks ctx so a read asks the provider and keeps the answer: what a person's explicit refresh wants.
func Live(ctx context.Context) context.Context { return context.WithValue(ctx, liveKey{}, true) }

// Get is Do for a GET of address, the shape the Wikidata client reads in.
func (r *ReadThrough) Get(ctx context.Context, address string) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, fmt.Errorf("metacache: build request: %w", err)
	}
	return r.Do(ctx, request)
}

// Do answers a GET from the cache where it can; any other request goes straight through.
func (r *ReadThrough) Do(ctx context.Context, request *http.Request) (*http.Response, error) {
	if !r.cacheable(request) {
		return r.next.Do(ctx, request)
	}
	kind, id := "http:"+r.provider, r.keyOf(request)
	live, _ := ctx.Value(liveKey{}).(bool)
	entry, err := r.cache.Get(ctx, kind, id)
	kept := err == nil
	// An expired "nothing" is asked again before answering: serving it once more would hide what the provider has now.
	if kept && !live && !r.expiredNothing(entry) {
		if r.clock.Since(entry.FetchedAt) > r.fresh {
			r.refreshInBackground(ctx, request, kind, id)
		}
		return answerOf(entry.Body), nil
	}
	if !kept && !live {
		if gone, err := r.cache.Get(ctx, notFoundKind(kind), id); err == nil && r.clock.Since(gone.FetchedAt) <= NotFoundFresh {
			return nil, r.goneError(request)
		}
	}
	// A person's explicit refresh asks the provider itself.
	if !live {
		borrowed, found, done := r.cache.Borrow(ctx, kind, id, r.fresh)
		defer done()
		if found && !r.expiredNothing(borrowed) {
			return answerOf(borrowed.Body), nil
		}
	}
	answered, err := r.fetch(ctx, request, kind, id)
	if kept && err != nil {
		return answerOf(entry.Body), nil //nolint:nilerr // the last good answer outlives a failing provider
	}
	return answered, err
}

func (r *ReadThrough) expiredNothing(entry Entry) bool {
	return Nothing(entry.Body) && r.clock.Since(entry.FetchedAt) > Lifetime(entry.Body, r.fresh)
}

// fetch asks the provider and keeps its answer (a GET's 404 apart, shorter-lived); a cache write that fails never fails the read.
func (r *ReadThrough) fetch(ctx context.Context, request *http.Request, kind, id string) (*http.Response, error) {
	response, err := r.next.Do(ctx, request)
	if err != nil {
		var refused *httpx.StatusError
		if request.Method == http.MethodGet && errors.As(err, &refused) && refused.Status == http.StatusNotFound {
			r.keep(ctx, notFoundKind(kind), id, Entry{Source: r.provider, FetchedAt: r.clock.Now()})
		}
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxCachedBytes+1))
	if err != nil {
		return nil, fmt.Errorf("metacache: read %s: %w", request.URL.Path, err)
	}
	// An empty 200 is a provider failing quietly, never an answer worth a week.
	if response.StatusCode == http.StatusOK && len(body) > 0 && len(body) <= maxCachedBytes && !r.refusedInBody(request, body) {
		r.keep(ctx, kind, id, Entry{Source: r.provider, Body: string(body), FetchedAt: r.clock.Now()})
	}
	response.Body = io.NopCloser(bytes.NewReader(body))
	return response, nil
}

// keep stores an answer; for a person waiting at a screen the write runs behind the answer, so a scan's queue of bulk writes never holds the page.
func (r *ReadThrough) keep(ctx context.Context, kind, id string, entry Entry) {
	if httpx.PriorityFrom(ctx) > httpx.PriorityFresh {
		_ = r.cache.Set(ctx, kind, id, entry)
		return
	}
	detached := context.WithoutCancel(ctx)
	r.pending.Add(1)
	go func() {
		defer r.pending.Done()
		_ = r.cache.Set(detached, kind, id, entry)
	}()
}

// notFoundKind keeps a provider's 404s apart from its answers so a later 200 never has to overwrite or outrank one.
func notFoundKind(kind string) string { return "404:" + kind }

// goneError answers a kept 404 the way the httpx client answered it.
func (r *ReadThrough) goneError(request *http.Request) error {
	return &httpx.StatusError{
		Provider: r.provider, URL: httpx.RedactURL(request.URL), Status: http.StatusNotFound, Class: httpx.ClassifyStatus(http.StatusNotFound),
	}
}

func (r *ReadThrough) refreshInBackground(ctx context.Context, request *http.Request, kind, id string) {
	r.mu.Lock()
	if last, tried := r.refreshes[kind+id]; tried && r.clock.Since(last) < refreshRetryAfter {
		r.mu.Unlock()
		return
	}
	select {
	case r.workers <- struct{}{}:
	default:
		r.mu.Unlock()
		return
	}
	r.refreshes[kind+id] = r.clock.Now()
	r.pending.Add(1)
	r.mu.Unlock()

	// Detached from the page that noticed, and last in the provider's queue.
	background, cancel := context.WithTimeout(httpx.WithPriority(context.WithoutCancel(ctx), httpx.PriorityBackground), refreshTimeout)
	cloned := request.Clone(background)
	go func() {
		defer r.pending.Done()
		defer cancel()
		defer func() { <-r.workers }()
		_, found, done := r.cache.Borrow(background, kind, id, r.fresh)
		defer done()
		var err error
		if !found {
			var answered *http.Response
			if answered, err = r.fetch(background, cloned, kind, id); err == nil {
				_ = answered.Body.Close()
			}
		}
		if err == nil {
			r.mu.Lock()
			delete(r.refreshes, kind+id)
			r.mu.Unlock()
		}
	}()
}

// Idle waits for the background refreshes started so far.
func (r *ReadThrough) Idle() { r.pending.Wait() }

func (r *ReadThrough) cacheable(request *http.Request) bool {
	if r.bypass != nil && r.bypass(request) {
		return false
	}
	return request.Method == http.MethodGet || (r.posts && request.Method == http.MethodPost && request.GetBody != nil)
}

// keyOf is host and path, then a digest of the query without credentials (and of a POST's body), so a long query stays a short key.
func (r *ReadThrough) keyOf(request *http.Request) string {
	address := request.URL
	values := address.Query()
	names := make([]string, 0, len(values))
	for name := range values {
		if !r.ignored[name] {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	var query strings.Builder
	for _, name := range names {
		items := append([]string(nil), values[name]...)
		sort.Strings(items)
		for _, item := range items {
			query.WriteString(url.QueryEscape(name) + "=" + url.QueryEscape(item) + "&")
		}
	}
	if request.Method == http.MethodPost {
		if body, err := request.GetBody(); err == nil {
			posted, _ := io.ReadAll(body)
			_ = body.Close()
			query.WriteString("body=" + string(posted))
		}
	}
	digest := sha256.Sum256([]byte(query.String()))
	return address.Host + address.EscapedPath() + "?" + hex.EncodeToString(digest[:16])
}

// refusedInBody spots a refusal inside a 200 (a GraphQL answer carrying errors), which must not be kept for a week.
func (r *ReadThrough) refusedInBody(request *http.Request, body []byte) bool {
	if r.refused != nil && r.refused(body) {
		return true
	}
	return request.Method == http.MethodPost && bytes.Contains(body, []byte(`"errors"`))
}

func answerOf(body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK, Status: "200 OK", Header: http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body)),
	}
}
