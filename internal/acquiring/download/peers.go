package download

import (
	"context"
	"sync"
	"time"
)

const (
	peerMemory = time.Hour
	maxPeers   = 512
)

// PeerSpeeds remembers for an hour how fast each peer's transfers ran; a nil one remembers nothing.
type PeerSpeeds struct {
	mu   sync.Mutex
	seen map[string]peerSpeed
}

type peerSpeed struct {
	bytesPerSec int64
	at          time.Time
}

// Observe records peer's speed as of at, forgetting the longest unseen peer when full.
func (p *PeerSpeeds) Observe(peer string, bytesPerSec int64, at time.Time) {
	if p == nil || bytesPerSec <= 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.seen == nil {
		p.seen = map[string]peerSpeed{}
	}
	if _, known := p.seen[peer]; !known && len(p.seen) >= maxPeers {
		var oldest string
		for name, each := range p.seen {
			if oldest == "" || each.at.Before(p.seen[oldest].at) {
				oldest = name
			}
		}
		delete(p.seen, oldest)
	}
	p.seen[peer] = peerSpeed{bytesPerSec: bytesPerSec, at: at}
}

// Of answers the speed last observed for peer within the hour before at.
func (p *PeerSpeeds) Of(peer string, at time.Time) (int64, bool) {
	if p == nil {
		return 0, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	each, known := p.seen[peer]
	if !known || at.Sub(each.at) > peerMemory {
		return 0, false
	}
	return each.bytesPerSec, true
}

// OfflineError is what a download carries while its client is signed out of the network it downloads from.
const OfflineError = "slskd is not logged in to Soulseek; the download waits"

// Retrier is a client that can ask again for the files of a download that failed while it was signed out.
type Retrier interface {
	Retry(ctx context.Context, clientRef string) error
}

// Retry implements Retrier when the client underneath does.
func (b directBase) Retry(ctx context.Context, clientRef string) error {
	if retrier, ok := b.client.(Retrier); ok {
		return retrier.Retry(ctx, clientRef)
	}
	return ErrNotSupported
}
