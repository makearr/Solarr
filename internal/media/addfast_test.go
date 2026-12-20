package media_test

import (
	"context"
	"errors"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/media"
)

// An add asks only the fast providers, enriches a work it created once, and tells a watcher it created it.
func TestAddFast_AsksOnlyFastProvidersEnrichesACreatedWorkOnceAndRecordsIt(t *testing.T) {
	ctx, watch := media.WithCreatedWorks(t.Context())
	var order []string
	var enriched []int64
	add := func(created bool, err error) func(context.Context) (int64, bool, error) {
		return func(ctx context.Context) (int64, bool, error) {
			order = media.FastAddOrder(ctx, []string{settings.SourceWikidata, "tmdb"})
			return 5, created, err
		}
	}
	enrich := func(_ context.Context, id int64) { enriched = append(enriched, id) }

	if id, created, err := media.AddFast(ctx, enrich, add(true, nil)); id != 5 || !created || err != nil {
		t.Fatalf("add = %d, %v, %v", id, created, err)
	}
	if len(order) != 1 || order[0] != "tmdb" {
		t.Errorf("providers asked = %v, want only tmdb", order)
	}
	if len(enriched) != 1 || !watch.Created(5) {
		t.Errorf("enriched = %v, recorded = %v; want one enrich and the work recorded", enriched, watch.Created(5))
	}
	_, _, _ = media.AddFast(ctx, enrich, add(false, nil))
	_, _, _ = media.AddFast(ctx, enrich, add(true, errors.New("down")))
	if len(enriched) != 1 {
		t.Errorf("enriched = %v after a held work and a failed add, want still one", enriched)
	}
}
