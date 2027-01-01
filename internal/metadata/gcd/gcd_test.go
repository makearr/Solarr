package gcd_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/metadata/gcd"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

// site answers both versions; throttled makes version 2 answer 429.
type site struct {
	paths     []string
	throttled bool
}

func (s *site) RoundTrip(request *http.Request) (*http.Response, error) {
	path := request.URL.Path
	s.paths = append(s.paths, path)
	status, header := http.StatusOK, make(http.Header)
	body := `{"detail":"Not found."}`
	switch {
	case strings.HasPrefix(path, "/api/v2/") && s.throttled:
		status, body = http.StatusTooManyRequests, `{"detail":"Request was throttled."}`
		header.Set("Retry-After", "1200")
	case path == "/api/v2/series/":
		body = `{"next":"x","results":[{"id":500,"name":"Night Harbor","country":"us","language":"en","year_began":2019,"year_ended":2021,"issue_count":2,
		 "publishing_format":"was limited series","publisher":{"id":9,"name":"Acme Press"}}]}`
	case path == "/api/v2/issues/":
		body = `{"next":null,"results":[{"id":7001,"number":"1","title":"Dawn","key_date":"2019-06-00","on_sale_date":"2019-04-10",
		 "page_count":"32.000","rating":"Teen","variant_of":null},{"id":7002,"number":" 1","page_count":null,"variant_of":7001}]}`
	case strings.HasPrefix(path, "/api/series/name/"):
		body = `{"next":null,"results":[{"api_url":"https://www.comics.org/api/series/500/?format=json","name":"Night Harbor","country":"us","language":"en",
		 "year_began":2019,"year_ended":2021,"publishing_format":"was limited series","publisher":"https://www.comics.org/api/publisher/9/?format=json",
		 "active_issues":["https://www.comics.org/api/issue/7001/?format=json","https://www.comics.org/api/issue/7002/?format=json","https://www.comics.org/api/issue/7003/?format=json"],
		 "issue_descriptors":["1","1 [Second Cover]","2"]}]}`
	case path == "/api/series/500/":
		body = `{"api_url":"https://www.comics.org/api/series/500/?format=json","name":"Night Harbor","year_began":2019,"year_ended":null,
		 "publisher":"https://www.comics.org/api/publisher/9/?format=json","active_issues":["https://www.comics.org/api/issue/7001/?format=json"],"issue_descriptors":["1"]}`
	case path == "/api/publisher/9/":
		body = `{"api_url":"https://www.comics.org/api/publisher/9/?format=json","name":"Acme Press"}`
	case path == "/api/issue/7001/":
		body = `{"api_url":"https://www.comics.org/api/issue/7001/?format=json","number":"1","title":"Dawn","key_date":"2019-06-00","on_sale_date":"2019-04-10",
		 "page_count":"32.000","rating":"Teen","variant_of":"https://www.comics.org/api/issue/7000/?format=json"}`
	}
	return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
}

func (s *site) ranked() int {
	return len(slices.DeleteFunc(slices.Clone(s.paths), func(path string) bool { return !strings.HasPrefix(path, "/api/v2/") }))
}

func newClient() (gcd.Client, *site, *clock.Fake) {
	fake, web := clock.NewFakeAtEpoch(), &site{}
	limiter := httpx.NewLimiter(fake, httpx.Config{}, httpx.NoJitter)
	breaker := httpx.NewBreaker(fake, httpx.BreakerConfig{FailureThreshold: 100, Cooldown: time.Minute})
	client := func(name string) *httpx.Client {
		return httpx.NewClient(fake, httpx.NewGuard(nil, nil, nil), limiter, breaker, httpx.ClientConfig{Provider: name, UserAgent: "test", Transport: web})
	}
	return gcd.New(client("gcd"), client("gcd-v2"), gcd.NewBudget(fake)), web, fake
}

var harbor = gcd.Series{ID: 500, Name: "Night Harbor", Country: "us", Language: "en", YearBegan: 2019, YearEnded: 2021, Format: "was limited series"}

func person(ctx context.Context) context.Context { return httpx.WithPriority(ctx, httpx.PriorityUser) }

func TestVersion1SearchCountsEachNumberOnce(t *testing.T) {
	c, _, _ := newClient()
	series, more, err := c.SearchSeries(t.Context(), "Night Harbor", 1)
	want := harbor
	want.IssueCount, want.Issues = 2, []gcd.IssueRef{{ID: 7001, Number: "1"}, {ID: 7002, Number: "1"}, {ID: 7003, Number: "2"}}
	if err != nil || more || !reflect.DeepEqual(series, []gcd.Series{want}) {
		t.Fatalf("series = %+v more=%v err=%v", series, more, err)
	}
}

