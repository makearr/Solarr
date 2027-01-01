package gcd_test

import (
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/metadata/gcd"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

type answer struct{}

func (answer) RoundTrip(request *http.Request) (*http.Response, error) {
	body := `{"detail":"Not found."}`
	switch request.URL.Path + "?" + request.URL.Query().Get("search") + request.URL.Query().Get("series") {
	case "/api/v2/series/?Night Harbor":
		body = `{"count":2,"next":"https://www.comics.org/api/v2/series/?page=2","previous":null,"results":[
		 {"id":500,"name":"Night Harbor","country":"us","language":"en","year_began":2019,"year_ended":2021,"issue_count":2,
		  "publishing_format":"was limited series","publisher":{"id":9,"name":"Acme Press"}}]}`
	case "/api/v2/series/500/?":
		body = `{"id":500,"name":"Night Harbor","year_began":2019,"year_ended":null,"publisher":{"id":9,"name":"Acme Press"}}`
	case "/api/v2/issues/?500":
		body = `{"count":2,"next":null,"results":[{"id":7001,"number":"1","title":"Dawn","key_date":"2019-06-00","on_sale_date":"2019-04-10",
		 "page_count":"32.000","rating":"Teen","variant_of":null},{"id":7002,"number":" 1","page_count":null,"variant_of":7001}]}`
	}
	return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
}

func newClient() gcd.Client {
	fake := clock.NewFakeAtEpoch()
	return gcd.New(httpx.NewClient(fake, httpx.NewGuard(nil, nil, nil), httpx.NewLimiter(fake, httpx.Config{Defaults: httpx.Limits{}}, httpx.NoJitter),
		httpx.NewBreaker(fake, httpx.BreakerConfig{FailureThreshold: 100, Cooldown: time.Minute}), httpx.ClientConfig{Provider: "gcd", UserAgent: "test", Transport: answer{}}))
}

func TestSearchSeriesAndIssues(t *testing.T) {
	c := newClient()
	series, more, err := c.SearchSeries(t.Context(), "Night Harbor", 1)
	want := []gcd.Series{{ID: 500, Name: "Night Harbor", Country: "us", Language: "en", YearBegan: 2019, YearEnded: 2021, Publisher: "Acme Press", IssueCount: 2, Format: "was limited series"}}
	if err != nil || !more || !reflect.DeepEqual(series, want) {
		t.Fatalf("series = %+v more=%v err=%v", series, more, err)
	}
	one, err := c.Series(t.Context(), 500)
	if err != nil || one != (gcd.Series{ID: 500, Name: "Night Harbor", YearBegan: 2019, Publisher: "Acme Press"}) {
		t.Fatalf("series = %+v, %v", one, err)
	}
	issues, more, err := c.Issues(t.Context(), 500, 1)
	wantIssues := []gcd.Issue{
		{ID: 7001, Number: "1", Title: "Dawn", KeyDate: "2019-06-00", OnSaleDate: "2019-04-10", Pages: 32, Rating: "Teen"},
		{ID: 7002, Number: "1", VariantOfID: 7001},
	}
	if err != nil || more || !reflect.DeepEqual(issues, wantIssues) {
		t.Fatalf("issues = %+v more=%v err=%v", issues, more, err)
	}
	if _, err := c.Series(t.Context(), 1); !errors.Is(err, gcd.ErrNotFound) {
		t.Errorf("err = %v; want ErrNotFound", err)
	}
}
