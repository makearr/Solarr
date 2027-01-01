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
	// password is what the account "reader" is taken with; asked are the accounts the requests named.
	password string
	asked    []string
}

func (s *site) RoundTrip(request *http.Request) (*http.Response, error) {
	path := request.URL.Path
	s.paths = append(s.paths, path)
	status, header := http.StatusOK, make(http.Header)
	body := `{"detail":"Not found."}`
	user, password, _ := request.BasicAuth()
	s.asked = append(s.asked, user)
	switch {
	case user != "" && password != s.password:
		status, body = http.StatusUnauthorized, `{"detail":"Invalid username/password."}`
	case path == "/api/v2/publishers/":
		body = `{"next":null,"results":[]}`
	case path == "/api/v2/issues/" && request.URL.Query().Get("on_sale_iso_week") != "":
		// Recorded from comics.org, trimmed and renamed.
		body = `{"count":2,"next":null,"previous":null,"results":[{"id":9001,"series":{"id":600,"name":"Harbour Lights"},"number":"1","title":"",
		 "publication_date":"March 2027","key_date":"2027-03-00","on_sale_date":"2027-01-06","price":"4.99 USD","page_count":"36.000",
		 "indicia_publisher":{"id":401,"name":"Acme Worldwide Inc."},"brand_emblems":[{"id":52,"name":"Acme Noir [in a box]"}],"variant_of":null,"cover_url":""},
		 {"id":9002,"series":{"id":601,"name":"Salt Road Omnibus"},"number":"3","title":"","on_sale_date":"2027-01-06","page_count":null,
		 "indicia_publisher":null,"brand_emblems":[],"variant_of":null,"cover_url":""}]}`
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
		 "year_began":2019,"year_ended":2021,"publishing_format":"was limited series","binding":"saddle-stitched","publisher":"https://www.comics.org/api/publisher/9/?format=json",
		 "active_issues":["https://www.comics.org/api/issue/7001/?format=json","https://www.comics.org/api/issue/7002/?format=json","https://www.comics.org/api/issue/7003/?format=json"],
		 "issue_descriptors":["1 - Dawn [First Printing]","1 - Dawn [Second Printing]","2"]}]}`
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

func newClient(account ...string) (gcd.Client, *site, *clock.Fake) {
	fake, web := clock.NewFakeAtEpoch(), &site{}
	limiter := httpx.NewLimiter(fake, httpx.Config{}, httpx.NoJitter)
	breaker := httpx.NewBreaker(fake, httpx.BreakerConfig{FailureThreshold: 100, Cooldown: time.Minute})
	client := func(name string) *httpx.Client {
		return httpx.NewClient(fake, httpx.NewGuard(nil, nil, nil), limiter, breaker, httpx.ClientConfig{Provider: name, UserAgent: "test", Transport: web})
	}
	key := func() string { return strings.Join(account, "") }
	return gcd.New(client("gcd"), client("gcd-v2"), gcd.NewBudget(fake), key), web, fake
}

var harbor = gcd.Series{ID: 500, Name: "Night Harbor", Country: "us", Language: "en", YearBegan: 2019, YearEnded: 2021, Format: "was limited series"}

func person(ctx context.Context) context.Context { return httpx.WithPriority(ctx, httpx.PriorityUser) }

func TestVersion1SearchCountsEachNumberOnce(t *testing.T) {
	c, _, _ := newClient()
	series, more, err := c.SearchSeries(t.Context(), "Night Harbor", 1)
	want := harbor
	want.Binding = "saddle-stitched"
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
// page is a page never asked before, which no kept answer covers.
var page int

func spend(ctx context.Context, c gcd.Client) (answered int) {
	for range 40 {
		page++
		if _, _, err := c.Issues(ctx, 500, page); err != nil {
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
	if _, _, err := c.RankedSeries(ctx, "Night Harbor", 1); !errors.Is(err, gcd.ErrSpent) {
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

func TestAWeeksReleasesAreReadWithTheirPublisherAndBrands(t *testing.T) {
	client, _, _ := newClient()
	got, err := client.Releases(t.Context(), 2027, 1)
	want := []gcd.Release{
		{IssueID: 9001, SeriesID: 600, SeriesName: "Harbour Lights", Number: "1", OnSale: "2027-01-06", Publisher: "Acme Worldwide Inc.", Brands: []string{"Acme Noir [in a box]"}},
		{IssueID: 9002, SeriesID: 601, SeriesName: "Salt Road Omnibus", Number: "3", OnSale: "2027-01-06"},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("releases = %+v, %v", got, err)
	}
}

func TestAnAccountAsksPastTheAnonymousHourlyBudget(t *testing.T) {
	client, web, _ := newClient("reader:secret")
	web.password = "secret"
	for n := range 40 {
		if _, _, err := client.RankedSeries(person(t.Context()), "Night Harbor", n+1); err != nil {
			t.Fatal(err)
		}
	}
	if web.ranked() != 40 || web.asked[39] != "reader" {
		t.Fatalf("%d requests as %q", web.ranked(), web.asked[len(web.asked)-1])
	}
}

func TestARefusedAccountFallsBackToAnonymousAndThePingSaysSo(t *testing.T) {
	client, web, _ := newClient("reader:wrong")
	web.password = "secret"
	if err := client.Ping(t.Context()); !errors.Is(err, gcd.ErrRefused) {
		t.Fatalf("ping = %v", err)
	}
	client, web, fake := newClient("reader:wrong")
	web.password = "secret"
	for n := range 2 {
		if _, _, err := client.RankedSeries(person(t.Context()), "Night Harbor", n+1); err != nil {
			t.Fatal(err)
		}
		if _, err := client.Series(t.Context(), 500); err != nil {
			t.Fatal(err)
		}
	}
	// Refused once, then not asked with it again for an hour.
	if signed := len(web.asked) - len(slices.DeleteFunc(slices.Clone(web.asked), func(user string) bool { return user != "" })); signed != 1 {
		t.Fatalf("asked as the account %d times: %q", signed, web.asked)
	}
	fake.Advance(2 * time.Hour)
	web.password = "wrong"
	if _, _, err := client.RankedSeries(person(t.Context()), "Night Harbor", 3); err != nil || web.asked[len(web.asked)-1] != "reader" {
		t.Fatalf("not tried again: %v %q", err, web.asked)
	}
}

func TestVersion1HasItsOwnBudgetAndSaysWhenItMayBeAskedAgain(t *testing.T) {
	client, web, fake := newClient()
	scan, heard := httpx.Listen(t.Context())
	var err error
	asked := 0
	for ; err == nil; asked++ {
		_, _, err = client.SearchSeries(scan, "Night Harbor", asked+1)
	}
	until := fake.Now().Add(time.Hour)
	silence, silent := heard.Longest()
	if asked != 19 || !silent || silence != (httpx.Silence{Source: gcd.SourceName, Until: until}) {
		t.Fatalf("%d asked, silence %+v %v", asked, silence, silent)
	}
	// A person still has their share, and version 2 its own count.
	if _, _, err := client.SearchSeries(person(t.Context()), "Night Harbor", 99); err != nil {
		t.Errorf("a person's search: %v", err)
	}
	if _, _, err := client.RankedSeries(t.Context(), "Night Harbor", 1); err != nil {
		t.Errorf("version 2: %v", err)
	}
	if _, paused := client.Paused(); paused {
		t.Error("paused although version 2 may still be asked")
	}
	before := len(web.paths)
	if _, _, err := client.SearchSeries(t.Context(), "Night Harbor", 1); err != nil || len(web.paths) != before {
		t.Errorf("a kept answer asked again: %v", err)
	}
}
