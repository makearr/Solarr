package library_test

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

func cand(id int64, name string, works []int64) library.MergeCandidate {
	return library.MergeCandidate{ID: id, Name: name, Works: works}
}

func TestPlanCollectionMerges(t *testing.T) {
	cases := []struct {
		name string
		in   []library.MergeCandidate
		want []library.CollectionMerge
	}{
		{"none", nil, nil},
		{"a subset merges into the larger whatever its name",
			[]library.MergeCandidate{cand(1, "Aladdin Collection", []int64{1, 2}), cand(2, "Disney Classics", []int64{1, 2, 3})},
			[]library.CollectionMerge{{Keep: 2, Drop: []int64{1}}}},
		{"one shared work is not enough for the loose rule",
			[]library.MergeCandidate{cand(1, "Home Alone", []int64{1, 2, 3}), cand(2, "Home Alone Collection", []int64{3, 4})},
			nil},
		{"six sharing four with eight and a similar name merge",
			[]library.MergeCandidate{cand(1, "Kung Fu Panda Collection", []int64{1, 2, 3, 4, 5, 6, 7, 8}), cand(2, "Kung Fu Panda", []int64{1, 2, 3, 4, 9, 10})},
			[]library.CollectionMerge{{Keep: 1, Drop: []int64{2}}}},
		{"the same overlap under an unrelated name stays apart",
			[]library.MergeCandidate{cand(1, "Kung Fu Panda Collection", []int64{1, 2, 3, 4, 5, 6, 7, 8}), cand(2, "Spy Kids", []int64{1, 2, 3, 4, 9, 10})},
			nil},
		{"too many works the larger lacks stays apart",
			[]library.MergeCandidate{cand(1, "G.I. Joe Collection", []int64{1, 2, 3, 4, 5, 6, 7, 8}), cand(2, "G.I. Joe", []int64{1, 2, 9, 10, 11})},
			nil},
		{"one missing work is always allowed",
			[]library.MergeCandidate{cand(1, "Beauty and the Beast", []int64{1, 2, 3}), cand(2, "Beauty and the Beast Collection", []int64{1, 2, 9})},
			[]library.CollectionMerge{{Keep: 1, Drop: []int64{2}}}},
		{"several fold into the largest at once, an equal size keeps the lower id",
			[]library.MergeCandidate{
				cand(5, "Toy Story Collection", []int64{1, 2, 3, 4}),
				cand(3, "Toy Story", []int64{1, 2}),
				cand(4, "Toy Story Saga", []int64{3, 4}),
				cand(6, "Other", []int64{50}),
			},
			[]library.CollectionMerge{{Keep: 5, Drop: []int64{3, 4}}}},
		{"a collection whose own id another declares is the same one named twice, whatever its members",
			[]library.MergeCandidate{
				{ID: 1, Name: "Series", Works: []int64{1, 2}, Own: []string{"musicbrainz_series:s1"}, Declared: []string{"wikidata:Q9"}},
				{ID: 2, Name: "Franchise", Works: []int64{1, 2, 3, 4, 5}, Own: []string{"wikidata:Q9"}},
			},
			[]library.CollectionMerge{{Keep: 2, Drop: []int64{1}}}},
		{"two collections that only declare the same parent stay apart",
			[]library.MergeCandidate{
				{ID: 1, Name: "A", Works: []int64{1, 2}, Own: []string{"musicbrainz_series:a"}, Declared: []string{"wikidata:Q9"}},
				{ID: 2, Name: "B", Works: []int64{3, 4, 5}, Own: []string{"musicbrainz_series:b"}, Declared: []string{"wikidata:Q9"}},
			},
			nil},
		{"empty collections are left alone",
			[]library.MergeCandidate{cand(1, "A", nil), cand(2, "A", nil)},
			nil},
	}
	for _, c := range cases {
		if got := library.PlanCollectionMerges(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestPlanOverlapMerges(t *testing.T) {
	cases := []struct {
		name string
		in   []library.MergeCandidate
		want []library.CollectionMerge
	}{
		{"none", nil, nil},
		{"the same single work said twice merges, the lower id kept",
			[]library.MergeCandidate{cand(2, "Zela Saga", []int64{7}), cand(1, "Zela", []int64{7})},
			[]library.CollectionMerge{{Keep: 1, Drop: []int64{2}}}},
		{"of equal size the one with more ids keeps its name, the lower id only breaks the last tie",
			[]library.MergeCandidate{{ID: 1, Name: "Narrow", Works: []int64{7}, Weight: 2}, {ID: 2, Name: "General", Works: []int64{7}, Weight: 6}},
			[]library.CollectionMerge{{Keep: 2, Drop: []int64{1}}}},
		{"nearly the same members merge into the larger",
			[]library.MergeCandidate{cand(1, "A", []int64{1, 2, 3, 4, 5}), cand(2, "B", []int64{1, 2, 3, 4, 5, 6})},
			[]library.CollectionMerge{{Keep: 2, Drop: []int64{1}}}},
		{"a small collection inside a large one stays apart",
			[]library.MergeCandidate{cand(1, "Large", []int64{1, 2, 3, 4, 5, 6, 7, 8}), cand(2, "Small", []int64{1, 2})},
			nil},
		{"one shared work out of three each stays apart",
			[]library.MergeCandidate{cand(1, "A", []int64{1, 2, 3}), cand(2, "B", []int64{3, 4, 5})},
			nil},
		{"one name said twice with a work in common merges, a name alone does not",
			[]library.MergeCandidate{cand(1, "Zela Saga", []int64{1, 2, 3}), cand(2, "The Zela", []int64{3, 4, 5, 6, 7}), cand(3, "Zela", []int64{9, 10})},
			[]library.CollectionMerge{{Keep: 2, Drop: []int64{1}}}},
		{"empty collections are left alone",
			[]library.MergeCandidate{cand(1, "A", nil), cand(2, "B", nil)},
			nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := library.PlanOverlapMerges(tc.in); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("PlanOverlapMerges = %+v, want %+v", got, tc.want)
			}
		})
	}
}
