package federation

import (
	"context"
	"slices"
	"sync"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/instancelink"
)

// PeerHaving is one paired instance's answer about an item.
type PeerHaving struct {
	PeerID     int64
	InstanceID string
	instancelink.Having
}

// AskHave asks every online peer that may be fetched from, side by side, about one item; a peer that fails or is off
// answers nothing. No peer, no cost.
func (s *Service) AskHave(ctx context.Context, item instancelink.Item) []PeerHaving {
	var (
		mu      sync.Mutex
		asked   sync.WaitGroup
		answers []PeerHaving
	)
	for _, peer := range s.snapshot().Peers() {
		if !s.fetchable(peer) {
			continue
		}
		asked.Go(func() {
			// A peer that does not answer only means the item is searched here.
			_ = s.Call(ctx, peer.ID, func(ctx context.Context, remote Remote) error {
				having, err := remote.Have(ctx, []instancelink.Item{item})
				if err != nil {
					return err
				}
				mu.Lock()
				defer mu.Unlock()
				answers = append(answers, PeerHaving{PeerID: peer.ID, InstanceID: peer.InstanceID, Having: having[0]})
				return nil
			})
		})
	}
	asked.Wait()
	slices.SortFunc(answers, func(a, b PeerHaving) int { return int(a.PeerID - b.PeerID) })
	return answers
}

// Fetchable says some online paired instance may be asked about items.
func (s *Service) Fetchable() bool {
	return slices.ContainsFunc(s.snapshot().Peers(), s.fetchable)
}

func (s *Service) fetchable(peer settings.Peer) bool {
	return peer.State == settings.PeerActive && peer.FetchFiles && s.Online(peer.ID)
}

// Getting is who is downloading the item already: the first peer whose download of the whole item is on its way.
func Getting(answers []PeerHaving) (peerID int64, found bool) {
	for _, answer := range answers {
		if answer.GettingWhole {
			return answer.PeerID, true
		}
	}
	return 0, false
}

// Yields says this instance stands back from sending a release of these parts (none: the whole item): a peer whose
// instance id sorts lower is getting an overlapping one. Both sides apply the same rule, so exactly one goes on.
func Yields(selfID string, answers []PeerHaving, parts []string) (peerID int64, yields bool) {
	for _, answer := range answers {
		if answer.InstanceID >= selfID {
			continue
		}
		overlaps := answer.GettingWhole || (len(parts) == 0 && len(answer.GettingParts) > 0) ||
			slices.ContainsFunc(parts, func(part string) bool { return slices.Contains(answer.GettingParts, part) })
		if overlaps {
			return answer.PeerID, true
		}
	}
	return 0, false
}

// claims are the items this instance is about to send a release of, before the download is recorded.
type claims struct {
	mu    sync.Mutex
	parts map[int64][][]string
}

// Claim notes a release about to be sent, so a peer asking meanwhile is told of it; call done once it is recorded or
// given up.
func (s *Service) Claim(itemID int64, parts []string) (done func()) {
	s.claimed.mu.Lock()
	defer s.claimed.mu.Unlock()
	if s.claimed.parts == nil {
		s.claimed.parts = map[int64][][]string{}
	}
	s.claimed.parts[itemID] = append(s.claimed.parts[itemID], parts)
	return func() {
		s.claimed.mu.Lock()
		defer s.claimed.mu.Unlock()
		held := s.claimed.parts[itemID]
		if at := slices.IndexFunc(held, func(one []string) bool { return slices.Equal(one, parts) }); at >= 0 {
			held = slices.Delete(held, at, at+1)
		}
		if len(held) == 0 {
			delete(s.claimed.parts, itemID)
		} else {
			s.claimed.parts[itemID] = held
		}
	}
}

// Having answers a paired instance about items, from the libraries its key reads.
func (s *Service) Having(ctx context.Context, items []instancelink.Item, categoryIDs []int64) ([]instancelink.Having, error) {
	answers := make([]instancelink.Having, len(items))
	for at, item := range items {
		having, itemIDs, err := s.config.Catalog.Having(ctx, item, categoryIDs)
		if err != nil {
			return nil, err
		}
		s.claimed.mu.Lock()
		for _, id := range itemIDs {
			for _, parts := range s.claimed.parts[id] {
				having.GettingWhole = having.GettingWhole || len(parts) == 0
				having.GettingParts = append(having.GettingParts, parts...)
			}
		}
		s.claimed.mu.Unlock()
		answers[at] = having
	}
	return answers, nil
}
