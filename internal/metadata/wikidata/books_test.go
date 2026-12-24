package wikidata_test

import (
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/metadata/wikidata"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// bookTransport answers a facts query for one novel, part of a numbered series, and the entity API with no articles.
type bookTransport struct{ query string }

func (b *bookTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	body := `{"entities":{}}`
	if query := request.URL.Query().Get("query"); query != "" {
		b.query = query
		body = `{"results":{"bindings":[{"id":{"value":"OL1001W"},"item":{"value":"http://www.wikidata.org/entity/Q500"},
		  "openLibraryID":{"value":"OL1001W"},"goodreadsID":{"value":"77"},"isbnID":{"value":"978-0-00-000000-2"},
		  "makers":{"value":"Mara Quell"},"first":{"value":"1987-05-01T00:00:00Z"},
		  "series":{"value":"http://www.wikidata.org/entity/Q600|The Lantern Cycle|1"}}]}}`
	}
	return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
}

func TestABooksFactsCarryItsIDsAuthorsAndPlaceInItsSeries(t *testing.T) {
	transport := &bookTransport{}
	paced := clock.NewFakeAtEpoch()
	fetcher := wikidata.New(wikidata.Config{WikidataClient: newTestClient(t, transport, "wikidata"), WikipediaClient: newTestClient(t, transport, "wikipedia"), Clock: paced})
	cache := wikidata.NewCached(fetcher, paced, time.Hour)

	facts, err := cache.FactsOf(t.Context(), wikidata.FactBook, []string{"OL1001W"})
	if err != nil {
		t.Fatal(err)
	}
	book := facts["OL1001W"]
	if !reflect.DeepEqual(book.Series, &wikidata.SeriesPlace{QID: "Q600", Name: "The Lantern Cycle", Position: "1"}) ||
		!reflect.DeepEqual(book.Makers, []string{"Mara Quell"}) || book.Date != "1987-05-01" {
		t.Errorf("facts = %+v", book)
	}
	if !strings.Contains(transport.query, "wdt:P648 ?id") {
		t.Errorf("the book was not found by its Open Library id: %s", transport.query)
	}
	ids, found, err := cache.BookIDs(t.Context(), "OL1001W")
	want := wikidata.WorkIDs{QID: "Q500", OpenLibrary: "OL1001W", Goodreads: "77", ISBN: "9780000000002"}
	if err != nil || !found || !reflect.DeepEqual(ids, want) {
		t.Errorf("ids = %+v, %v, %v; want %+v", ids, found, err, want)
	}
}

func TestAMalformedIDIsLeftOutOfTheBatchNotSentToFailIt(t *testing.T) {
	transport := &bookTransport{}
	paced := clock.NewFakeAtEpoch()
	fetcher := wikidata.New(wikidata.Config{WikidataClient: newTestClient(t, transport, "wikidata"), WikipediaClient: newTestClient(t, transport, "wikipedia"), Clock: paced})

	if _, err := fetcher.FactsOf(t.Context(), wikidata.FactBook, []string{"OL1001W", "OL1\x7f2W", "not an id"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(transport.query, `VALUES ?id { "OL1001W" }`) {
		t.Errorf("query = %s, want only the well-formed id", transport.query)
	}
}

func TestAMalformedIDOfAnyKindIsLeftOutOfTheBatch(t *testing.T) {
	cases := []struct {
		kind wikidata.FactKind
		good string
		bad  string
	}{
		{wikidata.FactFilm, "603", "60\x7f3"},
		{wikidata.FactSeries, "1396", "13x96"},
		{wikidata.FactAlbum, "b3e5ea9f-47b6-45ed-8cbb-8a82580526c9", "9546cacb\x7f-d515"},
	}
	for _, c := range cases {
		transport := &bookTransport{}
		fetcher := wikidata.New(wikidata.Config{WikidataClient: newTestClient(t, transport, "wikidata"), WikipediaClient: newTestClient(t, transport, "wikipedia"), Clock: clock.NewFakeAtEpoch()})
		if _, err := fetcher.FactsOf(t.Context(), c.kind, []string{c.good, c.bad}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(transport.query, `{ "`+c.good+`" }`) {
			t.Errorf("kind %v: query = %s, want only the well-formed id", c.kind, transport.query)
		}
	}
}

// isbnTransport answers an ISBN lookup with the rows it is given and keeps the query.
type isbnTransport struct {
	rows  string
	query string
}

func (i *isbnTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	i.query = request.URL.Query().Get("query")
	body := `{"results":{"bindings":[` + i.rows + `]}}`
	return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
}

func TestABookIsFoundByItsISBNAsTheWorkItsEditionStandsFor(t *testing.T) {
	const edition = `{"item":{"value":"http://www.wikidata.org/entity/Q10"},"work":{"value":"http://www.wikidata.org/entity/Q500"},"workOpenLibrary":{"value":"OL1001W"}}`
	transport := &isbnTransport{rows: edition}
	paced := clock.NewFakeAtEpoch()
	fetcher := wikidata.New(wikidata.Config{WikidataClient: newTestClient(t, transport, "wikidata"), WikipediaClient: newTestClient(t, transport, "wikipedia"), Clock: paced})
	cache := wikidata.NewCached(fetcher, paced, time.Hour)

	ids, found, err := cache.BookIDsByISBN(t.Context(), "978-0-00-000000-2")
	if want := (wikidata.WorkIDs{QID: "Q500", OpenLibrary: "OL1001W"}); err != nil || !found || !reflect.DeepEqual(ids, want) {
		t.Errorf("ids = %+v, %v, %v; want %+v", ids, found, err, want)
	}
	if !strings.Contains(transport.query, `"9780000000002" "978-0-0-0000000-2"`) || !strings.Contains(transport.query, `"978-0-00-000000-2"`) || !strings.Contains(transport.query, "wdt:P212 ?isbn") {
		t.Errorf("query = %s", transport.query)
	}
	transport.query = ""
	if _, found, _ = cache.BookIDsByISBN(t.Context(), "9780000000002"); !found || transport.query != "" {
		t.Errorf("the second ask should come from the cache: found %v, query %q", found, transport.query)
	}
	if _, found, err = cache.BookIDsByISBN(t.Context(), "not an isbn"); found || err != nil || transport.query != "" {
		t.Errorf("a malformed ISBN must not reach a query: %v %v %q", found, err, transport.query)
	}
	transport.rows = `{"item":{"value":"http://www.wikidata.org/entity/Q10"}},{"item":{"value":"http://www.wikidata.org/entity/Q11"}}`
	if _, found, _ = cache.BookIDsByISBN(t.Context(), "0306406152"); found {
		t.Error("an ISBN two items claim says nothing")
	}
}
