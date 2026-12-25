package boundedio

import (
	"context"
	"io"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
)

// Pace holds transfers that share it to a number of bytes a second; nil or zero holds nothing.
type Pace struct {
	clock     clock.Clock
	perSecond int64

	mu    sync.Mutex
	ready time.Time
}

// NewPace builds a pace of perSecond bytes.
func NewPace(source clock.Clock, perSecond int64) *Pace {
	return &Pace{clock: source, perSecond: perSecond}
}

// PerSecond is the pace's rate.
func (p *Pace) PerSecond() int64 {
	if p == nil {
		return 0
	}
	return p.perSecond
}

// Wait holds the caller until n more bytes are due.
func (p *Pace) Wait(ctx context.Context, n int) error {
	if p == nil || p.perSecond <= 0 || n <= 0 {
		return nil
	}
	p.mu.Lock()
	now := p.clock.Now()
	if p.ready.Before(now) {
		p.ready = now
	}
	p.ready = p.ready.Add(time.Duration(float64(n) / float64(p.perSecond) * float64(time.Second)))
	wait := p.ready.Sub(now)
	p.mu.Unlock()
	return p.clock.Sleep(ctx, wait)
}

// Reader reads r no faster than the pace.
func (p *Pace) Reader(ctx context.Context, r io.Reader) io.Reader {
	if p == nil || p.perSecond <= 0 {
		return r
	}
	return &paced{ctx: ctx, pace: p, from: r}
}

type paced struct {
	ctx  context.Context
	pace *Pace
	from io.Reader
}

func (r *paced) Read(buffer []byte) (int, error) {
	if limit := r.pace.perSecond; int64(len(buffer)) > limit {
		buffer = buffer[:limit]
	}
	n, err := r.from.Read(buffer)
	if waitErr := r.pace.Wait(r.ctx, n); waitErr != nil {
		return n, waitErr
	}
	return n, err
}
