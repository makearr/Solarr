package acoustid_test

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/metadata/acoustid"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

type fakeTransport struct {
	body       string
	lastQuery  url.Values
	lastMethod string
	lastURL    string
	calls      int
	statusCode int
}

func (f *fakeTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	f.calls++
	f.lastMethod, f.lastURL = request.Method, request.URL.String()
	sent, _ := io.ReadAll(request.Body)
	f.lastQuery, _ = url.ParseQuery(string(sent))
	status := f.statusCode
	if status == 0 {
		status = http.StatusOK
	}
	return &http.Response{
		StatusCode: status, Body: io.NopCloser(strings.NewReader(f.body)),
		Header: http.Header{"Content-Type": []string{"application/json"}}, Request: request,
	}, nil
}

func newClient(t *testing.T, transport http.RoundTripper, key string) acoustid.Client {
	t.Helper()
	return newClientWithUser(t, transport, key, nil)
}

func newClientWithUser(t *testing.T, transport http.RoundTripper, key string, user func() string) acoustid.Client {
	t.Helper()
	fake := clock.NewFakeAtEpoch()
	http := httpx.NewClient(fake, httpx.NewGuard(nil, nil, nil),
		httpx.NewLimiter(fake, httpx.Config{Defaults: httpx.Limits{}}, httpx.NoJitter),
		httpx.NewBreaker(fake, httpx.BreakerConfig{FailureThreshold: 100, Cooldown: time.Minute}),
		httpx.ClientConfig{Provider: acoustid.Name, UserAgent: "test", Transport: transport, KeepErrorBody: true, KeyRefused: acoustid.KeyRefused})
	return acoustid.New(fake, http, "https://acoustid.invalid/v2", func() string { return key }, user)
}

const goodBody = `{"status":"ok","results":[
  {"score":0.95,"recordings":[{"id":"rec-1","releasegroups":[{"id":"rg-1"},{"id":"rg-1"}]}]},
  {"score":0.40,"recordings":[{"id":"rec-weak","releasegroups":[{"id":"rg-weak"}]}]}
]}`

// With no key the rung is disabled, not failing: D12 builds it now and the key
// is entered later, so a caller must be able to tell the two apart.
func TestLookup_WithoutAKeyIsDisabledRatherThanAFailure(t *testing.T) {
	transport := &fakeTransport{body: goodBody}
	client := newClient(t, transport, "")

	if client.Enabled() {
		t.Error("Enabled() = true with no key")
	}
	_, err := client.Lookup(t.Context(), "AQAD", 3*time.Minute)
	if !errors.Is(err, acoustid.ErrNoKey) {
		t.Errorf("Lookup err = %v, want ErrNoKey", err)
	}
	if transport.calls != 0 {
		t.Error("a lookup with no key must not reach the network")
	}
}

// A weak match is a guess, and a wrong identity is worse than none (ADR-24).
func TestLookup_DropsMatchesBelowTheScoreFloor(t *testing.T) {
	client := newClient(t, &fakeTransport{body: goodBody}, "key")

	matches, err := client.Lookup(t.Context(), "AQAD", 3*time.Minute)
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if len(matches) != 1 {
		t.Fatalf("matches = %+v, want only the one above the floor", matches)
	}
	if matches[0].Score != 0.95 {
		t.Errorf("Score = %v, want the strong match", matches[0].Score)
	}
}

// A release group named twice by different recordings is one album.
func TestLookup_DeduplicatesReleaseGroups(t *testing.T) {
	client := newClient(t, &fakeTransport{body: goodBody}, "key")

	matches, err := client.Lookup(t.Context(), "AQAD", 3*time.Minute)
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if len(matches[0].ReleaseGroupMBIDs) != 1 || matches[0].ReleaseGroupMBIDs[0] != "rg-1" {
		t.Errorf("ReleaseGroupMBIDs = %v, want rg-1 once", matches[0].ReleaseGroupMBIDs)
	}
}

