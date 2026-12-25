package nodes

import (
	"context"
	"errors"
	"sync"
)

// Place restricts which nodes an errand may go to, for a caller that shares its work out itself.
type Place uint8

// The places; Anywhere is by priority, as for a single errand.
const (
	Anywhere Place = iota
	BuiltinOnly
	RemoteOnly
)

type placeKey struct{}

// WithPlace marks the errands made with ctx.
func WithPlace(ctx context.Context, place Place) context.Context {
	return context.WithValue(ctx, placeKey{}, place)
}

func placeOf(ctx context.Context) Place {
	place, _ := ctx.Value(placeKey{}).(Place)
	return place
}

// Slots says whether the built-in node takes a group for a root now, and how many errands the other nodes can.
type Slots func(group Group, root int64) (builtin bool, remote int)

// Share is how one stream of items is shared out: the built-in node within the caller's own limit, the other nodes
// within theirs.
type Share struct {
	// Slots is nil where there are no other nodes.
	Slots Slots
	Group Group
	// Try takes a place on this machine without waiting; Wait takes one, or says the item is left for another time.
	Try, Wait func(ctx context.Context) (release func(), ok bool)
	// Away takes off ctx what holds back only work of this machine.
	Away func(ctx context.Context) context.Context
}

// Spread starts items as soon as somebody can take them, so every node's slots are used beside this machine's own.
type Spread struct {
	mu   sync.Mutex
	away int
	// freed is closed, and replaced, whenever a place comes free.
	freed   chan struct{}
	running sync.WaitGroup
}

// NewSpread builds an empty one.
func NewSpread() *Spread { return &Spread{freed: make(chan struct{})} }

// Wait waits for every item started.
func (s *Spread) Wait() { s.running.Wait() }

func (s *Spread) signal() {
	s.mu.Lock()
	defer s.mu.Unlock()
	close(s.freed)
	s.freed = make(chan struct{})
}

func (s *Spread) nextFree() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.freed
}

// Go starts run for one item of a root, waiting for room; done is told how it ended. It fails only when ctx ends.
func (s *Spread) Go(ctx context.Context, root int64, share Share, run func(context.Context) error, done func(error)) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		// Taken before looking, so a place freed in between is not missed.
		freed := s.nextFree()
		builtin, remote := true, 0
		if share.Slots != nil {
			builtin, remote = share.Slots(share.Group, root)
		}
		if remote == 0 {
			// Only this machine: nothing about the item or its turn differs from having no nodes at all.
			release, ok := share.Wait(ctx)
			if ok {
				s.start(release, func() { done(run(ctx)) })
			}
			return ctx.Err()
		}
		if builtin {
			if release, ok := share.Try(ctx); ok {
				s.start(release, func() { done(run(WithPlace(ctx, BuiltinOnly))) })
				return nil
			}
		}
		if s.takeAway(remote) {
			s.start(s.giveAway, func() { done(s.runAway(ctx, share, builtin, run)) })
			return nil
		}
		select {
		case <-freed:
		case <-ctx.Done():
		}
	}
}

// runAway runs an item on another node, and here if none takes it any more.
func (s *Spread) runAway(ctx context.Context, share Share, builtin bool, run func(context.Context) error) error {
	away := WithPlace(ctx, RemoteOnly)
	if share.Away != nil {
		away = share.Away(away)
	}
	err := run(away)
	if !builtin || !errors.Is(err, ErrNoRunner) {
		return err
	}
	release, ok := share.Wait(ctx)
	if !ok {
		return err
	}
	defer release()
	return run(WithPlace(ctx, BuiltinOnly))
}

func (s *Spread) takeAway(limit int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.away >= limit {
		return false
	}
	s.away++
	return true
}

func (s *Spread) giveAway() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.away--
}

func (s *Spread) start(release func(), work func()) {
	s.running.Add(1)
	go func() {
		defer func() {
			release()
			s.signal()
			s.running.Done()
		}()
		work()
	}()
}
