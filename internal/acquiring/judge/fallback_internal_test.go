package judge

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/identify/model"
)

// countingSearcher answers every request with pageSize releases of its own and notes what it was asked.
type countingSearcher struct {
	indexer.Driver
	pageSize int
	asked    []string
}

func (s *countingSearcher) Search(_ context.Context, request indexer.SearchRequest) ([]indexer.RawItem, error) {
	s.asked = append(s.asked, request.Query)
	raws := make([]indexer.RawItem, s.pageSize)
	for index := range raws {
		raws[index] = indexer.RawItem{GUID: fmt.Sprint(request.Query, request.Offset, index)}
	}
	return raws, nil
}

// The second attempt reads what is already listed first, and asks at most one request per query and page of an indexer.
func TestFallBackRequestsPerIndexer(t *testing.T) {
	wider := []Query{{Function: "search", Text: "alpha"}, {Function: "search", Text: "beta"}, {Function: "search", Text: "gamma"}}
	take := func(raws []indexer.RawItem, conn Conn) []Find {
		var finds []Find
		for _, raw := range raws {
			if raw.Title == "listed" {
				finds = append(finds, Find{Conn: conn, Raw: raw, Decision: model.Decision{Outcome: model.OutcomeAccept}})
			}
		}
		return finds
	}
	for name, test := range map[string]struct {
		id       int64
		listed   []indexer.RawItem
		pageSize int
		want     []string
	}{
		"a listed release is enough": {id: 9101, listed: []indexer.RawItem{{Title: "listed"}}},
		"one request for each query": {id: 9102, pageSize: 1, want: []string{"alpha", "beta", "gamma"}},
		"full pages stop at the limit": {id: 9103, pageSize: resultLimit, want: []string{
			"alpha", "alpha", "alpha", "beta", "beta", "beta", "gamma", "gamma", "gamma",
		}},
	} {
		healthy := &countingSearcher{pageSize: test.pageSize}
		broken := &countingSearcher{pageSize: test.pageSize}
		conns := []Conn{{ID: test.id, Client: healthy}, {ID: test.id + 100, Client: broken}}
		walk := TierWalk{IndexerErrors: []IndexerError{{IndexerID: test.id + 100}}}
		pipeline := Pipeline{Deadline: time.Second, Fallback: &Fallback{Queries: wider, Evaluate: take}}
		read := func(conn Conn, raws []indexer.RawItem) ([]Find, error) { return take(raws, conn), nil }
		if err := pipeline.fallBack(t.Context(), conns, map[int64][]indexer.RawItem{test.id: test.listed}, &walk, read); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(healthy.asked, test.want) || len(broken.asked) != 0 {
			t.Errorf("%s: asked %v, want %v; the failed indexer was asked %d times", name, healthy.asked, test.want, len(broken.asked))
		}
	}
}
