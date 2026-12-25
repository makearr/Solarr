package scan

import (
	"context"

	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/platform/iogate"
)

// rootReads shares one root's tag reads between this machine, as many at once as without nodes, and the other nodes.
type rootReads struct {
	spread *nodes.Spread
	turns  chan struct{}
}

// elsewhere is how many of a root's reads other nodes can take at once.
func (j *Job) elsewhere(root int64) int {
	if j.slots == nil {
		return 0
	}
	_, remote := j.slots(nodes.GroupScan, root)
	return remote
}

// shared runs one read of a root's files where there is room; with no other node it is simply run here.
func (j *Job) shared(ctx context.Context, root int64, read func(context.Context) error) error {
	if j.elsewhere(root) == 0 {
		return read(ctx)
	}
	made, _ := j.reads.LoadOrStore(root, &rootReads{spread: nodes.NewSpread(), turns: make(chan struct{}, observeConcurrency)})
	reads, _ := made.(*rootReads)
	release := func() { <-reads.turns }
	share := nodes.Share{
		Slots: j.slots, Group: nodes.GroupScan, Away: iogate.Ungated,
		Try: func(context.Context) (func(), bool) {
			select {
			case reads.turns <- struct{}{}:
				return release, true
			default:
				return nil, false
			}
		},
		Wait: func(ctx context.Context) (func(), bool) {
			select {
			case reads.turns <- struct{}{}:
				return release, true
			case <-ctx.Done():
				return nil, false
			}
		},
	}
	ended := make(chan error, 1)
	if err := reads.spread.Go(ctx, root, share, read, func(err error) { ended <- err }); err != nil {
		return err
	}
	return <-ended
}
