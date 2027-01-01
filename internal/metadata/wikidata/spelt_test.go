package wikidata_test

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/metadata/wikidata"
)

type speltTransport struct{}

func (speltTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	body := `{"search":[{"label":"Lamp-Man","match":{"text":"lampman"}},{"label":"Lampmanning","match":{"text":"Lampmanning"}},
	 {"label":"Lamp-Man","match":{"text":"Lamp Man"}},
	 {"label":"GLOW7","match":{"text":"LAMPMAN"}}]}`
	return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
}

func TestOnlyItemsNamedByTheWordItselfAreSpellingsOfIt(t *testing.T) {
	fetcher := wikidata.New(wikidata.Config{WikidataClient: newTestClient(t, speltTransport{}, "wikidata"), WikipediaClient: newTestClient(t, speltTransport{}, "wikipedia")})
	names, err := fetcher.NamesSpelt(t.Context(), "Lampman")
	if err != nil || !slices.Equal(names, []string{"Lamp-Man"}) {
		t.Errorf("names = %q, %v", names, err)
	}
}
