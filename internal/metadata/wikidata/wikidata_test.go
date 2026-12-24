package wikidata_test

import (
	"errors"
	"io"
	"maps"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/metadata/wikidata"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

// fakeTransport answers canned responses keyed by the exact URL requested,
// same shape as internal/metadata/musicbrainz's own test fake.
type fakeTransport struct {
	responses map[string]fakeResponse
}

type fakeResponse struct {
	status int
	body   string
}

func (f *fakeTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	url := request.URL.String()
	response, known := f.responses[url]
	if !known {
		return nil, errors.New("fake: no response configured for " + url)
	}
	return &http.Response{
		StatusCode: response.status, Header: make(http.Header),
		Body: io.NopCloser(strings.NewReader(response.body)), Request: request,
	}, nil
}

func newTestClient(t *testing.T, transport http.RoundTripper, provider string) *httpx.Client {
	t.Helper()
	fake := clock.NewFakeAtEpoch()
	guard := httpx.NewGuard(nil, nil, nil)
	limiter := httpx.NewLimiter(fake, httpx.Config{Defaults: httpx.Limits{}}, httpx.NoJitter)
	breaker := httpx.NewBreaker(fake, httpx.BreakerConfig{FailureThreshold: 100, Cooldown: time.Minute})
	return httpx.NewClient(fake, guard, limiter, breaker, httpx.ClientConfig{
		Provider: provider, UserAgent: "test", Transport: transport,
	})
}

// The shape of a live wbgetentities answer: a P18 value is a plain Commons file name, other claims are objects.
const wikidataEntityBody = `{
  "entities": {
    "Q7001": {
      "descriptions": {"en": {"language": "en", "value": "English singer, pianist and songwriter (born 1950)"}},
      "sitelinks": {"enwiki": {"site": "enwiki", "title": "Vutu Doci", "badges": []}},
      "claims": {
        "P18": [{"mainsnak": {"datavalue": {"value": "Vutu Doci 1981.jpg", "type": "string"}}}],
        "P106": [{"mainsnak": {"datavalue": {"value": {"entity-type": "item", "numeric-id": 177220, "id": "Q177220"}, "type": "wikibase-entityid"}}}],
        "P569": [{"mainsnak": {"datavalue": {"value": {"time": "+1950-01-02T00:00:00Z", "precision": 11}, "type": "time"}}}]
      }
    }
  }
}`

const wikipediaSummaryBody = `{
  "extract": "Vutu Doci is an English singer, songwriter, musician, dancer and record producer."
}`

func TestBiography_ParsesTheRealFieldShapeAcrossBothHops(t *testing.T) {
	transport := &fakeTransport{responses: map[string]fakeResponse{
		"https://www.wikidata.org/w/api.php?action=wbgetentities&format=json&ids=Q7001&languages=en&props=descriptions%7Csitelinks%7Cclaims": {
			status: http.StatusOK, body: wikidataEntityBody,
		},
		"https://en.wikipedia.org/api/rest_v1/page/summary/Vutu_Doci": {
			status: http.StatusOK, body: wikipediaSummaryBody,
		},
	}}
	fetcher := wikidata.New(wikidata.Config{
		WikidataClient:  newTestClient(t, transport, "wikidata"),
		WikipediaClient: newTestClient(t, transport, "wikipedia"),
	})

	biography, err := fetcher.Biography(t.Context(), "Q7001")
	if err != nil {
		t.Fatalf("Biography: %v", err)
	}
	if biography.Description != "English singer, pianist and songwriter (born 1950)" {
		t.Errorf("Description = %q, want Wikidata's own short description", biography.Description)
	}
	if !strings.Contains(biography.Extract, "Vutu Doci is an English singer") {
		t.Errorf("Extract = %q, want the Wikipedia summary text", biography.Extract)
	}
	const wantImage = "https://commons.wikimedia.org/wiki/Special:FilePath/Vutu_Doci_1981.jpg?width=1000"
	if biography.ImageURL != wantImage {
		t.Errorf("ImageURL = %q, want %q", biography.ImageURL, wantImage)
	}
}

// No P18 claim at all: ImageURL stays empty, not an error -- most people
// simply have no Wikidata-recorded photo.
func TestBiography_NoImageClaimLeavesImageURLEmpty(t *testing.T) {
	entity := `{"entities":{"Q2":{"descriptions":{"en":{"language":"en","value":"a minor artist"}},"sitelinks":{},"claims":{}}}}`
	transport := &fakeTransport{responses: map[string]fakeResponse{
		"https://www.wikidata.org/w/api.php?action=wbgetentities&format=json&ids=Q2&languages=en&props=descriptions%7Csitelinks%7Cclaims": {
			status: http.StatusOK, body: entity,
		},
	}}
	fetcher := wikidata.New(wikidata.Config{
		WikidataClient: newTestClient(t, transport, "wikidata"), WikipediaClient: newTestClient(t, transport, "wikipedia"),
	})

	biography, err := fetcher.Biography(t.Context(), "Q2")
	if err != nil {
		t.Fatalf("Biography: %v", err)
	}
	if biography.ImageURL != "" {
		t.Errorf("ImageURL = %q, want empty with no P18 claim", biography.ImageURL)
	}
}

// A response over the size limit must be reported as ErrResponseTooLarge,
// not fed truncated to json.Unmarshal -- arrimport's own regression
// (16 MiB silently truncated a real 28 MiB response, todo 4.13), the same
// class of bug now guarded against here too.
func TestGetJSON_RefusesAResponseOverTheSizeLimit(t *testing.T) {
	oversized := "{" + strings.Repeat(" ", 8<<20) + "}"
	transport := &fakeTransport{responses: map[string]fakeResponse{
		"https://www.wikidata.org/w/api.php?action=wbgetentities&format=json&ids=Q7001&languages=en&props=descriptions%7Csitelinks%7Cclaims": {
			status: http.StatusOK, body: oversized,
		},
	}}
	fetcher := wikidata.New(wikidata.Config{
		WikidataClient: newTestClient(t, transport, "wikidata"), WikipediaClient: newTestClient(t, transport, "wikipedia"),
	})

	_, err := fetcher.Biography(t.Context(), "Q7001")
	if !errors.Is(err, wikidata.ErrResponseTooLarge) {
		t.Fatalf("err = %v, want it to wrap ErrResponseTooLarge", err)
	}
}

// A title with a space must become an underscore in the Wikipedia path
// segment (MediaWiki's own convention) -- "Vutu Doci" -> "Vutu_Doci", not a
// literal space or a %20.
func TestBiography_TitleWithSpacesBecomesUnderscoresInTheWikipediaPath(t *testing.T) {
	entity := `{"entities":{"Q1":{"descriptions":{},"sitelinks":{"enwiki":{"site":"enwiki","title":"Some Long Title","badges":[]}}}}}`
	transport := &fakeTransport{responses: map[string]fakeResponse{
		"https://www.wikidata.org/w/api.php?action=wbgetentities&format=json&ids=Q1&languages=en&props=descriptions%7Csitelinks%7Cclaims": {
			status: http.StatusOK, body: entity,
		},
		"https://en.wikipedia.org/api/rest_v1/page/summary/Some_Long_Title": {
			status: http.StatusOK, body: `{"extract": "found it"}`,
		},
	}}
	fetcher := wikidata.New(wikidata.Config{
		WikidataClient:  newTestClient(t, transport, "wikidata"),
		WikipediaClient: newTestClient(t, transport, "wikipedia"),
	})

	biography, err := fetcher.Biography(t.Context(), "Q1")
	if err != nil {
		t.Fatalf("Biography: %v", err)
	}
	if biography.Extract != "found it" {
		t.Errorf("Extract = %q, want the summary from the underscore-joined path", biography.Extract)
	}
}

// No English Wikipedia sitelink at all: the description alone is still a
// real answer, not an error.
func TestBiography_NoSitelinkStillAnswersTheDescription(t *testing.T) {
	entity := `{"entities":{"Q2":{"descriptions":{"en":{"language":"en","value":"a minor artist"}},"sitelinks":{}}}}`
	transport := &fakeTransport{responses: map[string]fakeResponse{
		"https://www.wikidata.org/w/api.php?action=wbgetentities&format=json&ids=Q2&languages=en&props=descriptions%7Csitelinks%7Cclaims": {
			status: http.StatusOK, body: entity,
		},
	}}
	fetcher := wikidata.New(wikidata.Config{
		WikidataClient: newTestClient(t, transport, "wikidata"), WikipediaClient: newTestClient(t, transport, "wikipedia"),
	})

	biography, err := fetcher.Biography(t.Context(), "Q2")
	if err != nil {
		t.Fatalf("Biography: %v", err)
	}
	if biography.Description != "a minor artist" || biography.Extract != "" {
		t.Errorf("Biography = %+v, want the description with no extract", biography)
	}
}

// A Wikipedia hiccup must not discard the description Wikidata already
// answered -- half an answer beats none.
func TestBiography_AFailedWikipediaFetchStillAnswersTheDescription(t *testing.T) {
	entity := `{"entities":{"Q7001":{"descriptions":{"en":{"language":"en","value":"English singer"}},"sitelinks":{"enwiki":{"site":"enwiki","title":"Vutu Doci","badges":[]}}}}}`
	transport := &fakeTransport{responses: map[string]fakeResponse{
		"https://www.wikidata.org/w/api.php?action=wbgetentities&format=json&ids=Q7001&languages=en&props=descriptions%7Csitelinks%7Cclaims": {
			status: http.StatusOK, body: entity,
		},
		// No entry for the Wikipedia summary URL -- the fake transport errors.
	}}
	fetcher := wikidata.New(wikidata.Config{
		WikidataClient: newTestClient(t, transport, "wikidata"), WikipediaClient: newTestClient(t, transport, "wikipedia"),
	})

	biography, err := fetcher.Biography(t.Context(), "Q7001")
	if err != nil {
		t.Fatalf("Biography: %v, want the description to still answer despite the Wikipedia failure", err)
	}
	if biography.Description != "English singer" {
		t.Errorf("Description = %q, want it despite the failed Wikipedia fetch", biography.Description)
	}
}

// Trimmed from a real live response for a well-formed but nonexistent QID.
func TestBiography_UnknownQIDErrors(t *testing.T) {
	transport := &fakeTransport{responses: map[string]fakeResponse{
		"https://www.wikidata.org/w/api.php?action=wbgetentities&format=json&ids=Q999&languages=en&props=descriptions%7Csitelinks%7Cclaims": {
			status: http.StatusOK, body: `{"entities":{"Q999":{"id":"Q999","missing":""}},"success":1}`,
		},
	}}
	fetcher := wikidata.New(wikidata.Config{
		WikidataClient: newTestClient(t, transport, "wikidata"), WikipediaClient: newTestClient(t, transport, "wikipedia"),
	})

	if _, err := fetcher.Biography(t.Context(), "Q999"); err == nil {
		t.Fatal("Biography succeeded for a QID Wikidata reports as missing")
	}
}

// countingTransport is fakeTransport that also counts requests per host.
type countingTransport struct {
	fakeTransport
	lock  sync.Mutex
	hosts map[string]int
}

func (c *countingTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	c.lock.Lock()
	c.hosts[request.URL.Host]++
	c.lock.Unlock()
	return c.fakeTransport.RoundTrip(request)
}

// A batch of albums costs one Wikidata request, not one each; a QID that does not exist is absent.
func TestBiographies_AskWikidataOnceForTheWholeBatch(t *testing.T) {
	entities := `{"entities":{
	  "Q7001": {"descriptions":{"en":{"value":"English singer"}},"sitelinks":{"enwiki":{"title":"Vutu Doci"}},"claims":{}},
	  "Q2": {"descriptions":{"en":{"value":"a minor artist"}},"sitelinks":{},"claims":{}},
	  "Q404": {"id":"Q404","missing":""}}}`
	transport := &countingTransport{hosts: map[string]int{}, fakeTransport: fakeTransport{responses: map[string]fakeResponse{
		"https://www.wikidata.org/w/api.php?action=wbgetentities&format=json&ids=Q7001%7CQ2%7CQ404&languages=en&props=descriptions%7Csitelinks%7Cclaims": {
			status: http.StatusOK, body: entities,
		},
		"https://en.wikipedia.org/api/rest_v1/page/summary/Vutu_Doci": {status: http.StatusOK, body: wikipediaSummaryBody},
	}}}
	fetcher := wikidata.New(wikidata.Config{
		WikidataClient: newTestClient(t, transport, "wikidata"), WikipediaClient: newTestClient(t, transport, "wikipedia"),
	})

	got, err := fetcher.Biographies(t.Context(), []string{"Q7001", "Q2", "Q7001", "Q404"})
	if err != nil {
		t.Fatalf("Biographies: %v", err)
	}
	want := map[string]wikidata.Biography{
		"Q7001": {Description: "English singer",
			Extract: "Vutu Doci is an English singer, songwriter, musician, dancer and record producer."},
		"Q2": {Description: "a minor artist"},
	}
	if !maps.Equal(got, want) {
		t.Errorf("Biographies = %+v, want %+v", got, want)
	}
	if want := map[string]int{"www.wikidata.org": 1, "en.wikipedia.org": 1}; !maps.Equal(transport.hosts, want) {
		t.Errorf("requests per host = %v, want %v", transport.hosts, want)
	}
}

func localizedFetcher(t *testing.T, transport http.RoundTripper, language string) wikidata.Fetcher {
	return wikidata.New(wikidata.Config{
		WikidataClient:  newTestClient(t, transport, "wikidata"),
		WikipediaClient: newTestClient(t, transport, "wikipedia"),
		Language:        func() string { return language },
	})
}

func TestBiography_AsksTheMetadataLanguagesWikipediaAndItsDescription(t *testing.T) {
	entity := `{"entities":{"Q1":{"descriptions":{"de":{"language":"de","value":"Beispielfilm"},"en":{"language":"en","value":"example film"}},
		"sitelinks":{"enwiki":{"title":"Example Film"},"dewiki":{"title":"Beispiel Film"}}}}}`
	transport := &fakeTransport{responses: map[string]fakeResponse{
		"https://www.wikidata.org/w/api.php?action=wbgetentities&format=json&ids=Q1&languages=de%7Cen&props=descriptions%7Csitelinks%7Cclaims": {status: http.StatusOK, body: entity},
		"https://de.wikipedia.org/api/rest_v1/page/summary/Beispiel_Film":                                                                      {status: http.StatusOK, body: `{"extract":"Ein Beispielfilm."}`},
	}}
	got, err := localizedFetcher(t, transport, "de").Biography(t.Context(), "Q1")
	if err != nil {
		t.Fatal(err)
	}
	if want := (wikidata.Biography{Description: "Beispielfilm", Extract: "Ein Beispielfilm."}); got != want {
		t.Errorf("Biography = %+v, want %+v", got, want)
	}
}

func TestBiography_FallsBackToEnglishWhereTheLanguageHasNoArticle(t *testing.T) {
	entity := `{"entities":{"Q1":{"descriptions":{"en":{"language":"en","value":"example film"}},"sitelinks":{"enwiki":{"title":"Example Film"}}}}}`
	transport := &fakeTransport{responses: map[string]fakeResponse{
		"https://www.wikidata.org/w/api.php?action=wbgetentities&format=json&ids=Q1&languages=de%7Cen&props=descriptions%7Csitelinks%7Cclaims": {status: http.StatusOK, body: entity},
		"https://en.wikipedia.org/api/rest_v1/page/summary/Example_Film":                                                                       {status: http.StatusOK, body: `{"extract":"An example film."}`},
	}}
	got, err := localizedFetcher(t, transport, "de").Biography(t.Context(), "Q1")
	if err != nil {
		t.Fatal(err)
	}
	if want := (wikidata.Biography{Description: "example film", Extract: "An example film."}); got != want {
		t.Errorf("Biography = %+v, want %+v", got, want)
	}
}

// batchTransport answers wbgetentities as Wikidata does: one id it does not take refuses the whole batch, inside a 200.
type batchTransport struct {
	refused string
	code    string
	asked   []string
}

func (b *batchTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	ids := request.URL.Query().Get("ids")
	b.asked = append(b.asked, ids)
	body := `{"entities":{"Q1":{"labels":{"en":{"value":"One"}}},"Q3":{"labels":{"en":{"value":"Three"}}}}}`
	if strings.Contains(ids, b.refused) {
		body = `{"error":{"code":"` + b.code + `","info":"refused","id":"` + b.refused + `"}}`
	}
	return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
}

func TestLabels_OneIDWikidataRefusesDoesNotEmptyTheBatch(t *testing.T) {
	transport := &batchTransport{refused: "Q99999999999", code: "no-such-entity"}
	fetcher := wikidata.New(wikidata.Config{WikidataClient: newTestClient(t, transport, "wikidata")})
	got, err := fetcher.Labels(t.Context(), []string{"Q1", "Q99999999999", "not-an-item", "Q3", "Q1"})
	if want := map[string]string{"Q1": "One", "Q3": "Three"}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Labels = %v, %v; want %v", got, err, want)
	}
	if want := []string{"Q1|Q99999999999|Q3", "Q1|Q3"}; !reflect.DeepEqual(transport.asked, want) {
		t.Errorf("asked %q, want %q", transport.asked, want)
	}
}

