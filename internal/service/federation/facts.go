package federation

import (
	"context"
	"sync"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/instancelink"
)

// PeerFact is a file fact and the paired instance that stated it.
type PeerFact struct {
	PeerID int64
	instancelink.FileFact
}

// AskFacts asks every online peer that shares facts, side by side, what it computed of these files; a file two answer
// for is listed once per answer. No peer, no cost.
func (s *Service) AskFacts(ctx context.Context, keys []instancelink.FileKey) []PeerFact {
	var (
		mu    sync.Mutex
		asked sync.WaitGroup
		facts []PeerFact
	)
	for _, peer := range s.snapshot().Peers() {
		if len(keys) == 0 || peer.State != settings.PeerActive || !peer.ShareFacts || !s.Online(peer.ID) {
			continue
		}
		asked.Go(func() {
			// A peer that fails or answers late only means the file is read here.
			_ = s.Call(ctx, peer.ID, func(ctx context.Context, remote Remote) error {
				answers, err := remote.Facts(ctx, keys)
				if err != nil {
					return err
				}
				s.count(peer.ID, Borrowing{Facts: int64(len(answers))})
				mu.Lock()
				defer mu.Unlock()
				for _, one := range answers {
					facts = append(facts, PeerFact{PeerID: peer.ID, FileFact: one})
				}
				return nil
			})
		})
	}
	asked.Wait()
	return facts
}

// FetchPreview fetches one preview picture from a peer; false when it has none or does not answer.
func (s *Service) FetchPreview(ctx context.Context, peerID, mediaObjectID int64, kind string) (data []byte, contentType string, found bool) {
	err := s.Call(ctx, peerID, func(ctx context.Context, remote Remote) error {
		var err error
		data, contentType, found, err = remote.Preview(ctx, mediaObjectID, kind)
		return err
	})
	return data, contentType, found && err == nil
}

// Facts answers a paired instance from what is stored of the files in these roots.
func (s *Service) Facts(ctx context.Context, keys []instancelink.FileKey, rootFolderIDs []int64) ([]instancelink.FileFact, error) {
	return s.config.Catalog.Facts(ctx, keys, rootFolderIDs)
}