func TestVersion1SeriesCarriesItsPublisherAndIssueIsRead(t *testing.T) {
	c, web, _ := newClient()
	one, err := c.Series(t.Context(), 500)
	want := gcd.Series{ID: 500, Name: "Night Harbor", YearBegan: 2019, Publisher: "Acme Press", IssueCount: 1, Issues: []gcd.IssueRef{{ID: 7001, Number: "1"}}}
	if err != nil || !reflect.DeepEqual(one, want) {
		t.Fatalf("series = %+v, %v", one, err)
	}
	issue, err := c.Issue(t.Context(), 7001)
	if err != nil || issue != (gcd.Issue{ID: 7001, Number: "1", Title: "Dawn", KeyDate: "2019-06-00", OnSaleDate: "2019-04-10", Pages: 32, Rating: "Teen", VariantOfID: 7000}) {
		t.Fatalf("issue = %+v, %v", issue, err)
	}
	if _, err := c.Series(t.Context(), 1); !errors.Is(err, gcd.ErrNotFound) {
		t.Errorf("err = %v; want ErrNotFound", err)
	}
	if web.ranked() != 0 {
		t.Errorf("version 2 was asked: %v", web.paths)
	}
}

func TestVersion2SearchAndIssues(t *testing.T) {
	c, _, _ := newClient()
	series, more, err := c.RankedSeries(t.Context(), "Night Harbor", 1)
	want := harbor
	want.Publisher, want.IssueCount = "Acme Press", 2
	if err != nil || !more || !reflect.DeepEqual(series, []gcd.Series{want}) {
		t.Fatalf("series = %+v more=%v err=%v", series, more, err)
	}
	issues, more, err := c.Issues(t.Context(), 500, 1)
	wantIssues := []gcd.Issue{
		{ID: 7001, Number: "1", Title: "Dawn", KeyDate: "2019-06-00", OnSaleDate: "2019-04-10", Pages: 32, Rating: "Teen"},
		{ID: 7002, Number: "1", VariantOfID: 7001},
	}
	if err != nil || more || !reflect.DeepEqual(issues, wantIssues) {
		t.Fatalf("issues = %+v more=%v err=%v", issues, more, err)
	}
}

// spend asks version 2 until it says no and counts the answers.
func spend(ctx context.Context, c gcd.Client) (answered int) {
	for range 40 {
		if _, _, err := c.Issues(ctx, 500, 1); err != nil {
			return answered
		}
		answered++
	}
	return answered
}

func TestAScanNeverTakesThePersonsShareOfTheHour(t *testing.T) {
	c, web, fake := newClient()
	if got := spend(t.Context(), c); got != 18 {
		t.Fatalf("a scan was answered %d times, want 18", got)
	}
	if got := spend(person(t.Context()), c); got != 10 {
		t.Fatalf("a person was then answered %d times, want 10", got)
	}
	if web.ranked() != 28 {
		t.Fatalf("version 2 was asked %d times, want 28", web.ranked())
	}
	fake.Advance(time.Hour)
	if got := spend(person(t.Context()), c); got != 28 {
		t.Errorf("an hour later a person was answered %d times, want 28", got)
	}
}

func TestARefusalClosesVersion2AloneForAsLongAsItAsks(t *testing.T) {
	c, web, fake := newClient()
	web.throttled = true
	ctx, _ := httpx.Listen(person(t.Context()))
	if _, _, err := c.RankedSeries(ctx, "Night Harbor", 1); err == nil || errors.Is(err, gcd.ErrSpent) {
		t.Fatalf("err = %v; want the refusal", err)
	}
	web.throttled = false
	if _, _, err := c.RankedSeries(ctx, "Night Harbor", 1); !errors.Is(err, gcd.ErrSpent) || web.ranked() != 1 {
		t.Fatalf("err = %v after %d requests; want ErrSpent without asking", err, web.ranked())
	}
	if _, _, err := c.SearchSeries(ctx, "Night Harbor", 1); err != nil {
		t.Fatalf("version 1 after a refusal: %v", err)
	}
	if silence, silent := httpx.Unanswered(ctx); silent {
		t.Errorf("the source is reported silent: %+v", silence)
	}
	fake.Advance(21 * time.Minute)
	if _, _, err := c.RankedSeries(ctx, "Night Harbor", 1); err != nil {
		t.Errorf("after Retry-After: %v", err)
	}
}
