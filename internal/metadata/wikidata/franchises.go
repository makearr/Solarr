package wikidata

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/platform/httpx"
)

// sparqlEndpoint is Wikidata's query service, a separate host from the entity API.
const sparqlEndpoint = "https://query.wikidata.org/sparql"

var qidPattern = regexp.MustCompile(`^Q[0-9]{1,12}$`)

// FranchiseSeries is one television series of a franchise, by the ids other providers know it by.
type FranchiseSeries struct {
	QID, Label string
	TVDB, TMDB int64
	Year       int
}

// Franchise is the media franchise Wikidata puts a series in. Named when the item is a franchise ("part of the series",
// "media franchise"), not a series the series is tied to by a spin-off or a sequel claim.
type Franchise struct {
	QID, Label string
	Named      bool
	// Parents are the franchises this one is part of: a phase of a cinematic universe.
	Parents []string
}

// sparqlRow is one row of an answer by variable name; a variable without a value is absent.
type sparqlRow map[string]sparqlValue

type sparqlValue struct {
	Value string `json:"value"`
}

type sparqlResponse struct {
	Results struct {
		Bindings []sparqlRow `json:"bindings"`
	} `json:"results"`
}

func (f Fetcher) sparql(ctx context.Context, query string) ([]sparqlRow, error) {
	address := sparqlEndpoint + "?" + url.Values{"query": {query}, "format": {"json"}}.Encode()
	for attempt := 0; ; attempt++ {
		var answer sparqlResponse
		err := getJSON(ctx, f.wikidataClient, address, &answer)
		if err == nil {
			return answer.Results.Bindings, nil
		}
		// An overloaded query service answers 502 or 429 for a while; a pause and another try usually gets through.
		var refused *httpx.StatusError
		if attempt >= len(sparqlRetryWaits) || !errors.As(err, &refused) || refused.Class != httpx.ClassRetryable || f.clock == nil {
			return nil, fmt.Errorf("wikidata: sparql: %w", err)
		}
		if err := f.clock.Sleep(ctx, sparqlRetryWaits[attempt]); err != nil {
			return nil, fmt.Errorf("wikidata: sparql: %w", err)
		}
	}
}

// sparqlRetryWaits are the pauses before each further try of a query the service refused while overloaded.
var sparqlRetryWaits = []time.Duration{5 * time.Second, 15 * time.Second, 30 * time.Second}

// addFranchise lists the franchise a row names once, with every parent its rows carry; the index is where it stands, -1 when
// the row names none.
func addFranchise(list []Franchise, row sparqlRow) ([]Franchise, int) {
	qid := qidOf(row["f"].Value)
	if !qidPattern.MatchString(qid) {
		return list, -1
	}
	index := slices.IndexFunc(list, func(franchise Franchise) bool { return franchise.QID == qid })
	if index < 0 {
		list = append(list, Franchise{QID: qid, Label: row["fLabel"].Value, Named: true})
		index = len(list) - 1
	}
	if parent := qidOf(row["parent"].Value); qidPattern.MatchString(parent) && !slices.Contains(list[index].Parents, parent) {
		list[index].Parents = append(list[index].Parents, parent)
	}
	return list, index
}

func qidOf(entityURL string) string { return entityURL[strings.LastIndex(entityURL, "/")+1:] }