// The duration is sent in whole seconds, which is what AcoustID matches on.
func TestLookup_SendsTheFingerprintAndDuration(t *testing.T) {
	transport := &fakeTransport{body: goodBody}
	client := newClient(t, transport, "secret-key")

	if _, err := client.Lookup(t.Context(), "AQADtE", 215*time.Second); err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if got := transport.lastQuery.Get("fingerprint"); got != "AQADtE" {
		t.Errorf("fingerprint = %q", got)
	}
	if got := transport.lastQuery.Get("duration"); got != "215" {
		t.Errorf("duration = %q, want whole seconds", got)
	}
	if got := transport.lastQuery.Get("client"); got != "secret-key" {
		t.Errorf("client = %q, want the configured key", got)
	}
	if transport.lastMethod != http.MethodPost || strings.Contains(transport.lastURL, "?") {
		t.Errorf("request = %s %s, want a POST with the fingerprint and key in the body, not the URL", transport.lastMethod, transport.lastURL)
	}
}

// Most files are simply not in AcoustID; that is an empty answer, not an error.
func TestLookup_NoMatchIsNotAnError(t *testing.T) {
	client := newClient(t, &fakeTransport{body: `{"status":"ok","results":[]}`}, "key")

	matches, err := client.Lookup(t.Context(), "AQAD", time.Minute)
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if len(matches) != 0 {
		t.Errorf("matches = %+v, want none", matches)
	}
}

// A scored match naming no ids identifies nothing and must not be reported.
func TestLookup_DropsAScoredMatchWithNoIDs(t *testing.T) {
	client := newClient(t, &fakeTransport{body: `{"status":"ok","results":[{"score":0.99,"recordings":[]}]}`}, "key")

	matches, err := client.Lookup(t.Context(), "AQAD", time.Minute)
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if len(matches) != 0 {
		t.Errorf("matches = %+v, want none -- it identifies nothing", matches)
	}
}

func TestLookup_ReportsARefusal(t *testing.T) {
	client := newClient(t, &fakeTransport{body: `{"status":"error","error":{"message":"invalid API key"}}`}, "key")

	if _, err := client.Lookup(t.Context(), "AQAD", time.Minute); err == nil ||
		!strings.Contains(err.Error(), "invalid API key") {
		t.Errorf("err = %v, want the refusal reported", err)
	}
}

// A literal "+" is not the meta separator: AcoustID then answers bare ids with
// no metadata and no error, which the score filter silently discards. Measured
// against the real service, 2026-09-18.
func TestLookup_AsksForMetadataWithASpaceSeparatedList(t *testing.T) {
	transport := &fakeTransport{body: goodBody}
	client := newClient(t, transport, "key")

	if _, err := client.Lookup(t.Context(), "AQAD", 3*time.Minute); err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if got := transport.lastQuery.Get("meta"); got != "recordings releasegroups" {
		t.Errorf("meta = %q, want a space-separated list", got)
	}
}

// The names are the point of the rung: a file whose tags say nothing still has
// an artist and a title once its audio is recognised, and those are what the
// ordered metadata sources get searched with (D12).
func TestLookup_CarriesTheNamesAndJoinsAnArtistCredit(t *testing.T) {
	body := `{"status":"ok","results":[{"score":0.98,"recordings":[
	  {"id":"rec-1","title":"Covabapoz Fofu","duration":220.0,
	   "artists":[{"name":"Heka","joinphrase":" & "},{"name":"Roma Ryan"}],
	   "releasegroups":[{"id":"rg-1"}]}]}]}`
	client := newClient(t, &fakeTransport{body: body}, "key")

	matches, err := client.Lookup(t.Context(), "AQAD", 3*time.Minute)
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	want := acoustid.Recording{
		MBID: "rec-1", Title: "Covabapoz Fofu", Artist: "Heka & Roma Ryan", Duration: 220 * time.Second,
		ReleaseGroupMBIDs: []string{"rg-1"},
	}
	if len(matches) != 1 || len(matches[0].Recordings) != 1 ||
		!reflect.DeepEqual(matches[0].Recordings[0], want) {
		t.Errorf("recordings = %+v, want %+v", matches, want)
	}
}

