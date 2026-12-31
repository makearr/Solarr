package federation

import (
	"context"
	"maps"
	"slices"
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

// Pulled notes that a peer reads a library's changes, so it is told of them though no pair here serves it.
func (s *Service) Pulled(peerID, categoryID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.stateLocked(peerID)
	if state.pulls == nil {
		state.pulls = map[int64]bool{}
	}
	state.pulls[categoryID] = true
}

// Pulls lists what peers have read since the start, by peer and library.
func (s *Service) Pulls() []Pair {
	s.mu.Lock()
	defer s.mu.Unlock()
	var pulls []Pair
	for _, peerID := range slices.Sorted(maps.Keys(s.peers)) {
		for _, categoryID := range slices.Sorted(maps.Keys(s.peers[peerID].pulls)) {
			pulls = append(pulls, Pair{PeerID: peerID, CategoryID: categoryID})
		}
	}
	return pulls
}

// SyncCounts is what a library sync pass did with the works it looked at.
type SyncCounts = instancelink.SyncCounts

// Pair names one linked pair of libraries.
type Pair = instancelink.Pair

type syncReports struct {
	mu   sync.Mutex
	last map[Pair]SyncCounts
	// migrations are the accounts of the migrations started since the start, by peer.
	migrations map[int64][]instancelink.Migrated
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

// longOffline is how long a peer may be away before the health page says so.
const longOffline = 24 * time.Hour

func troubles(online, incompatible bool, silent time.Duration) bool {
	return incompatible || (!online && silent > longOffline)
}

// Troubled lists active pairings that are incompatible, or have not answered for a day, counted from the start where
// they have not answered since.
func (s *Service) Troubled() []instancelink.Unreachable {
	var troubled []instancelink.Unreachable
	for _, peer := range s.snapshot().Peers() {
		if peer.State != settings.PeerActive {
			continue
		}
		s.mu.Lock()
		state := s.stateLocked(peer.ID)
		online, incompatible, last := s.onlineLocked(state), state.incompatible, state.lastOK
		s.mu.Unlock()
		if last.IsZero() {
			last = s.started
		}
		if troubles(online, incompatible, s.config.Clock.Since(last)) {
			troubled = append(troubled, instancelink.Unreachable{PeerID: peer.ID, Since: last, Incompatible: incompatible})
		}
	}
	return troubled
}

// Transfers lists the files on their way from paired instances.
func (s *Service) Transfers(ctx context.Context) ([]instancelink.Transfer, error) {
	return s.config.Catalog.Transfers(ctx)
}

// RetryTransfers tries failed files again.
func (s *Service) RetryTransfers(ctx context.Context, id int64) (int, error) {
	return s.config.Catalog.RetryTransfers(ctx, id)
}

// Counters is what was taken from one peer.
func (s *Service) Counters(ctx context.Context, peerID int64) (instancelink.Counters, error) {
	files, bytes, err := s.config.Catalog.Fetched(ctx, peerID)
	borrowed := s.Borrowed(peerID)
	return instancelink.Counters{MetadataAnswered: borrowed.Answered, FactsAnswered: borrowed.Facts, FilesFetched: files, BytesFetched: bytes}, err
}

// Export asks a peer for the settings a migration may take over.
func (s *Service) Export(ctx context.Context, peerID int64) (document string, err error) {
	err = s.Call(ctx, peerID, func(ctx context.Context, remote Remote) error {
		document, err = remote.Export(ctx)
		return err
	})
	return document, err
}
