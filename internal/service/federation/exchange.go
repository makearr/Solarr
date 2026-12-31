package federation

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/instancelink"
)

const (
	// exchangeWait bounds one page, which is far larger than a single question.
	exchangeWait = time.Minute
	// exchangePages bounds one pass; the next one carries on.
	exchangePages = 100
)

// Kept is the page of cached answers a paired instance is handed, after a place.
func (s *Service) Kept(ctx context.Context, after instancelink.AnswerPlace) ([]instancelink.KeptAnswer, error) {
	if s.config.Kept == nil {
		return nil, nil
	}
	return s.config.Kept(ctx, after)
}

// Picture asks every peer that shares metadata, side by side, for a picture it keeps; the first to have it answers.
func (s *Service) Picture(ctx context.Context, address string) ([]byte, bool) {
	var (
		mu    sync.Mutex
		asked sync.WaitGroup
		found []byte
	)
	for _, peer := range s.snapshot().Peers() {
		if peer.State != settings.PeerActive || !peer.ShareMetadata || !s.Online(peer.ID) {
			continue
		}
		asked.Go(func() {
			// The bound is the caller's here, so running into it says nothing about the peer.
			bounded, cancel := context.WithTimeout(ctx, questionWait)
			defer cancel()
			_ = s.Call(bounded, peer.ID, func(ctx context.Context, remote Remote) error {
				data, has, err := remote.Picture(ctx, address)
				if err != nil || !has {
					return err
				}
				mu.Lock()
				defer mu.Unlock()
				found = data
				return nil
			})
		})
	}
	asked.Wait()
	return found, found != nil
}

// KeptPicture is a picture this instance keeps, for a paired one.
func (s *Service) KeptPicture(ctx context.Context, address string) ([]byte, bool) {
	if s.config.KeptPicture == nil {
		return nil, false
	}
	return s.config.KeptPicture(ctx, address)
}

// Exchange takes over what every peer that shares metadata has looked up since the last time, in pages, so it is not
// asked for one by one. A peer that does not hand it over is left to the single questions.
func (s *Service) Exchange(ctx context.Context) error {
	if s.config.Keep == nil {
		return nil
	}
	var failed []error
	for _, peer := range s.snapshot().Peers() {
		if peer.State != settings.PeerActive || !peer.ShareMetadata || !s.Online(peer.ID) || s.skewed(peer.ID) {
			continue
		}
		if err := s.exchange(ctx, peer); err != nil && !errors.Is(err, instancelink.ErrRefused) {
			failed = append(failed, fmt.Errorf("federation: answers of %s: %w", peer.Name, err))
		}
	}
	return errors.Join(failed...)
}

func (s *Service) exchange(ctx context.Context, peer settings.Peer) error {
	place := parsePlace(peer.AnswersCursor)
	for range exchangePages {
		var page []instancelink.KeptAnswer
		err := s.callWithin(ctx, peer.ID, exchangeWait, func(ctx context.Context, remote Remote) (err error) {
			page, err = remote.Answers(ctx, place)
			return err
		})
		if err != nil || len(page) == 0 {
			return err
		}
		if err := s.config.Keep(ctx, page); err != nil {
			return err
		}
		s.count(peer.ID, Borrowing{Answered: int64(len(page))})
		last := page[len(page)-1]
		place = instancelink.AnswerPlace{FetchedAt: last.FetchedAt.Unix(), Kind: last.Kind, ID: last.ID}
		if err := s.config.Settings.SetPeerAnswersCursor(ctx, peer.ID, formatPlace(place)); err != nil {
			return err
		}
	}
	return nil
}

func formatPlace(place instancelink.AnswerPlace) string {
	return strconv.FormatInt(place.FetchedAt, 10) + "\x1f" + place.Kind + "\x1f" + place.ID
}

// parsePlace reads a stored place; anything else starts over.
func parsePlace(stored string) instancelink.AnswerPlace {
	parts := strings.SplitN(stored, "\x1f", 3)
	if len(parts) != 3 {
		return instancelink.AnswerPlace{}
	}
	at, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return instancelink.AnswerPlace{}
	}
	return instancelink.AnswerPlace{FetchedAt: at, Kind: parts[1], ID: parts[2]}
}
