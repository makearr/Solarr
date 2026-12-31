package federation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/api/apiclient/gen"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/instancelink"
)

const (
	// onlineFor is how long an answer keeps a peer online without another.
	onlineFor = 2 * time.Minute
	// failuresToOffline in a row mark a peer offline.
	failuresToOffline = 2
	// clockTolerance is how far two clocks may disagree before newest-wins cannot be trusted.
	clockTolerance = 5 * time.Minute
	// reverseBase names a peer that is only reached through its own connection.
	reverseBase = "http://reverse.invalid"
)

type peerState struct {
	lastOK time.Time
	// pulls are the libraries the peer has read the changes of since the start.
	pulls        map[int64]bool
	failures     int
	incompatible bool
	refused      bool
	version      string
	skew         time.Duration
	// reverse says calls go through the peer's own connection.
	reverse bool
	link    *instancelink.Reverse
	// ownURL is what was offered to a pairing still waiting, repeated when it is asked again.
	ownURL string
	hello  gen.FederationHello
}

type clientKey struct {
	peerID  int64
	url     string
	key     string
	reverse bool
	timeout time.Duration
}

func (s *Service) stateLocked(id int64) *peerState {
	state := s.peers[id]
	if state == nil {
		state = &peerState{link: instancelink.NewReverse(s.config.Clock)}
		s.peers[id] = state
	}
	return state
}

func (s *Service) drop(id int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.peers, id)
	delete(s.detected, id)
	for key := range s.clients {
		if key.peerID == id {
			delete(s.clients, key)
		}
	}
}

// Link is the queue of calls a peer's own connection fetches.
func (s *Service) Link(peerID int64) *instancelink.Reverse {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stateLocked(peerID).link
}

// Status answers how a peer stands.
func (s *Service) Status(id int64) instancelink.PeerStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.peers[id]
	if state == nil {
		return instancelink.PeerStatus{}
	}
	status := instancelink.PeerStatus{
		Online: s.onlineLocked(state), Incompatible: state.incompatible, Refused: state.refused, Reverse: state.reverse,
		Version: state.version,
	}
	if state.skew > clockTolerance || state.skew < -clockTolerance {
		status.Skew = state.skew
	}
	if state.hello.PublicIp != nil && *state.hello.PublicIp != "" && s.ownIP != "" {
		status.SameAddress = "different"
		if *state.hello.PublicIp == s.ownIP {
			status.SameAddress = "same"
		}
	}
	return status
}

// Online says whether a peer is answering.
func (s *Service) Online(id int64) bool { return s.Status(id).Online }

func (s *Service) onlineLocked(state *peerState) bool {
	return !state.lastOK.IsZero() && state.failures < failuresToOffline && !state.incompatible && !state.refused &&
		s.config.Clock.Since(state.lastOK) <= onlineFor
}

// record keeps what a call said of the peer.
func (s *Service) record(id int64, hello *gen.FederationHello, err error) {
	s.mu.Lock()
	state := s.stateLocked(id)
	before := [3]bool{s.onlineLocked(state), state.incompatible, state.refused}
	switch {
	case err == nil:
		state.lastOK, state.failures, state.incompatible, state.refused = s.config.Clock.Now(), 0, false, false
		if hello != nil {
			state.version, state.skew, state.hello = hello.Version, hello.Time.Sub(s.config.Clock.Now()), *hello
		}
	case errors.Is(err, instancelink.ErrIncompatible):
		state.incompatible = true
	case errors.Is(err, instancelink.ErrRefused):
		state.refused = true
	default:
		state.failures++
	}
	online := s.onlineLocked(state)
	changed := before != [3]bool{online, state.incompatible, state.refused}
	s.mu.Unlock()
	if changed {
		s.config.Changed(id)
	}
	if online && !before[0] {
		s.config.Returned(id)
	}
}

// remote is a client for the peer, direct or over its own connection.
func (s *Service) remote(peer settings.Peer, reverse bool, timeout time.Duration) (Remote, error) {
	key, err := s.config.Settings.PeerKey(peer.ID)
	if err != nil {
		return nil, err
	}
	dialing := Dialing{BaseURL: peer.URL, Key: key, Timeout: timeout}
	if reverse {
		dialing.BaseURL, dialing.Transport = reverseBase, s.Link(peer.ID)
	}
	cached := clientKey{peerID: peer.ID, url: dialing.BaseURL, key: key.Reveal(), reverse: reverse, timeout: timeout}
	s.mu.Lock()
	defer s.mu.Unlock()
	if remote, found := s.clients[cached]; found {
		return remote, nil
	}
	remote, err := s.config.Dial(dialing)
	if err != nil {
		return nil, err
	}
	s.clients[cached] = remote
	return remote, nil
}