func TestLabels_AFailureInsideA200IsAnErrorNotAnUnknownItem(t *testing.T) {
	transport := &batchTransport{refused: "Q1", code: "internal_api_error"}
	fetcher := wikidata.New(wikidata.Config{WikidataClient: newTestClient(t, transport, "wikidata")})
	if got, err := fetcher.Labels(t.Context(), []string{"Q1"}); err == nil {
		t.Errorf("Labels = %v, want the failure", got)
	}
	if !wikidata.AnswerRefused([]byte(`{"error":{"code":"readonly"}}`)) || wikidata.AnswerRefused([]byte(`{"entities":{"Q1":{}}}`)) {
		t.Error("AnswerRefused does not tell a refusal from an answer")
	}
}

func TestMusicBrainzArtists_TakesThePreferredClaimAndNoDeprecatedOne(t *testing.T) {
	claims := func(rows string) string { return `{"claims":{"P434":[` + rows + `]}}` }
	claim := func(value, rank string) string {
		return `{"rank":"` + rank + `","mainsnak":{"datavalue":{"value":"` + value + `"}}}`
	}
	transport := &fixedTransport{body: `{"entities":{"Q1":` + claims(claim("old", "deprecated")+","+claim("first", "normal")+","+claim("best", "preferred")) +
		`,"Q2":` + claims(claim("old", "deprecated")+","+claim("first", "normal")+","+claim("second", "normal")) + `,"Q3":` + claims(claim("old", "deprecated")) + `}}`}
	got, err := fixedFetcher(t, transport).MusicBrainzArtists(t.Context(), []string{"Q1", "Q2", "Q3"})
	if want := map[string]string{"Q1": "best", "Q2": "first"}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("artists = %v, %v; want %v", got, err, want)
	}
}
