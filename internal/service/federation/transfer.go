package federation

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/boundedio"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/internal/platform/pathmatch"
)

// transferTimeout bounds one file, which may be a film over a slow line.
const transferTimeout = 24 * time.Hour

// Pace is the speed limit of one peer, shared by everything fetched from it.
func (s *Service) Pace(peerID int64) *boundedio.Pace {
	peer, found := s.snapshot().Peer(peerID)
	rate := int64(0)
	if found {
		rate = int64(peer.FetchLimitKbps) * 1000
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if have := s.paces[peerID]; have != nil && have.PerSecond() == rate {
		return have
	}
	if s.paces == nil {
		s.paces = map[int64]*boundedio.Pace{}
	}
	s.paces[peerID] = boundedio.NewPace(s.config.Clock, rate)
	return s.paces[peerID]
}

// OpenFile opens a peer's file from byte from on, held to the peer's speed limit.
func (s *Service) OpenFile(ctx context.Context, peerID, mediaObjectID, from int64) (instancelink.Incoming, error) {
	peer, found := s.snapshot().Peer(peerID)
	if !found || peer.State != settings.PeerActive || !s.Online(peerID) {
		return instancelink.Incoming{}, ErrOffline
	}
	remote, err := s.remote(peer, s.reverseOf(peer), transferTimeout)
	if err != nil {
		return instancelink.Incoming{}, err
	}
	incoming, err := remote.File(ctx, mediaObjectID, from)
	if err != nil {
		return instancelink.Incoming{}, fmt.Errorf("federation: %s: %w", peer.Name, err)
	}
	incoming.Body = pacedBody{Reader: s.Pace(peerID).Reader(ctx, incoming.Body), Closer: incoming.Body}
	return incoming, nil
}

// Digest has a peer read one of its files in full, with the time a transfer of it would be given.
func (s *Service) Digest(ctx context.Context, peerID, mediaObjectID int64) (int64, string, error) {
	peer, found := s.snapshot().Peer(peerID)
	if !found || peer.State != settings.PeerActive || !s.Online(peerID) {
		return 0, "", ErrOffline
	}
	remote, err := s.remote(peer, s.reverseOf(peer), transferTimeout)
	if err != nil {
		return 0, "", err
	}
	size, sum, err := remote.Digest(ctx, mediaObjectID)
	if err != nil {
		return 0, "", fmt.Errorf("federation: %s: %w", peer.Name, err)
	}
	return size, sum, nil
}

// SeesBeside asks a peer whether the folder of one of its files shows a proof just written here.
func (s *Service) SeesBeside(ctx context.Context, peerID, mediaObjectID int64, proof pathmatch.Proof) (seen bool, err error) {
	err = s.callWithin(ctx, peerID, detectTimeout, func(ctx context.Context, remote Remote) error {
		seen, err = remote.SeesBeside(ctx, mediaObjectID, proof)
		return err
	})
	return seen, err
}

type pacedBody struct {
	io.Reader
	io.Closer
}

// ErrDamaged is a file that did not arrive as it was said to be.
var ErrDamaged = errors.New("federation: the received file is not the one that was asked for")

// Receipt is what a received file is checked against.
type Receipt struct {
	Size      int64
	QuickHash string
}

// Download brings a file to target, carrying on from what an earlier try left beside it, and accepts it only with the
// size and quick hash expected.
func Download(
	ctx context.Context, fsys fsx.FS, open func(ctx context.Context, from int64) (instancelink.Incoming, error),
	target string, want Receipt, hash func(fsys fsx.FS, path string, size int64) (string, error),
) error {
	part := target + ".part"
	from := int64(0)
	if info, err := fsys.Stat(part); err == nil {
		from = info.Size
	}
	if from > want.Size {
		if err := fsys.Remove(part); err != nil {
			return err
		}
		from = 0
	}
	if from < want.Size {
		if err := receive(ctx, fsys, open, part, from, want.Size); err != nil {
			return err
		}
	}
	got, err := hash(fsys, part, want.Size)
	if err != nil {
		return err
	}
	if info, err := fsys.Stat(part); err != nil || info.Size != want.Size || got != want.QuickHash {
		// What is there cannot be carried on from.
		_ = fsys.Remove(part)
		return ErrDamaged
	}
	return fsys.Rename(part, target)
}

func receive(
	ctx context.Context, fsys fsx.FS, open func(ctx context.Context, from int64) (instancelink.Incoming, error),
	part string, from, size int64,
) (err error) {
	incoming, err := open(ctx, from)
	if err != nil {
		return err
	}
	defer func() { _ = incoming.Body.Close() }()
	if incoming.Size != size {
		return ErrDamaged
	}
	out, err := fsys.Append(part)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := out.Close(); err == nil {
			err = closeErr
		}
	}()
	// One byte past the size shows a longer answer, which the size check then refuses.
	written, err := io.Copy(out, io.LimitReader(incoming.Body, size-from+1))
	if err == nil && from+written < size {
		err = io.ErrUnexpectedEOF
	}
	return err
}