// Error 21 turns the rung off until a user key is stored, which then travels with every lookup.
func TestLookup_AsksForAUserKeyOnceRefused(t *testing.T) {
	transport := &fakeTransport{statusCode: http.StatusBadRequest, body: `{"status":"error","error":{"code":21,"message":"user_key_required"}}`}
	user := ""
	client := newClientWithUser(t, transport, "key", func() string { return user })

	_, err := client.Lookup(t.Context(), "AQAD", 3*time.Minute)
	if !errors.Is(err, acoustid.ErrUserKeyRequired) || !errors.Is(err, acoustid.ErrNoKey) {
		t.Fatalf("err = %v, want ErrUserKeyRequired", err)
	}
	if transport.lastQuery.Has("user") || client.Enabled() {
		t.Errorf("sent user=%q, Enabled=%v", transport.lastQuery.Get("user"), client.Enabled())
	}

	user, transport.statusCode, transport.body = "mine", 0, goodBody
	if !client.Enabled() {
		t.Fatal("a stored user key must turn the rung back on")
	}
	if _, err := client.Lookup(t.Context(), "AQAD", 3*time.Minute); err != nil || transport.lastQuery.Get("user") != "mine" {
		t.Errorf("err = %v, user = %q", err, transport.lastQuery.Get("user"))
	}
}

func TestLookup_AnotherRefusalStaysAFailure(t *testing.T) {
	client := newClient(t, &fakeTransport{statusCode: http.StatusBadRequest, body: `{"status":"error","error":{"code":4,"message":"invalid API key"}}`}, "key")
	_, err := client.Lookup(t.Context(), "AQAD", 3*time.Minute)
	if err == nil || errors.Is(err, acoustid.ErrNoKey) || !client.Enabled() {
		t.Errorf("err = %v, Enabled = %v", err, client.Enabled())
	}
}

func TestLookupReleases_AsksForAndReadsTheEditions(t *testing.T) {
	transport := &fakeTransport{body: `{"status":"ok","results":[{"score":0.9,"recordings":[{"id":"rec-1",
		"releases":[{"id":"loose"}],"releasegroups":[{"id":"rg-1","releases":[{"id":"nested"}]}]}]}]}`}
	matches, err := newClient(t, transport, "secret-key").LookupReleases(t.Context(), "AQAD", 3*time.Minute)
	if err != nil {
		t.Fatalf("LookupReleases: %v", err)
	}
	if got := matches[0].Recordings[0].ReleaseMBIDs; !slices.Equal(got, []string{"loose", "nested"}) {
		t.Errorf("ReleaseMBIDs = %v, want both places read", got)
	}
}

// batchTransport answers a batch request with every query's results but those of the numbers it leaves out, and a single
// request with one result; it records what was sent.
type batchTransport struct {
	leaveOut map[int]bool
	status   int
	sent     []url.Values
}

func (f *batchTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(request.Body)
	form, _ := url.ParseQuery(string(body))
	f.sent = append(f.sent, form)
	result := func(id string) string {
		return `{"score":0.9,"recordings":[{"id":"` + id + `"}]}`
	}
	status, answer := http.StatusOK, `{"status":"ok","results":[`+result("alone-"+form.Get("fingerprint"))+`]}`
	if form.Get("batch") == "1" {
		var parts []string
		for number := 0; form.Has("fingerprint." + strconv.Itoa(number)); number++ {
			if !f.leaveOut[number] {
				parts = append(parts, `{"index":`+strconv.Itoa(number)+`,"results":[`+result(form.Get("fingerprint."+strconv.Itoa(number)))+`]}`)
			}
		}
		answer = `{"status":"ok","fingerprints":[` + strings.Join(parts, ",") + `]}`
		if f.status != 0 {
			status, answer = f.status, `{"status":"error","error":{"code":3,"message":"invalid fingerprint"}}`
		}
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(answer)), Header: http.Header{}, Request: request}, nil
}

