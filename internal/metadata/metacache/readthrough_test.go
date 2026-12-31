package metacache_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/metadata/metacache"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

// fakeProvider answers as the httpx client does: anything but a 2xx is an error.
type fakeProvider struct {
	mu     sync.Mutex
	calls  int
	body   string
	status int
	err    error
}

func (f *fakeProvider) Do(_ context.Context, _ *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	if f.status != http.StatusOK {
		return nil, &httpx.StatusError{Provider: "tmdb", Status: f.status}
	}
	return &http.Response{StatusCode: f.status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(f.body))}, nil
}

func (f *fakeProvider) set(body string, status int, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.body, f.status, f.err = body, status, err
}

func (f *fakeProvider) called() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func newThrough(t *testing.T) (*metacache.ReadThrough, *fakeProvider, *clock.Fake) {
	t.Helper()
	provider := &fakeProvider{body: `{"v":1}`, status: http.StatusOK}
	paced := clock.NewFake(time.Unix(1_700_000_000, 0))
	through := metacache.NewReadThrough(metacache.ReadThroughConfig{
		Next: provider, Cache: newCache(t), Clock: paced, Provider: "tmdb", IgnoredParams: []string{"api_key"},
		Bypass: func(request *http.Request) bool { return request.URL.Path == "/3/configuration" },
	})
	return through, provider, paced
}

func read(t *testing.T, through *metacache.ReadThrough, method, address string) (int, string) {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), method, address, nil)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	response, err := through.Do(httpx.WithPriority(t.Context(), httpx.PriorityBackground), request)
	var refused *httpx.StatusError
	if errors.As(err, &refused) {
		return refused.Status, ""
	}
	if err != nil {
		t.Fatalf("Do %s: %v", address, err)
	}
	defer func() { _ = response.Body.Close() }()
	body, _ := io.ReadAll(response.Body)
	return response.StatusCode, string(body)
}

func TestReadThrough_FreshAnswerIsServedWithoutAskingAgain(t *testing.T) {
	through, provider, paced := newThrough(t)
	const address = "https://api.example/3/person/9?language=en-US&api_key=one"
	read(t, through, http.MethodGet, address)
	paced.Advance(6 * 24 * time.Hour)
	status, body := read(t, through, http.MethodGet, address)
	if status != http.StatusOK || body != `{"v":1}` || provider.called() != 1 {
		t.Fatalf("got %d %q after %d calls, want 200 {\"v\":1} after 1", status, body, provider.called())
	}
}

func TestReadThrough_KeyIgnoresCredentialsAndParameterOrderButNotTheQuery(t *testing.T) {
	through, provider, _ := newThrough(t)
	read(t, through, http.MethodGet, "https://api.example/3/person/9?language=en-US&api_key=one")
	read(t, through, http.MethodGet, "https://api.example/3/person/9?api_key=two&language=en-US")
	if provider.called() != 1 {
		t.Fatalf("a changed key or parameter order asked again: %d calls, want 1", provider.called())
	}
	read(t, through, http.MethodGet, "https://api.example/3/person/9?language=de")
	read(t, through, http.MethodGet, "https://api.example/3/person/10?language=en-US")
	if provider.called() != 3 {
		t.Fatalf("a different language or path was served from another key's answer: %d calls, want 3", provider.called())
	}
}

func TestReadThrough_StaleAnswerIsServedAtOnceAndRefreshedInTheBackground(t *testing.T) {
	through, provider, paced := newThrough(t)
	const address = "https://api.example/3/collection/5"
	read(t, through, http.MethodGet, address)
	provider.set(`{"v":2}`, http.StatusOK, nil)
	paced.Advance(8 * 24 * time.Hour)
	if _, body := read(t, through, http.MethodGet, address); body != `{"v":1}` {
		t.Fatalf("a stale answer waited for the provider: got %q, want the old {\"v\":1}", body)
	}
	through.Idle()
	if _, body := read(t, through, http.MethodGet, address); body != `{"v":2}` || provider.called() != 2 {
		t.Fatalf("got %q after %d calls, want the refreshed {\"v\":2} after 2", body, provider.called())
	}
}

func TestReadThrough_FailedRefreshKeepsTheLastGoodAnswerAndIsNotRetriedAtOnce(t *testing.T) {
	through, provider, paced := newThrough(t)
	const address = "https://api.example/3/collection/5"
	read(t, through, http.MethodGet, address)
	provider.set("", 0, errors.New("provider down"))
	paced.Advance(8 * 24 * time.Hour)
	for range 3 {
		if _, body := read(t, through, http.MethodGet, address); body != `{"v":1}` {
			t.Fatalf("got %q with the provider down, want the last good {\"v\":1}", body)
		}
		through.Idle()
	}
	if provider.called() != 2 {
		t.Fatalf("%d calls, want 2: one fill and one refresh, the retry waits", provider.called())
	}
	paced.Advance(6 * time.Minute)
	read(t, through, http.MethodGet, address)
	through.Idle()
	if provider.called() != 3 {
		t.Fatalf("%d calls, want 3: the refresh is tried again after the wait", provider.called())
	}
}

