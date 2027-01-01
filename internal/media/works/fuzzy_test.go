package works_test

import (
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/media/works"
)

func TestWiderQueriesAreFewAndNew(t *testing.T) {
	asked := [][]judge.Query{{{Function: "search", Text: "Amber Harbour Night Ferry"}}}
	queries := works.WiderQueries([]string{"Amber Harbour: Night Ferry", "The Long Lantern Procession of Ebbing Tides", "Zed", "Quiet Orchard Ledger"}, asked)
	var texts []string
	for _, query := range queries {
		texts = append(texts, query.Text)
	}
	want := []string{"Amber Harbour", "The Long Lantern Procession of Ebbing Tides", "Quiet Orchard Ledger"}
	if !slices.Equal(texts, want) {
		t.Errorf("queries = %q, want %q", texts, want)
	}
}
