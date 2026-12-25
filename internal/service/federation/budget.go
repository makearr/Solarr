package federation

import (
	"context"
	"slices"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/instancelink"
)

// Sharer is a paired instance and whether it counts.
type Sharer struct {
	instancelink.Member
	Online bool
	Mode   settings.PeerIPMode
}

// Share answers into how many parts each of this instance's provider paces is split; a provider nobody shares is left out.
func Share(self instancelink.Member, peers []Sharer) map[string]int {
	parts := map[string]int{}
	for _, peer := range peers {
		if !peer.Online || !sameAddress(self.IP, peer.IP, peer.Mode) {
			continue
		}
		for _, provider := range self.Providers {
			if slices.Contains(peer.Providers, provider) {
				parts[provider] = max(parts[provider], 1) + 1
			}
		}
	}
	return parts
}

// sameAddress takes an unknown address for the same one: asking too slowly costs time, too fast gets both blocked.
func sameAddress(mine, theirs string, mode settings.PeerIPMode) bool {
	switch mode {
	case settings.PeerIPSame:
		return true
	case settings.PeerIPDifferent:
		return false
	default:
		return mine == "" || theirs == "" || mine == theirs
	}
}

// Self is what this instance says of itself to a paired one. The address is looked up only while one needs it.
func (s *Service) Self(ctx context.Context) (member instancelink.Member, canDownload bool) {
	if s.config.Providers != nil {
		member.Providers = s.config.Providers()
	}
	if s.config.CanDownload != nil {
		canDownload = s.config.CanDownload(ctx)
	}
	compares := slices.ContainsFunc(s.snapshot().Peers(), func(peer settings.Peer) bool {
		return peer.State == settings.PeerActive && peer.IPMode == settings.PeerIPAuto
	})
	if compares && s.config.PublicIP != nil {
		member.IP = s.config.PublicIP(ctx)
	}
	return member, canDownload
}

// Reshare splits the provider paces anew, after a change to who is paired, online or where.
func (s *Service) Reshare(ctx context.Context) {
	if s.config.Rank != nil {
		s.config.Rank(ctx)
	}
	self, _ := s.Self(ctx)
	var peers []Sharer
	for _, peer := range s.snapshot().Peers() {
		if peer.State != settings.PeerActive {
			continue
		}
		s.mu.Lock()
		state := s.stateLocked(peer.ID)
		sharer := Sharer{Online: s.onlineLocked(state), Mode: peer.IPMode}
		if state.hello.PublicIp != nil {
			sharer.IP = *state.hello.PublicIp
		}
		if state.hello.MetadataProviders != nil {
			sharer.Providers = *state.hello.MetadataProviders
		}
		s.mu.Unlock()
		peers = append(peers, sharer)
	}
	parts := Share(self, peers)
	s.mu.Lock()
	s.ownIP, s.parts = self.IP, parts
	s.mu.Unlock()
	if s.config.Divide != nil {
		s.config.Divide(parts)
	}
}

// SharedWith is how many instances split a provider's pace with this one.
func (s *Service) SharedWith(provider string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return max(s.parts[provider]-1, 0)
}
