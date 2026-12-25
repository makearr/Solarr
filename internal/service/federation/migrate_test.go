package federation

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/platform/instancelink"
)

// A library is done when a pass read it to the end; what passes that stopped short did stays counted.
func TestPassing(t *testing.T) {
	s := &Service{}
	pair := instancelink.Pair{PeerID: 1, CategoryID: 2, PeerCategoryID: 3}
	other := instancelink.Pair{PeerID: 1, CategoryID: 4, PeerCategoryID: 5}
	s.Migrating(1, []instancelink.Pair{pair, other})
	want := func(step string, state instancelink.MigrationState, added int) {
		t.Helper()
		s.reports.mu.Lock()
		defer s.reports.mu.Unlock()
		got := s.reports.migrations[1]
		if got[0].State != state || got[0].Counts.Added != added || !reflect.DeepEqual(got[1], instancelink.Migrated{Pair: other, State: instancelink.MigrationWaiting}) {
			t.Errorf("%s: %+v", step, got)
		}
	}
	want("before a pass", instancelink.MigrationWaiting, 0)
	s.Passing(pair, SyncCounts{Added: 3}, false, false)
	want("a page", instancelink.MigrationSyncing, 3)
	s.Passing(pair, SyncCounts{Added: 5}, true, false)
	want("a pass cut short", instancelink.MigrationSyncing, 5)
	s.Passing(pair, SyncCounts{Added: 2}, false, false)
	want("the next one", instancelink.MigrationSyncing, 7)
	s.Passing(pair, SyncCounts{Added: 4}, true, true)
	want("read to the end", instancelink.MigrationDone, 9)
	s.Passing(pair, SyncCounts{Added: 1}, true, true)
	want("a later pass", instancelink.MigrationDone, 9)
}
