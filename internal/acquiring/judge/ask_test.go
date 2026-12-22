package judge_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/acquiring/judge"
)

type askedIndexer struct{ requests []indexer.SearchRequest }

func (a *askedIndexer) Search(_ context.Context, request indexer.SearchRequest) ([]indexer.RawItem, error) {
	a.requests = append(a.requests, request)
	return nil, nil
}

// An indexer whose caps list no such search is asked its text queries as a plain search, and its structured ones not at all.
func TestAskEveryIndexer_AsksPlainlyWhereCapsLackTheFunction(t *testing.T) {
	client := &askedIndexer{}
	queries := []judge.Query{
		{Function: "music", Extra: map[string]string{"artist": "Vela"}, Needs: []string{"artist"}},
		{Function: "music", Text: "Vela Tides"},
	}
	for id, test := range map[int64]struct {
		lacks []string
		want  []string
	}{
		901: {[]string{"music"}, []string{"search Vela Tides"}},
		902: {nil, []string{"music ", "music Vela Tides"}},
	} {
		client.requests = nil
		counted := 0
		conn := judge.Conn{ID: id, Client: client, Lacks: test.lacks, Counted: func(queries, _ int) { counted += queries }}
		if _, err := judge.AskEveryIndexer(t.Context(), []judge.Conn{conn}, queries, time.Minute); err != nil {
			t.Fatal(err)
		}
		if counted != len(test.want) {
			t.Errorf("lacks %v: counted %d requests, want %d", test.lacks, counted, len(test.want))
		}
		var asked []string
		for _, request := range client.requests {
			asked = append(asked, request.Function+" "+request.Query)
		}
		if !reflect.DeepEqual(asked, test.want) {
			t.Errorf("lacks %v: asked %q, want %q", test.lacks, asked, test.want)
		}
	}
}