func TestReadThrough_LiveReadAsksTheProviderAndKeepsTheAnswerButFallsBackWhenItFails(t *testing.T) {
	through, provider, _ := newThrough(t)
	const address = "https://api.example/3/collection/5"
	read(t, through, http.MethodGet, address)
	provider.set(`{"v":2}`, http.StatusOK, nil)
	request, _ := http.NewRequestWithContext(metacache.Live(t.Context()), http.MethodGet, address, nil)
	response, err := through.Do(metacache.Live(t.Context()), request)
	if err != nil {
		t.Fatalf("live Do: %v", err)
	}
	_ = response.Body.Close()
	if _, body := read(t, through, http.MethodGet, address); body != `{"v":2}` {
		t.Fatalf("got %q, want the live answer {\"v\":2} kept", body)
	}
	provider.set("", 0, errors.New("provider down"))
	response, err = through.Do(metacache.Live(t.Context()), request)
	if err != nil {
		t.Fatalf("live Do with the provider down: %v", err)
	}
	body, _ := io.ReadAll(response.Body)
	if string(body) != `{"v":2}` {
		t.Fatalf("got %q, want the last good {\"v\":2}", body)
	}
}

func TestReadThrough_NothingKeptWhenTheProviderFailsOrAnswersOtherThan200(t *testing.T) {
	through, provider, _ := newThrough(t)
	const address = "https://api.example/3/collection/5"
	provider.set("", 0, errors.New("provider down"))
	request, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, address, nil)
	if _, err := through.Do(t.Context(), request); err == nil {
		t.Fatal("a failed first read answered without an error")
	}
	provider.set("", http.StatusNotFound, nil)
	if status, _ := read(t, through, http.MethodGet, address); status != http.StatusNotFound {
		t.Fatalf("got %d, want the 404 passed through", status)
	}
	provider.set(`{"v":1}`, http.StatusOK, nil)
	live, _ := http.NewRequestWithContext(metacache.Live(t.Context()), http.MethodGet, address, nil)
	if response, err := through.Do(metacache.Live(t.Context()), live); err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("live read = %v, %v, want 200", response, err)
	}
	if status, _ := read(t, through, http.MethodGet, address); status != http.StatusOK || provider.called() != 3 {
		t.Fatalf("got %d after %d calls, want 200 after 3: a failure is not kept, and a 404 never outranks a 200", status, provider.called())
	}
}

func TestReadThrough_ANotFoundIsKeptForItsOwnShorterTime(t *testing.T) {
	through, provider, paced := newThrough(t)
	const address = "https://api.example/3/search/remoteid?q=none"
	provider.set("", http.StatusNotFound, nil)
	read(t, through, http.MethodGet, address)
	if status, _ := read(t, through, http.MethodGet, address); status != http.StatusNotFound || provider.called() != 1 {
		t.Fatalf("got %d after %d calls, want the kept 404 and one call", status, provider.called())
	}
	paced.Advance(metacache.NotFoundFresh + time.Minute)
	read(t, through, http.MethodGet, address)
	if provider.called() != 2 {
		t.Fatalf("%d calls, want 2: a 404 past its time is asked again", provider.called())
	}
}

func TestReadThrough_AFailureOtherThanNotFoundIsAskedAgain(t *testing.T) {
	through, provider, _ := newThrough(t)
	provider.set("", http.StatusForbidden, nil)
	read(t, through, http.MethodGet, "https://api.example/3/collection/5")
	read(t, through, http.MethodGet, "https://api.example/3/collection/5")
	if provider.called() != 2 {
		t.Fatalf("%d calls, want 2: only a 404 is kept", provider.called())
	}
}

func TestReadThrough_OnlyGetsAreKeptAndBypassedPathsAreAskedEveryTime(t *testing.T) {
	through, provider, _ := newThrough(t)
	read(t, through, http.MethodPost, "https://api.example/3/login")
	read(t, through, http.MethodPost, "https://api.example/3/login")
	read(t, through, http.MethodGet, "https://api.example/3/configuration")
	read(t, through, http.MethodGet, "https://api.example/3/configuration")
	if provider.called() != 4 {
		t.Fatalf("%d calls, want 4: a POST and a bypassed path are never served from the cache", provider.called())
	}
}

