// Package iogate shares one disk group's IO between the tasks that want it: each task takes a slot for as long as it
// reads or writes, the most urgent waiter gets the next free one, and a waiter that has waited long enough moves up
// so a steady stream of urgent work cannot starve it.
package iogate

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
)

// Class is how urgent a kind of disk work is; a lower number is more urgent.
type Class int

// The classes, most urgent first (user's order, 2026-11-10).
const (
	ClassPlayback Class = iota
	ClassImport
	ClassRename
	ClassTagWriteback
	ClassDrain
	ClassScan
	ClassProbe
	ClassStatistics
	ClassRecycleBin
	ClassPreviews
	ClassTranscode
	classCount
)

// firstBulk is the first class held one slot short of the group's capacity, so the urgent classes always find room.
const firstBulk = ClassScan

// Options tune a Gate.
type Options struct {
	// Capacity is how many tasks may use a group at once; below 1 is read as 1.
	Capacity func(group string) int
	// AgeStep is how long a waiter waits for each class it moves up.
	AgeStep time.Duration
	// OnWait is told when a task starts waiting on a group, so the caller can measure that disk's latency then and only then.
	OnWait func(group string)
}

// Gate hands out slots per disk group.
type Gate struct {
	clock   clock.Clock
	options Options

	mu     sync.Mutex
	groups map[string]*groupState
}

type groupState struct {
	running map[*holder]struct{}
	// shared is the one turn per class that many small batches of one kind of work hold together.
	shared    map[Class]*holder
	waiting   []*waiter
	lastTouch time.Time
}

type holder struct {
	class Class
	// members counts who holds a shared turn; zero for a turn of one's own.
	members int
}

type waiter struct {
	class   Class
	since   time.Time
	shared  bool
	granted chan *holder
}

// New builds a gate. A zero AgeStep is 30 seconds.
func New(c clock.Clock, options Options) *Gate {
	if options.AgeStep <= 0 {
		options.AgeStep = 30 * time.Second
	}
	return &Gate{clock: c, options: options, groups: map[string]*groupState{}}
}

// Acquire waits for a slot on group and returns the function that gives it back. It fails only when ctx ends first.
func (g *Gate) Acquire(ctx context.Context, group string, class Class) (release func(), err error) {
	return g.acquire(ctx, group, class, false)
}

// AcquireShared is Acquire for work whose process count is bounded elsewhere: every caller of one class shares one slot,
// so batches of a single file do not read one after another. Batches stop joining, and the turn drains, once more urgent
// work waits or less urgent work has waited a whole age step.
func (g *Gate) AcquireShared(ctx context.Context, group string, class Class) (release func(), err error) {
	return g.acquire(ctx, group, class, true)
}

func (g *Gate) acquire(ctx context.Context, group string, class Class, shared bool) (release func(), err error) {
	now := g.clock.Now()
	g.mu.Lock()
	state := g.state(group)
	state.lastTouch = now
	if held := state.shared[class]; shared && held != nil && g.mayJoin(state.waiting, class, now) {
		held.members++
		g.mu.Unlock()
		return func() { g.release(group, held) }, nil
	}
	entry := &waiter{class: class, since: now, shared: shared, granted: make(chan *holder, 1)}
	state.waiting = append(state.waiting, entry)
	g.admitLocked(group, state)
	waiting := len(state.waiting) > 0 && containsWaiter(state.waiting, entry)
	g.mu.Unlock()

	if waiting && g.options.OnWait != nil {
		g.options.OnWait(group)
	}
	select {
	case held := <-entry.granted:
		return func() { g.release(group, held) }, nil
	case <-ctx.Done():
		g.mu.Lock()
		state.waiting = removeWaiter(state.waiting, entry)
		g.mu.Unlock()
		// A grant may have landed between the cancellation and the lock: hand that slot straight back.
		select {
		case held := <-entry.granted:
			g.release(group, held)
		default:
		}
		return nil, ctx.Err()
	}
}

// Idle reports whether nothing has used or waited for the group within the last window: the caller's cue that a
// background check of that disk can be skipped.
func (g *Gate) Idle(group string, window time.Duration) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	state, known := g.groups[group]
	if !known {
		return true
	}
	return len(state.running) == 0 && len(state.waiting) == 0 && g.clock.Now().Sub(state.lastTouch) >= window
}

// QuietFor reports whether nothing waits for the group and nothing but work of the given class holds it: the caller's
// cue that a backlog of its own may use the disk without taking it from anyone else.
func (g *Gate) QuietFor(group string, own Class) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	state, known := g.groups[group]
	if !known {
		return true
	}
	if len(state.waiting) > 0 {
		return false
	}
	for held := range state.running {
		if held.class != own {
			return false
		}
	}
	return true
}

