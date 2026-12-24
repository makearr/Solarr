package audible_test

import (
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/metadata/audible"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

type answer struct {
	bodies map[string]string
	asked  []string
}

func (a *answer) RoundTrip(request *http.Request) (*http.Response, error) {
	a.asked = append(a.asked, request.URL.String())
	status, body := http.StatusNotFound, `{"error":"not found"}`
	if found, ok := a.bodies[request.URL.Host+request.URL.Path]; ok {
		status, body = http.StatusOK, found
	}
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
}

func client(t *testing.T, transport http.RoundTripper, region string) audible.Client {
	t.Helper()
	fake := clock.NewFakeAtEpoch()
	http := httpx.NewClient(fake, httpx.NewGuard(nil, nil, nil),
		httpx.NewLimiter(fake, httpx.Config{Defaults: httpx.Limits{}}, httpx.NoJitter),
		httpx.NewBreaker(fake, httpx.BreakerConfig{FailureThreshold: 100, Cooldown: time.Minute}),
		httpx.ClientConfig{Provider: "audible", UserAgent: "test", Transport: transport})
	return audible.New(http, http, func() string { return region })
}

func TestBookReadsNarratorsSeriesAndRuntime(t *testing.T) {
	transport := &answer{bodies: map[string]string{"api.audnex.us/books/B000000001": `{"asin":"B000000001","title":"The Lantern Keeper",
		"authors":[{"asin":"B00AUTHOR1","name":"Mara Quell"}],"narrators":[{"name":"Tobin Reyes"}],"publisherName":"Northlight Audio",
		"summary":"<p>A keeper of lanterns.</p>","releaseDate":"2015-03-02T00:00:00.000Z","runtimeLengthMin":612,"formatType":"unabridged",
		"seriesPrimary":{"asin":"B0SERIES01","name":"The Lantern Cycle","position":"1"},"language":"english",
		"genres":[{"asin":"1","name":"Fantasy","type":"genre"},{"asin":"2","name":"Epic","type":"tag"}]}`}}
	book, err := client(t, transport, "uk").Book(t.Context(), "b000000001")
	if err != nil {
		t.Fatal(err)
	}
	if book.Narrators[0].Name != "Tobin Reyes" || book.SeriesPrimary.Position != "1" || book.RuntimeLengthMin != 612 || book.Year() != 2015 || book.Abridged() {
		t.Errorf("book = %+v", book)
	}
	if !strings.Contains(transport.asked[0], "region=uk") {
		t.Errorf("asked %s", transport.asked[0])
	}
}

func TestSearchAsksTheRegionsStoreAndTakesTheLargestCover(t *testing.T) {
	transport := &answer{bodies: map[string]string{"api.audible.de/1.0/catalog/products": `{"products":[{"asin":"B000000001","title":"The Lantern Keeper",
		"authors":[{"name":"Mara Quell"}],"release_date":"2015-03-02","runtime_length_min":612,
		"product_images":{"500":"https://m.media-amazon.com/500.jpg","1024":"https://m.media-amazon.com/1024.jpg"},
		"series":[{"asin":"B0SERIES01","title":"The Lantern Cycle","sequence":"1"}]}]}`}}
	found, err := client(t, transport, "de").Search(t.Context(), "The Lantern Keeper", "Mara Quell", 5)
	if err != nil || len(found) != 1 {
		t.Fatalf("found %+v, %v", found, err)
	}
	if found[0].Cover() != "https://m.media-amazon.com/1024.jpg" || found[0].Year() != 2015 || found[0].Series[0].Sequence != "1" {
		t.Errorf("product = %+v", found[0])
	}
	if asked := transport.asked[0]; !strings.Contains(asked, "author=Mara+Quell") || !strings.Contains(asked, "num_results=5") {
		t.Errorf("asked %s", asked)
	}
}

func TestAnUnknownRegionIsTheUSStoreAndAMalformedASINIsNotAsked(t *testing.T) {
	transport := &answer{}
	if _, err := client(t, transport, "xx").Search(t.Context(), "Anything", "", 0); err == nil || !errors.Is(err, audible.ErrNotFound) {
		t.Errorf("err = %v", err)
	}
	if !strings.HasPrefix(transport.asked[0], "https://api.audible.com/") {
		t.Errorf("asked %s", transport.asked[0])
	}
	if _, err := client(t, transport, "").Book(t.Context(), "../x"); !errors.Is(err, audible.ErrNotFound) || len(transport.asked) != 1 {
		t.Errorf("a malformed ASIN was asked: %v", transport.asked)
	}
}

func TestBookFallsBackToAnotherStoresCatalogWhenAudnexusHasNoRecord(t *testing.T) {
	transport := &answer{bodies: map[string]string{"api.audible.de/1.0/catalog/products/B000000002": `{"product":{"asin":"B000000002","title":"Episode One",
		"release_date":"2024-02-29","runtime_length_min":30,"language":"german","merchandising_summary":"Hello.",
		"product_images":{"500":"https://m.media-amazon.com/500.jpg"}}}`}}
	book, err := client(t, transport, "us").Book(t.Context(), "B000000002")
	if err != nil {
		t.Fatal(err)
	}
	if book.Title != "Episode One" || book.Year() != 2024 || book.RuntimeLengthMin != 30 || book.Image != "https://m.media-amazon.com/500.jpg" {
		t.Errorf("book = %+v", book)
	}
	if _, err := client(t, &answer{}, "us").Book(t.Context(), "B000000003"); !errors.Is(err, audible.ErrNotFound) {
		t.Errorf("unlisted ASIN err = %v", err)
	}
}

// The store ranks a series' later books above the one named; the exact title leads and the rest keep their order.
func TestSearchPutsTheExactTitleFirst(t *testing.T) {
	transport := &answer{bodies: map[string]string{"api.audible.com/1.0/catalog/products": `{"products":[
		{"asin":"B000000002","title":"Lantern Keeper Returns"},{"asin":"B000000003","title":"Lantern Road"},{"asin":"B000000001","title":"The Lantern Keeper"}]}`}}
	found, err := client(t, transport, "us").Search(t.Context(), "the lantern keeper", "Mara Quell", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 3 || found[0].ASIN != "B000000001" || found[1].ASIN != "B000000002" || found[2].ASIN != "B000000003" {
		t.Errorf("found = %+v, want the exact title first and the rest in order", found)
	}
}

func TestCreditsSplitsTranslatorsFromAuthors(t *testing.T) {
	product := audible.Product{Authors: []audible.Person{{Name: "Mara Quell"}, {Name: "Tobin Reyes"}, {Name: "Ilse Varga - translator"}}}
	authors, translators := product.Credits()
	if !slices.Equal(authors, []string{"Mara Quell", "Tobin Reyes"}) || !slices.Equal(translators, []string{"Ilse Varga"}) {
		t.Errorf("authors %v, translators %v", authors, translators)
	}
}

func TestChartAsksTheZeroBasedPageInTheOrderingAndReadsTheRating(t *testing.T) {
	transport := &answer{bodies: map[string]string{"api.audible.com/1.0/catalog/products": `{"products":[{"asin":"B000000002","title":"Moss and Lantern",
		"rating":{"overall_distribution":{"average_rating":4.5,"num_ratings":321}}}]}`}}
	found, more, err := client(t, transport, "us").Chart(t.Context(), audible.SortAverageRating, 3)
	if err != nil || more || len(found) != 1 {
		t.Fatalf("found %+v more %v, %v", found, more, err)
	}
	if got := found[0].Rating.Distribution; got.Average != 4.5 || got.Count != 321 {
		t.Errorf("rating = %+v", got)
	}
	if asked := transport.asked[0]; !strings.Contains(asked, "products_sort_by=AvgRating") || !strings.Contains(asked, "page=2") || !strings.Contains(asked, "rating") {
		t.Errorf("asked %s", asked)
	}
}

func TestAuthorProductsKeepsOnlyTitlesCreditingTheAuthor(t *testing.T) {
	transport := &answer{bodies: map[string]string{"api.audible.com/1.0/catalog/products": `{"products":[
		{"asin":"B000000001","title":"The Lantern Keeper","authors":[{"asin":"B00AUTHOR1","name":"Mara Quell"}]},
		{"asin":"B000000002","title":"A Namesake","authors":[{"asin":"B00AUTHOR2","name":"Mara Quellen"}]},
		{"asin":"B000000003","title":"Shared Shelf","authors":[{"asin":"B00AUTHOR3","name":"Other Name"},{"asin":"B00AUTHOR1","name":"mara quell"}]}]}`}}
	got, err := client(t, transport, "us").AuthorProducts(t.Context(), "Mara Quell", 10)
	if err != nil {
		t.Fatal(err)
	}
	var asins []string
	for _, product := range got {
		asins = append(asins, product.ASIN)
	}
	if !slices.Equal(asins, []string{"B000000001", "B000000003"}) {
		t.Errorf("asins = %v, want the two titles crediting the author", asins)
	}
	if !strings.Contains(transport.asked[0], "author=Mara+Quell") || strings.Contains(transport.asked[0], "title=") {
		t.Errorf("asked %s, want an author-only query", transport.asked[0])
	}
}

// down answers every request with one status.
type down int

func (d down) RoundTrip(request *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: int(d), Header: make(http.Header), Body: io.NopCloser(strings.NewReader("{}")), Request: request}, nil
}

func TestBookTellsAStoreThatFailedFromABookNoStoreHas(t *testing.T) {
	if _, err := client(t, down(http.StatusForbidden), "us").Book(t.Context(), "B000000001"); err == nil || errors.Is(err, audible.ErrNotFound) {
		t.Errorf("refused: err = %v, want the failure", err)
	}
	if _, err := client(t, down(http.StatusNotFound), "us").Book(t.Context(), "B000000001"); !errors.Is(err, audible.ErrNotFound) {
		t.Errorf("unknown: err = %v, want ErrNotFound", err)
	}
}

// hosts answers each host with its own status.
type hosts map[string]int

func (h hosts) RoundTrip(request *http.Request) (*http.Response, error) {
	status := http.StatusNotFound
	if own, ok := h[request.URL.Host]; ok {
		status = own
	}
	return down(status).RoundTrip(request)
}

func TestBookUnknownToOneSourceWhileTheStoreFailsIsNotCalledUnknown(t *testing.T) {
	if _, err := client(t, hosts{"api.audible.com": http.StatusForbidden}, "us").Book(t.Context(), "B000000001"); err == nil || errors.Is(err, audible.ErrNotFound) {
		t.Errorf("err = %v, want the store's failure", err)
	}
}