// reverseOf says whether calls to the peer go over its own connection.
func (s *Service) reverseOf(peer settings.Peer) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return peer.URL == "" || s.stateLocked(peer.ID).reverse
}

// Call runs one call against an active peer that is answering, with the deadline every peer call has; anything else is
// ErrOffline or the call's error, and the caller takes the way it would without the peer.
func (s *Service) Call(ctx context.Context, peerID int64, call func(context.Context, Remote) error) error {
	peer, found := s.snapshot().Peer(peerID)
	if !found || peer.State != settings.PeerActive || !s.Online(peerID) {
		return ErrOffline
	}
	remote, err := s.remote(peer, s.reverseOf(peer), s.snapshot().PeerTimeout())
	if err != nil {
		return err
	}
	bounded, cancel := context.WithTimeout(ctx, s.snapshot().PeerTimeout())
	defer cancel()
	err = call(bounded, remote)
	// A caller that gave up says nothing about the peer, and one kind of data it does not share nothing about the key.
	if ctx.Err() == nil && !errors.Is(err, instancelink.ErrForbidden) {
		s.record(peerID, nil, err)
	}
	if err != nil {
		return fmt.Errorf("federation: %s: %w", peer.Name, err)
	}
	return nil
}

// Presence asks every active peer who it is and every waiting one whether it has approved, side by side.
func (s *Service) Presence(ctx context.Context) {
	var asked sync.WaitGroup
	for _, peer := range s.snapshot().Peers() {
		switch peer.State {
		case settings.PeerActive:
			asked.Go(func() {
				s.greet(ctx, peer)
				s.detectDue(ctx, peer.ID)
			})
		case settings.PeerWaiting:
			asked.Go(func() { s.ask(ctx, peer) })
		}
	}
	asked.Wait()
	s.Reshare(ctx)
}

// greet tries the direct way first and the peer's own connection when that fails.
func (s *Service) greet(ctx context.Context, peer settings.Peer) {
	ways := []bool{false, true}
	if peer.URL == "" {
		ways = []bool{true}
	}
	var (
		hello gen.FederationHello
		err   = ErrOffline
	)
	for _, reverse := range ways {
		if reverse && !s.Link(peer.ID).Open() {
			continue
		}
		var remote Remote
		if remote, err = s.remote(peer, reverse, s.snapshot().PeerTimeout()); err != nil {
			continue
		}
		bounded, cancel := context.WithTimeout(ctx, s.snapshot().PeerTimeout())
		hello, err = remote.Hello(bounded)
		cancel()
		if err == nil {
			s.mu.Lock()
			s.stateLocked(peer.ID).reverse = reverse
			s.mu.Unlock()
			break
		}
	}
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		s.record(peer.ID, nil, err)
		return
	}
	s.record(peer.ID, &hello, nil)
	if err := s.config.Settings.SetPeerHello(ctx, peer.ID, hello.Name, hello.AcceptChanges); err != nil {
		s.config.Logger.Warn("what a paired instance said of itself was not kept", slog.Any("error", err))
	}
}

// ask offers a waiting pairing again, which answers whether it was approved: the only way an instance that cannot be
// connected to learns of it.
func (s *Service) ask(ctx context.Context, peer settings.Peer) {
	if peer.URL == "" {
		return
	}
	_, _, key, err := s.config.Settings.InboundKey(ctx, peer.InboundKeyID)
	if err != nil || key.IsZero() {
		return
	}
	remote, err := s.remote(peer, false, s.snapshot().PeerTimeout())
	if err != nil {
		return
	}
	s.mu.Lock()
	ownURL := s.stateLocked(peer.ID).ownURL
	s.mu.Unlock()
	bounded, cancel := context.WithTimeout(ctx, s.snapshot().PeerTimeout())
	defer cancel()
	accepted, err := remote.Offer(bounded, s.offer(key, ownURL))
	if ctx.Err() != nil {
		return
	}
	s.record(peer.ID, nil, err)
	if err == nil && accepted {
		if err := s.setState(ctx, peer.ID, settings.PeerActive); err != nil {
			s.config.Logger.Warn("an approved pairing was not stored", slog.Any("error", err))
		}
	}
}
