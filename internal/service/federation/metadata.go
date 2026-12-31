package federation

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/instancelink"
)

const (
	// askAgainAfter is how soon a peer still fetching is asked again, and waitForPeer how long that goes on.
	// questionWait bounds one question to a peer, so a slow one does not hold up the provider.
	questionWait  = 800 * time.Millisecond
	askAgainAfter = 2 * time.Second
	waitForPeer   = 30 * time.Second
)

// Borrowing is what one peer answered of this instance's metadata questions since the start, and how many files it told the facts of.
type Borrowing struct{ Answered, Missed, Waited, Facts int64 }

// Ask asks every online peer that shares metadata, side by side, for an answer no older than maxAge; the freshest wins.
// While the only news is that a peer is fetching it, it is asked again for a while. No peer, no cost.
func (s *Service) Ask(ctx context.Context, kind, externalID string, maxAge time.Duration) (instancelink.CachedAnswer, bool) {
	var peers []int64
	for _, peer := range s.snapshot().Peers() {
		if peer.State == settings.PeerActive && peer.ShareMetadata && s.Online(peer.ID) && !s.skewed(peer.ID) {
			peers = append(peers, peer.ID)
		}
	}
	started := s.config.Clock.Now()
	for len(peers) > 0 {
		var (
			mu       sync.Mutex
			asked    sync.WaitGroup
			best     instancelink.CachedAnswer
			found    bool
			fetching []int64
		)
		for _, id := range peers {
			asked.Go(func() {
				var answer instancelink.CachedAnswer
				var has, busy bool
				// The bound is the caller's here, so running into it says nothing about the peer.
				bounded, cancel := context.WithTimeout(ctx, questionWait)
				defer cancel()
				err := s.Call(bounded, id, func(ctx context.Context, remote Remote) error {
					var err error
					answer, has, err = remote.Metadata(ctx, kind, externalID)
					if busy = errors.Is(err, instancelink.ErrFetching); busy {
						return nil
					}
					return err
				})
				mu.Lock()
				defer mu.Unlock()
				switch {
				case err != nil:
				case has && (maxAge <= 0 || s.config.Clock.Since(answer.FetchedAt) <= maxAge):
					s.count(id, Borrowing{Answered: 1})
					if !found || answer.FetchedAt.After(best.FetchedAt) {
						best, found = answer, true
					}
				case busy:
					fetching = append(fetching, id)
				default:
					s.count(id, Borrowing{Missed: 1})
				}
			})
		}
		asked.Wait()
		if found || len(fetching) == 0 || s.config.Clock.Since(started) >= waitForPeer {
			return best, found
		}
		for _, id := range fetching {
			s.count(id, Borrowing{Waited: 1})
		}
		if s.config.Clock.Sleep(ctx, askAgainAfter) != nil {
			return best, false
		}
		peers = fetching
	}
	return instancelink.CachedAnswer{}, false
}

// skewed says a peer's clock is too far off for the age of its answers to mean anything.
func (s *Service) skewed(peerID int64) bool { return s.Status(peerID).Skew != 0 }

func (s *Service) count(peerID int64, more Borrowing) {
	s.mu.Lock()
	defer s.mu.Unlock()
	have := s.borrowed[peerID]
	s.borrowed[peerID] = Borrowing{Answered: have.Answered + more.Answered, Missed: have.Missed + more.Missed, Waited: have.Waited + more.Waited, Facts: have.Facts + more.Facts}
}

// Borrowed is what a peer answered of this instance's questions.
func (s *Service) Borrowed(peerID int64) Borrowing {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.borrowed[peerID]
}

// Fetching marks a key as being asked of its provider until done, so a peer asking meanwhile waits for it.
func (s *Service) Fetching(kind, externalID string) (done func()) {
	key := kind + "\x1f" + externalID
	s.mu.Lock()
	s.fetching[key]++
	s.mu.Unlock()
	return sync.OnceFunc(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.fetching[key]--; s.fetching[key] <= 0 {
			delete(s.fetching, key)
		}
	})
}

// Answer is what this instance keeps for a key, or that it is fetching it right now.
func (s *Service) Answer(ctx context.Context, kind, externalID string) (answer instancelink.CachedAnswer, found, fetching bool) {
	if s.config.Answers != nil {
		answer, found = s.config.Answers(ctx, kind, externalID)
	}
	if found {
		return answer, true, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return answer, false, s.fetching[kind+"\x1f"+externalID] > 0
}
