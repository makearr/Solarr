package federation

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

// Secrets asks a peer for its accounts and connections with an administrator's key that is used once and not kept.
func (s *Service) Secrets(ctx context.Context, peerID int64, adminKey secrets.Secret, confirmPlain bool) (instancelink.SecretSet, error) {
	peer, found := s.snapshot().Peer(peerID)
	if !found {
		return instancelink.SecretSet{}, fmt.Errorf("%w: peer %d", settings.ErrNotFound, peerID)
	}
	if peer.URL == "" {
		return instancelink.SecretSet{}, instancelink.ErrNoDirect
	}
	if !confirmPlain && !strings.HasPrefix(strings.ToLower(peer.URL), "https://") {
		return instancelink.SecretSet{}, instancelink.ErrPlain
	}
	// Not through s.remote: a client holding this key must not be kept.
	remote, err := s.config.Dial(Dialing{BaseURL: peer.URL, Key: adminKey, Timeout: s.snapshot().PeerTimeout()})
	if err != nil {
		return instancelink.SecretSet{}, err
	}
	bounded, cancel := context.WithTimeout(ctx, s.snapshot().PeerTimeout())
	defer cancel()
	return remote.Secrets(bounded, confirmPlain)
}

// Migrating starts the account of a migration, replacing an earlier one of the same peer.
func (s *Service) Migrating(peerID int64, pairs []instancelink.Pair) {
	s.reports.mu.Lock()
	defer s.reports.mu.Unlock()
	if s.reports.migrations == nil {
		s.reports.migrations = map[int64][]instancelink.Migrated{}
	}
	libraries := make([]instancelink.Migrated, len(pairs))
	for at, pair := range pairs {
		libraries[at] = instancelink.Migrated{Pair: pair, State: instancelink.MigrationWaiting}
	}
	s.reports.migrations[peerID] = libraries
}

// Passing takes what a pass of a pair has done so far; ended says the pass is over and complete that it read to the end.
func (s *Service) Passing(pair instancelink.Pair, counts SyncCounts, ended, complete bool) {
	s.reports.mu.Lock()
	defer s.reports.mu.Unlock()
	libraries := s.reports.migrations[pair.PeerID]
	for at := range libraries {
		library := &libraries[at]
		if library.Pair != pair || library.State == instancelink.MigrationDone {
			continue
		}
		library.State, library.Counts = instancelink.MigrationSyncing, addCounts(library.Earlier, counts)
		if ended {
			library.Earlier = library.Counts
		}
		if ended && complete {
			library.State = instancelink.MigrationDone
		}
	}
}

// Migration is the libraries of the last migration from a peer, none after a restart.
func (s *Service) Migration(ctx context.Context, peerID int64) ([]instancelink.Migrated, error) {
	s.reports.mu.Lock()
	libraries := slices.Clone(s.reports.migrations[peerID])
	s.reports.mu.Unlock()
	for at := range libraries {
		fetches, err := s.config.Catalog.PairFetches(ctx, peerID, libraries[at].Pair.CategoryID)
		if err != nil {
			return nil, err
		}
		libraries[at].Fetches = fetches
	}
	return libraries, nil
}

func addCounts(a, b SyncCounts) SyncCounts {
	a.At = b.At
	a.Added += b.Added
	a.Updated += b.Updated
	a.Removed += b.Removed
	a.Declined += b.Declined
	a.Ambiguous += b.Ambiguous
	a.NoIDs += b.NoIDs
	a.Failed += b.Failed
	return a
}

// Skipped lists a page of the titles a library here does not take from a peer.
func (s *Service) Skipped(ctx context.Context, peerID, categoryID int64, afterTitle string, afterID int64) (instancelink.Skipped, error) {
	return s.config.Catalog.Skipped(ctx, peerID, categoryID, afterTitle, afterID)
}

// Compare is a page of a linked library's titles by where their files are.
func (s *Service) Compare(ctx context.Context, peerID, categoryID int64, side, afterTitle string, afterID int64) (instancelink.Compared, error) {
	return s.config.Catalog.Compare(ctx, peerID, categoryID, side, afterTitle, afterID)
}

// SkipAgain takes a title removed here over again, with a pass started now.
func (s *Service) SkipAgain(ctx context.Context, peerID, categoryID, peerWorkID int64) error {
	if err := s.config.Catalog.SkipAgain(ctx, peerID, categoryID, peerWorkID); err != nil {
		return err
	}
	s.Notified(peerID)
	return nil
}