func TestLookupMany(t *testing.T) {
	queries := make([]acoustid.Query, 12)
	for index := range queries {
		queries[index] = acoustid.Query{Fingerprint: "p" + strconv.Itoa(index), Duration: time.Minute}
	}
	ids := func(answers []acoustid.Answer) []string {
		out := make([]string, len(answers))
		for index, answer := range answers {
			if answer.Err != nil {
				out[index] = "error"
			} else if len(answer.Matches) == 1 {
				out[index] = answer.Matches[0].Recordings[0].MBID
			}
		}
		return out
	}
	for name, test := range map[string]struct {
		transport *batchTransport
		requests  int
		want      func(index int) string
	}{
		"ten to a request, each answer in its query's place": {&batchTransport{}, 2, func(i int) string { return "p" + strconv.Itoa(i) }},
		"a query the batch leaves out is asked alone": {&batchTransport{leaveOut: map[int]bool{1: true}}, 4, func(i int) string {
			if i == 1 || i == 11 {
				return "alone-p" + strconv.Itoa(i)
			}
			return "p" + strconv.Itoa(i)
		}},
		"a refused batch asks each alone":         {&batchTransport{status: http.StatusBadRequest}, 14, func(i int) string { return "alone-p" + strconv.Itoa(i) }},
		"an outage is not retried query by query": {&batchTransport{status: http.StatusForbidden}, 2, func(int) string { return "error" }},
	} {
		got := ids(newClient(t, test.transport, "key").LookupMany(t.Context(), queries, false))
		want := make([]string, len(queries))
		for index := range want {
			want[index] = test.want(index)
		}
		if !slices.Equal(got, want) || len(test.transport.sent) != test.requests {
			t.Errorf("%s: %q in %d requests, want %q in %d", name, got, len(test.transport.sent), want, test.requests)
		}
	}
}

// A wrong application key is answered with 400: it ends after that one request, and the provider counts as refusing the key.
func TestLookupMany_AWrongKeyStopsAfterOneRequest(t *testing.T) {
	transport := &fakeTransport{statusCode: http.StatusBadRequest, body: `{"status":"error","error":{"code":4,"message":"invalid API key"}}`}
	client := newClient(t, transport, "key")
	queries := make([]acoustid.Query, 12)
	for index := range queries {
		queries[index] = acoustid.Query{Fingerprint: "p" + strconv.Itoa(index), Duration: time.Minute}
	}
	answers := client.LookupMany(t.Context(), queries, false)
	if !errors.Is(answers[0].Err, acoustid.ErrKeyRejected) {
		t.Errorf("first answer = %v, want the refused key", answers[0].Err)
	}
	if _, err := client.Lookup(t.Context(), "later", time.Minute); err == nil {
		t.Error("a lookup after the refusal succeeded")
	}
	for index, answer := range answers {
		if answer.Err == nil {
			t.Errorf("answer %d has no error", index)
		}
	}
	if transport.calls != 1 {
		t.Errorf("requests = %d, want 1", transport.calls)
	}
}

// An answer already fetched is not asked again by a later step, until it is old.
func TestLookup_RemembersAnAnswerForAWhile(t *testing.T) {
	fake := clock.NewFakeAtEpoch()
	transport := &batchTransport{}
	hc := httpx.NewClient(fake, httpx.NewGuard(nil, nil, nil), httpx.NewLimiter(fake, httpx.Config{Defaults: httpx.Limits{}}, httpx.NoJitter),
		httpx.NewBreaker(fake, httpx.BreakerConfig{}), httpx.ClientConfig{Provider: acoustid.Name, Transport: transport})
	client := acoustid.New(fake, hc, "https://acoustid.invalid/v2", func() string { return "key" }, nil)
	queries := []acoustid.Query{{Fingerprint: "a", Duration: time.Minute}, {Fingerprint: "b", Duration: time.Minute}}
	client.LookupMany(t.Context(), queries, false)
	again := client.LookupMany(t.Context(), queries, false)
	one, err := client.Lookup(t.Context(), "a", time.Minute)
	if err != nil || len(one) != 1 || len(again[1].Matches) != 1 || len(transport.sent) != 1 {
		t.Errorf("one = %+v, %v, again = %+v, requests = %d; want both remembered", one, err, again, len(transport.sent))
	}
	if _, err := client.LookupReleases(t.Context(), "a", time.Minute); err != nil || len(transport.sent) != 2 {
		t.Errorf("editions: %v, requests = %d; want them asked", err, len(transport.sent))
	}
	fake.Advance(time.Hour)
	if _, err := client.Lookup(t.Context(), "a", time.Minute); err != nil || len(transport.sent) != 3 {
		t.Errorf("an hour later: %v, requests = %d; want it asked again", err, len(transport.sent))
	}
}
