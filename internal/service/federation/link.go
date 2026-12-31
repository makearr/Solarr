package federation

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/instancelink"
)

const (
	// pollEvery is how often the set of peers being polled is brought up to date.
	pollEvery = 5 * time.Second
	// pollTimeout outlasts the poll the other side holds open.
	pollTimeout = instancelink.PollWait + 15*time.Second
	// answerTimeout bounds delivering one answer, a large file included.
	answerTimeout = 6 * time.Hour
	// maxRunning bounds the fetched calls run at once per peer.
	maxRunning = 8
)

// Run keeps a poll open at every active peer this instance can connect to, so one that cannot connect back still
// reaches it; handler answers what a poll brings. It returns when ctx ends.
func (s *Service) Run(ctx context.Context, handler http.Handler) {
	var running sync.WaitGroup
	defer running.Wait()
	polling := map[int64]context.CancelFunc{}
	working := map[int64]worker{}
	defer func() {
		for _, stop := range polling {
			stop()
		}
		for _, one := range working {
			one.stop()
		}
	}()
	for ctx.Err() == nil {
		wanted := map[int64]bool{}
		for _, peer := range s.snapshot().Peers() {
			if peer.State != settings.PeerActive || peer.URL == "" {
				continue
			}
			wanted[peer.ID] = true
			if _, found := polling[peer.ID]; !found {
				one, stop := context.WithCancel(ctx)
				polling[peer.ID] = stop
				running.Go(func() { s.poll(one, peer.ID, handler) })
			}
		}
		for id, stop := range polling {
			if !wanted[id] {
				stop()
				delete(polling, id)
			}
		}
		s.reconcileWorkers(ctx, &running, working)
		if s.config.Clock.Sleep(ctx, pollEvery) != nil {
			return
		}
	}
}

func (s *Service) poll(ctx context.Context, peerID int64, handler http.Handler) {
	var running sync.WaitGroup
	defer running.Wait()
	slots := make(chan struct{}, maxRunning)
	backoff := pollEvery
	for ctx.Err() == nil {
		peer, found := s.snapshot().Peer(peerID)
		if !found {
			return
		}
		calls, err := s.fetch(ctx, peer)
		if err != nil {
			// A peer that is down is left alone for longer each time, up to the presence round's own pace.
			if s.config.Clock.Sleep(ctx, backoff) != nil {
				return
			}
			backoff = min(2*backoff, time.Minute)
			continue
		}
		backoff = pollEvery
		for _, call := range calls {
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				return
			}
			running.Go(func() {
				defer func() { <-slots }()
				s.answer(ctx, peer, call, handler)
			})
		}
	}
}

// Fetched answers a peer's poll. One that did not answer so far is greeted over it at once, not only in the next round.
func (s *Service) Fetched(ctx context.Context, peerID int64) ([]instancelink.Request, error) {
	link := s.Link(peerID)
	if peer, found := s.snapshot().Peer(peerID); found && peer.State == settings.PeerActive && !s.Online(peerID) {
		link.Opening()
		// The greeting is one of the calls this poll fetches, so it outlives the poll; the peer deadline bounds it.
		go s.greet(context.WithoutCancel(ctx), peer)
	}
	return link.Poll(ctx)
}

func (s *Service) fetch(ctx context.Context, peer settings.Peer) ([]instancelink.Request, error) {
	remote, err := s.remote(peer, false, pollTimeout)
	if err != nil {
		return nil, err
	}
	bounded, cancel := context.WithTimeout(ctx, pollTimeout)
	defer cancel()
	return remote.LinkPoll(bounded)
}

// answer runs a fetched call as the peer's own key, which reaches the federation protocol and nothing else.
func (s *Service) answer(ctx context.Context, peer settings.Peer, call instancelink.Request, handler http.Handler) {
	_, _, key, err := s.config.Settings.InboundKey(ctx, peer.InboundKeyID)
	if err != nil || key.IsZero() {
		s.config.Logger.Warn("a fetched call was not run: the paired instance has no key here", slog.String("instance", peer.Name), slog.Any("error", err))
		return
	}
	credentials := http.Header{"X-Api-Key": {key.Reveal()}, instancelink.HeaderInstance: {peer.InstanceID}}
	remote, err := s.remote(peer, false, answerTimeout)
	if err != nil {
		return
	}
	bounded, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()
	err = instancelink.Run(bounded, handler, credentials, call, func(status int, header http.Header, body io.Reader) error {
		return remote.LinkAnswer(bounded, call.ID, status, header, body)
	})
	if err != nil && ctx.Err() == nil {
		s.config.Logger.Debug("the answer to a fetched call was not delivered", slog.String("instance", peer.Name), slog.Any("error", err))
	}
}

// worker is one run of this machine as a node for a peer.
type worker struct {
	address string
	stop    context.CancelFunc
	done    chan struct{}
}

// reconcileWorkers starts and stops the node runs to match the pairings switched on here.
func (s *Service) reconcileWorkers(ctx context.Context, running *sync.WaitGroup, working map[int64]worker) {
	if s.config.Work == nil {
		return
	}
	wanted := map[int64]string{}
	for _, peer := range s.snapshot().Peers() {
		// Only a peer that can be connected to: a node moves files over its own calls.
		if peer.State == settings.PeerActive && peer.WorkFor && peer.URL != "" && peer.HasKey {
			wanted[peer.ID] = peer.URL
		}
	}
	for id, one := range working {
		if wanted[id] == one.address {
			continue
		}
		one.stop()
		// Waited for, so two runs never share a temporary folder.
		<-one.done
		delete(working, id)
	}
	for id, address := range wanted {
		if _, found := working[id]; found {
			continue
		}
		key, err := s.config.Settings.PeerKey(id)
		if err != nil {
			s.config.Logger.Warn("cannot work for a paired instance", "peer", id, "error", err)
			continue
		}
		run, stop := context.WithCancel(ctx)
		one := worker{address: address, stop: stop, done: make(chan struct{})}
		working[id] = one
		running.Go(func() {
			defer close(one.done)
			s.config.Work(run, id, address, key)
		})
	}
}