// Waiting is how many tasks wait on the group.
func (g *Gate) Waiting(group string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	if state, known := g.groups[group]; known {
		return len(state.waiting)
	}
	return 0
}

func (g *Gate) state(group string) *groupState {
	state, known := g.groups[group]
	if !known {
		state = &groupState{running: map[*holder]struct{}{}, shared: map[Class]*holder{}}
		g.groups[group] = state
	}
	return state
}

func (g *Gate) release(group string, held *holder) {
	g.mu.Lock()
	defer g.mu.Unlock()
	state := g.state(group)
	state.lastTouch = g.clock.Now()
	if held.members > 1 {
		held.members--
		return
	}
	if state.shared[held.class] == held {
		delete(state.shared, held.class)
	}
	delete(state.running, held)
	g.admitLocked(group, state)
}

// maxPlaybackHolders bounds the stream reads that are admitted without a slot, so a fault cannot open the gate entirely.
const maxPlaybackHolders = 8

// admitLocked starts waiters, most urgent first, for as long as there is room for them. A stream read is small and
// sequential and never waits for a slot; bulk work keeps one slot short of the capacity (but at least one), and a single
// urgent task may share a disk that a shrunk capacity of 1 gives to bulk work.
func (g *Gate) admitLocked(group string, state *groupState) {
	capacity := 1
	if g.options.Capacity != nil {
		capacity = max(1, g.options.Capacity(group))
	}
	now := g.clock.Now()
	for len(state.waiting) > 0 {
		sort.SliceStable(state.waiting, func(i, j int) bool {
			a, b := g.effective(state.waiting[i], now), g.effective(state.waiting[j], now)
			if a != b {
				return a < b
			}
			return state.waiting[i].since.Before(state.waiting[j].since)
		})
		admitted := false
		for i, candidate := range state.waiting {
			held := state.shared[candidate.class]
			switch {
			// Joining beside another kind of waiter would keep the turn held for ever.
			case candidate.shared && held != nil && g.mayJoin(state.waiting, candidate.class, now):
				held.members++
			case candidate.shared && held != nil, !allowed(state, capacity, candidate.class):
				continue
			default:
				held = &holder{class: candidate.class}
				if candidate.shared {
					held.members = 1
					state.shared[candidate.class] = held
				}
				state.running[held] = struct{}{}
			}
			candidate.granted <- held
			state.waiting = append(state.waiting[:i], state.waiting[i+1:]...)
			admitted = true
			break
		}
		if !admitted {
			return
		}
	}
}

// allowed says whether a task of this class may start now.
func allowed(state *groupState, capacity int, class Class) bool {
	var playback, bulk, urgent int
	for held := range state.running {
		switch {
		case held.class == ClassPlayback:
			playback++
		case held.class >= firstBulk:
			bulk++
		default:
			urgent++
		}
	}
	switch {
	case class == ClassPlayback:
		return playback < maxPlaybackHolders
	case class >= firstBulk:
		return bulk+urgent < capacity && bulk < max(1, capacity-1)
	default:
		return bulk+urgent < capacity || (capacity == 1 && urgent == 0)
	}
}

// effective is the class a waiter is treated as having: one better for each AgeStep it has waited, but bulk work never
// ages past the most urgent bulk-adjacent class, so it cannot overtake playback, imports or renames.
func (g *Gate) effective(entry *waiter, now time.Time) int {
	floor := 0
	if entry.class >= firstBulk {
		floor = int(firstBulk) - 1
	}
	return max(floor, int(entry.class)-int(now.Sub(entry.since)/g.options.AgeStep))
}

// mayJoin reports whether a batch may still join its class's shared turn. A less urgent waiter lets it for an age step:
// draining at its first moment made every batch wait for the slowest one running, with nobody gaining a turn sooner.
func (g *Gate) mayJoin(waiting []*waiter, class Class, now time.Time) bool {
	for _, other := range waiting {
		if other.shared && other.class == class {
			continue
		}
		if other.class <= class || now.Sub(other.since) >= g.options.AgeStep {
			return false
		}
	}
	return true
}

func containsWaiter(list []*waiter, entry *waiter) bool {
	for _, candidate := range list {
		if candidate == entry {
			return true
		}
	}
	return false
}

func removeWaiter(list []*waiter, entry *waiter) []*waiter {
	for i, candidate := range list {
		if candidate == entry {
			return append(list[:i], list[i+1:]...)
		}
	}
	return list
}
