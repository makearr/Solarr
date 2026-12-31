package artwork

import (
	"context"
	"sync/atomic"
)

// decodeBudget is the source pixels held decoded at once, about 400 MB: the slots alone would let each hold a picture
// of maxDecodePixels.
var decodeBudget = newPixelBudget(maxDecodePixels)

// pixelBudget lets pictures in by size, in the order they asked, so a large one is not overtaken for ever.
type pixelBudget struct {
	total    int64
	used     atomic.Int64
	turn     chan struct{}
	released chan struct{}
}

func newPixelBudget(total int64) *pixelBudget {
	return &pixelBudget{total: total, turn: make(chan struct{}, 1), released: make(chan struct{}, 1)}
}

// take waits until pixels fit; one picture alone always does. The caller's ctx ending returns at once.
func (b *pixelBudget) take(ctx context.Context, pixels int64) (release func(), err error) {
	select {
	case b.turn <- struct{}{}:
		defer func() { <-b.turn }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	pixels = min(pixels, b.total)
	for b.used.Load()+pixels > b.total {
		select {
		case <-b.released:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	b.used.Add(pixels)
	return func() {
		b.used.Add(-pixels)
		select {
		case b.released <- struct{}{}:
		default:
		}
	}, nil
}
