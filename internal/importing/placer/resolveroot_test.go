package placer_test

import (
	"context"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/placer"
)

// threeRoots is a library over roots 1 to 3, attached in the order 3, 1, 2.
type threeRoots struct{ strategy string }

func (threeRoots) RootFolder(id int64) (settings.RootFolder, bool) {
	free, total := id*100, map[int64]int64{1: 200, 2: 1000, 3: 3000}[id]
	return settings.RootFolder{ID: id, Online: true, Writable: true, FreeBytes: &free, TotalBytes: &total}, true
}

func (threeRoots) CategoryRoots() []settings.CategoryRoot {
	return []settings.CategoryRoot{
		{CategoryID: 7, RootFolderID: 3, Order: 0, AcceptsNew: true}, {CategoryID: 7, RootFolderID: 1, Order: 1, AcceptsNew: true},
		{CategoryID: 7, RootFolderID: 2, Order: 2, Weight: 5, AcceptsNew: true},
	}
}

func (r threeRoots) RootStrategy(int64) string { return r.strategy }

type counted map[string]int64

func (c counted) PlacementAffinity(_ context.Context, _ int64, key string) (int64, bool, error) {
	id, found := c[key]
	return id, found, nil
}
func (counted) SetPlacementAffinity(context.Context, int64, string, int64, int64) error { return nil }
func (counted) PlacementCounts(context.Context, int64) (map[int64]int64, error) {
	return map[int64]int64{3: 4, 2: 1, 1: 0}, nil
}

// Each strategy reads the fact it ranks by; an item placed before stays on its root whatever the strategy.
func TestResolveRoot_FollowsTheLibrarysStrategy(t *testing.T) {
	for strategy, want := range map[string]int64{
		settings.RootStrategyMostFreeSpace: 3, settings.RootStrategyMostFreePercent: 1, settings.RootStrategyFillOrder: 3,
		settings.RootStrategyRoundRobin: 1, settings.RootStrategyWeighted: 2,
	} {
		root, _, err := placer.ResolveRoot(t.Context(), threeRoots{strategy}, counted{}, 7, "artist:new", nil, 1)
		if err != nil || root.RootFolderID != want {
			t.Errorf("%s chose root %d, %v; want %d", strategy, root.RootFolderID, err, want)
		}
		root, _, err = placer.ResolveRoot(t.Context(), threeRoots{strategy}, counted{"artist:held": 2}, 7, "artist:held", nil, 1)
		if err != nil || root.RootFolderID != 2 {
			t.Errorf("%s moved a held artist to root %d, %v", strategy, root.RootFolderID, err)
		}
	}
}