func TestReadThrough_PostsAreKeptByBodyWhenAskedAndNeverWhenTheAnswerCarriesErrors(t *testing.T) {
	provider := &fakeProvider{body: `{"data":1}`, status: http.StatusOK}
	through := metacache.NewReadThrough(metacache.ReadThroughConfig{
		Next: provider, Cache: newCache(t), Clock: clock.NewFake(time.Unix(1_700_000_000, 0)), Provider: "hardcover", CachePosts: true,
	})
	post := func(body string) {
		request, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://api.example/graphql", strings.NewReader(body))
		response, err := through.Do(t.Context(), request)
		if err != nil {
			t.Fatalf("Do: %v", err)
		}
		_ = response.Body.Close()
	}
	post(`{"query":"a"}`)
	post(`{"query":"a"}`)
	post(`{"query":"b"}`)
	if provider.called() != 2 {
		t.Fatalf("%d calls, want 2: the same body is kept, another body is asked", provider.called())
	}
	provider.set(`{"errors":[{"message":"rate"}]}`, http.StatusOK, nil)
	post(`{"query":"c"}`)
	post(`{"query":"c"}`)
	if provider.called() != 4 {
		t.Fatalf("%d calls, want 4: an answer with errors is not kept", provider.called())
	}
}

func TestReadThrough_AnAnswerForAPersonIsKeptBehindTheResponseAndServedNext(t *testing.T) {
	through, provider, _ := newThrough(t)
	request, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://api.example/3/collection/5", nil)
	user := httpx.WithPriority(t.Context(), httpx.PriorityUser)
	for range 2 {
		response, err := through.Do(user, request)
		if err != nil {
			t.Fatalf("Do: %v", err)
		}
		_ = response.Body.Close()
		through.Idle()
	}
	if provider.called() != 1 {
		t.Fatalf("%d calls, want 1: the interactive answer is kept once the write has run", provider.called())
	}
}

func TestReadThrough_AnEmptyAnswerIsNeverKeptAsTheProvidersWord(t *testing.T) {
	through, provider, _ := newThrough(t)
	const address = "https://api.example/3/collection/9"
	provider.set("", http.StatusOK, nil)
	if status, body := read(t, through, http.MethodGet, address); status != http.StatusOK || body != "" {
		t.Fatalf("got %d %q, want the empty answer passed through", status, body)
	}
	provider.set(`{"v":1}`, http.StatusOK, nil)
	if _, body := read(t, through, http.MethodGet, address); body != `{"v":1}` || provider.called() != 2 {
		t.Fatalf("body %q after %d calls, want the provider asked again and its real answer", body, provider.called())
	}
}

func TestReadThrough_ARefusalInsideA200IsPassedOnAndNotKept(t *testing.T) {
	provider := &fakeProvider{body: `{"error":{}}`, status: http.StatusOK}
	through := metacache.NewReadThrough(metacache.ReadThroughConfig{
		Next: provider, Cache: newCache(t), Clock: clock.NewFake(time.Unix(1_700_000_000, 0)), Provider: "wikidata",
		Refused: func(body []byte) bool { return strings.HasPrefix(string(body), `{"error"`) },
	})
	for range 2 {
		if _, body := read(t, through, http.MethodGet, "https://api.example/w/api.php?ids=Q1"); body != `{"error":{}}` {
			t.Fatalf("body = %q, want the refusal passed on", body)
		}
	}
	if provider.called() != 2 {
		t.Errorf("%d calls, want 2: a refusal is asked again", provider.called())
	}
}

func TestReadThrough_AnAnswerThatFoundNothingIsAskedAgainAfterItsShortTime(t *testing.T) {
	through, provider, paced := newThrough(t)
	const address = "https://api.example/3/search/tv?query=invented"
	provider.set(`{"results":[],"total_results":0}`, http.StatusOK, nil)
	read(t, through, http.MethodGet, address)
	paced.Advance(metacache.NotFoundFresh - time.Minute)
	if _, body := read(t, through, http.MethodGet, address); body != `{"results":[],"total_results":0}` || provider.called() != 1 {
		t.Fatalf("got %q after %d calls, want the kept empty answer and one call", body, provider.called())
	}
	provider.set(`{"results":[{"id":4}],"total_results":1}`, http.StatusOK, nil)
	paced.Advance(2 * time.Minute)
	if _, body := read(t, through, http.MethodGet, address); body != `{"results":[{"id":4}],"total_results":1}` || provider.called() != 2 {
		t.Fatalf("got %q after %d calls, want the provider asked before answering", body, provider.called())
	}
}

func TestReadThrough_AnExpiredNothingIsStillTheAnswerWhenTheProviderFails(t *testing.T) {
	through, provider, paced := newThrough(t)
	const address = "https://api.example/3/search/tv?query=invented"
	provider.set(`{"results":[]}`, http.StatusOK, nil)
	read(t, through, http.MethodGet, address)
	provider.set("", http.StatusInternalServerError, nil)
	paced.Advance(metacache.NotFoundFresh + time.Minute)
	if status, body := read(t, through, http.MethodGet, address); status != http.StatusOK || body != `{"results":[]}` || provider.called() != 2 {
		t.Fatalf("got %d %q after %d calls, want the kept answer after a failed ask", status, body, provider.called())
	}
}
