package federation

import (
	"context"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/instancelink"
)

// Changes, Works and Followed answer a paired instance's library sync.
func (s *Service) Changes(ctx context.Context, categoryID, after int64) ([]instancelink.ChangedWork, error) {
	return s.config.Catalog.Changes(ctx, categoryID, after)
}

// Works describes some works of a library.
func (s *Service) Works(ctx context.Context, categoryID int64, ids []int64) ([]instancelink.Work, error) {
	return s.config.Catalog.Works(ctx, categoryID, ids)
}

// Followed lists the people followed in a library.
func (s *Service) Followed(ctx context.Context, categoryID int64) ([]instancelink.Followed, error) {
	return s.config.Catalog.Followed(ctx, categoryID)
}

// Notified takes a paired instance's hint that one of its libraries changed.
func (s *Service) Notified(peerID int64) {
	if s.config.Notified != nil {
		s.config.Notified(peerID)
	}
}

// SyncCounts is what a library sync pass did with the works it looked at.
type SyncCounts struct {
	At                                          time.Time
	Added, Updated, Declined, Ambiguous, Failed int
	NoIDs, Removed                              int
}

// Pair names one linked pair of libraries.
type Pair struct{ PeerID, CategoryID, PeerCategoryID int64 }

type syncReports struct {
	mu   sync.Mutex
	last map[Pair]SyncCounts
}

// Synced keeps what the last pass of a pair did, until a restart.
func (s *Service) Synced(pair Pair, counts SyncCounts) {
	s.reports.mu.Lock()
	defer s.reports.mu.Unlock()
	if s.reports.last == nil {
		s.reports.last = map[Pair]SyncCounts{}
	}
	s.reports.last[pair] = counts
}

// LastSync is what the last pass of a pair did.
func (s *Service) LastSync(pair Pair) (SyncCounts, bool) {
	s.reports.mu.Lock()
	defer s.reports.mu.Unlock()
	counts, found := s.reports.last[pair]
	return counts, found
}

// Removals lists what people removed from a library.
func (s *Service) Removals(ctx context.Context, categoryID, after int64) ([]instancelink.Removal, error) {
	return s.config.Catalog.Removed(ctx, categoryID, after)
}

// HeldRemovals lists the waves of removals waiting for a person.
func (s *Service) HeldRemovals(ctx context.Context) ([]instancelink.HeldRemovals, error) {
	return s.config.Catalog.Waves(ctx)
}

// DecideRemovals answers a held wave and starts a pass; false is that none waits.
func (s *Service) DecideRemovals(ctx context.Context, held instancelink.HeldRemovals, keep bool) (bool, error) {
	waited, err := s.config.Catalog.DecideWave(ctx, held, keep)
	if err == nil && waited {
		s.Notified(held.PeerID)
	}
	return waited, err
}

// PeerDownloads says a peer is online and has a download client it may use.
func (s *Service) PeerDownloads(peerID int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.stateLocked(peerID)
	return s.onlineLocked(state) && state.hello.CanDownload != nil && *state.hello.CanDownload
}

// LeftToPeer says a missing item waits for the other side of a pair instead of being searched here: it can download and
// its files come over, and either this side cannot download or the pair prefers the other one.
func LeftToPeer(acquire settings.PeerAcquire, takesFiles, selfCanDownload, peerDownloads bool) bool {
	return takesFiles && peerDownloads && (!selfCanDownload || acquire == settings.PeerAcquirePeer)
}
