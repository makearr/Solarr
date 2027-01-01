package judge

import (
	"reflect"
	"testing"
)

func TestTextQueriesAreAlsoAskedWithoutMarks(t *testing.T) {
	got := withPlainSpellings([][]Query{
		{{Function: "search", Text: "Café Brødre 2003"}, {Function: "search", Text: "Plain Title"}, {Function: "tvsearch", Extra: map[string]string{"tvdbid": "1"}}},
		{{Function: "search", Text: "Vörnü: Best"}, {Function: "search", Text: "Vornu Best"}},
		{{Function: "search", Text: "がんばれ Йод"}},
	})
	want := [][]Query{
		{{Function: "search", Text: "Café Brødre 2003"}, {Function: "search", Text: "Plain Title"}, {Function: "tvsearch", Extra: map[string]string{"tvdbid": "1"}}, {Function: "search", Text: "Cafe Brodre 2003"}},
		{{Function: "search", Text: "Vörnü: Best"}, {Function: "search", Text: "Vornu Best"}},
		{{Function: "search", Text: "がんばれ Йод"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("queries = %+v, want %+v", got, want)
	}
}
