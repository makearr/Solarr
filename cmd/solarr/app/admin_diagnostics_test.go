package app

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// A check that never ends must be cut off and said to be, or the whole bundle is lost to the server's write timeout.
func TestDatabaseInspector_GivesUpOnASlowCheck(t *testing.T) {
	opened, err := store.Open(t.Context(), clock.NewSystem(), store.Config{Name: "library", Path: filepath.Join(t.TempDir(), "library.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	endless := databaseInspector{
		stores: []*store.Store{opened, nil, opened}, limit: 100 * time.Millisecond,
		check: "WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n) SELECT count(*) FROM n",
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	facts := endless.Databases(ctx)
	if ctx.Err() != nil || len(facts) != 2 {
		t.Fatalf("facts = %v, %v", facts, ctx.Err())
	}
	for _, each := range facts {
		if each.Check != "not finished in 0.1 s" {
			t.Errorf("check = %q", each.Check)
		}
	}
	whole := databaseInspector{stores: []*store.Store{opened}, limit: checkLimit, check: quickCheck}
	if got := whole.Databases(t.Context()); len(got) != 1 || got[0].Check != "ok" || got[0].Bytes == 0 {
		t.Errorf("a sound database = %v", got)
	}
}
