package book

import (
	"slices"
	"testing"
)

func TestQueries_AsksATranslatedTitleAndAPenNameWithTheAuthor(t *testing.T) {
	tiers := bookSpec{}.Queries(wanted{title: "Ember Roads", aliases: []string{"Glutwege"}, authors: []string{"Mara Quell"}, pennames: []string{"MARA QUELL", "Tobin Reyes"}})
	var got [][]string
	for _, tier := range tiers {
		var texts []string
		for _, query := range tier {
			if query.Function == "search" {
				texts = append(texts, query.Text)
			}
		}
		got = append(got, texts)
	}
	want := [][]string{nil, {"Mara Quell Ember Roads", "Tobin Reyes Ember Roads", "Mara Quell Glutwege"}, {"Ember Roads", "Glutwege"}}
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("queries = %q, want %q", got, want)
	}
}
