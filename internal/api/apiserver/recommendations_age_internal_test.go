package apiserver

import (
	"context"
	"slices"
	"testing"
)

func TestWithinAge_KeepsWhatTheLimitAdmitsAndTheUnratedOnlyInAKidsLibrary(t *testing.T) {
	items := []DiscoverItem{
		{ID: 1, CategoryID: 10, Age: 6}, {ID: 2, CategoryID: 10, Age: 16}, {ID: 3, CategoryID: 10, Age: -1}, {ID: 4, CategoryID: 20, Age: -1}, {ID: 5, CategoryID: 10, Age: 12},
	}
	ids := func(kept []DiscoverItem) []int64 {
		var out []int64
		for _, item := range kept {
			out = append(out, item.ID)
		}
		return out
	}
	if got, want := ids(withinAge(nil, items)), []int64{1, 2, 3, 4, 5}; !slices.Equal(got, want) {
		t.Errorf("no limit kept %v, want all %v", got, want)
	}
	if got, want := ids(withinAge(&ViewerAge{MaxAge: 12, KidsCategoryIDs: []int64{20}}, items)), []int64{1, 4, 5}; !slices.Equal(got, want) {
		t.Errorf("limit 12 kept %v, want %v (6, 12, and the unrated one of the kids library)", got, want)
	}
}

// pagedPool answers keyset pages of one ordered list.
type pagedPool struct {
	DiscoverPool
	items []DiscoverItem
}

func (p pagedPool) List(_ context.Context, query DiscoverQuery) ([]DiscoverItem, error) {
	var out []DiscoverItem
	for _, item := range p.items {
		if query.HasCursor && item.ID <= query.AfterID {
			continue
		}
		out = append(out, item)
		if int64(len(out)) == query.Limit {
			break
		}
	}
	return out, nil
}

// A viewer limit that hides a whole raw page must not leave the page empty while a visible item follows.
func TestVisibleRecommendations_ReadsPastPagesTheViewerLimitHidesWhole(t *testing.T) {
	var items []DiscoverItem
	for id := int64(1); id <= 12; id++ {
		age := int64(18)
		if id == 11 {
			age = 6
		}
		items = append(items, DiscoverItem{ID: id, CategoryID: 10, Age: age})
	}
	server := &Server{discoverPool: pagedPool{items: items}}
	kept, resume, err := server.visibleRecommendations(t.Context(), &ViewerAge{MaxAge: 12}, DiscoverQuery{CategoryIDs: []int64{10}}, 2)
	if err != nil || len(kept) != 1 || kept[0].ID != 11 {
		t.Fatalf("kept %+v, %v; want the one visible item 11 found behind a hidden page", kept, err)
	}
	if resume != nil {
		t.Errorf("resume = %+v, want none: the pool ended", resume)
	}
}
