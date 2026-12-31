package nodes

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
)

// ErrNoRunner means no enabled node could ever take the errand; the caller says so and tries again later.
var ErrNoRunner = errors.New("nodes: no node takes this kind of work")

// ErrLost is a runner that went away with the errand; the broker hands it to another.
var ErrLost = errors.New("nodes: the node holding the errand is gone")

// ErrUnseen is a node that no longer sees the files where it had found them, so it began nothing: another one is asked.
var ErrUnseen = errors.New("nodes: the files are not where this node had found them")

// maxLost is how often an errand is handed on before the caller is told, so a file that takes every node down stops.
const maxLost = 3

// Runner executes errands for one node and returns when the errand is done.
type Runner interface {
	Run(ctx context.Context, errand Errand) error
}

// Local runs errands in this process.
type Local struct{}

// Run does the errand here.
func (Local) Run(ctx context.Context, errand Errand) error { return errand.Run(ctx) }

// Broker hands errands to nodes; it lives in memory, so a restart asks again.
type Broker struct {
	states func() []NodeState
	runner func(node int64) Runner

	mu      sync.Mutex
	running map[int64][]Running
	waiting []*waiter
}

type waiter struct {
	errand Errand
	// assigned gets the node the errand goes to; a closed channel without one means nobody can take it any more.
	assigned chan Assignment
}

// NewBroker builds one over the configured nodes and the way to reach each.
func NewBroker(states func() []NodeState, runner func(node int64) Runner) *Broker {
	return &Broker{states: states, runner: runner, running: map[int64][]Running{}}
}

// Do runs the errand on the best node and returns when it is done. A cancelled ctx withdraws it.
func (b *Broker) Do(ctx context.Context, errand Errand) error {
	errand.place = placeOf(ctx)
	for lost := 1; ; lost++ {
		taken, err := b.take(ctx, errand)
		if err != nil {
			return err
		}
		node := taken.Node
		if errand.Assigned != nil {
			errand.Assigned(node, taken.Lane)
		}
		// The node's page counts its conversions by the queue this one was given.
		given := errand
		given.Lane = taken.Lane
		err = b.runner(node).Run(ctx, given)
		b.done(node, errand)
		if errors.Is(err, ErrUnseen) && ctx.Err() == nil {
			errand.refused = append(errand.refused, node)
			continue
		}
		if !errors.Is(err, ErrLost) || errand.Once || lost >= maxLost || ctx.Err() != nil {
			return err
		}
	}
}

// Changed looks at the waiting errands again, after a node was added, switched or came back.
func (b *Broker) Changed() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.schedule()
}

// Waiting counts the errands no node has taken yet, by group.
func (b *Broker) Waiting() map[Group]int {
	b.mu.Lock()
	defer b.mu.Unlock()
	counts := map[Group]int{}
	for _, one := range b.waiting {
		counts[one.errand.Group]++
	}
	return counts
}

// Running is what each node holds now.
func (b *Broker) Running() map[int64][]Running {
	b.mu.Lock()
	defer b.mu.Unlock()
	held := make(map[int64][]Running, len(b.running))
	for node, running := range b.running {
		held[node] = slices.Clone(running)
	}
	return held
}

func (b *Broker) take(ctx context.Context, errand Errand) (Assignment, error) {
	b.mu.Lock()
	one := &waiter{errand: errand, assigned: make(chan Assignment, 1)}
	b.waiting = append(b.waiting, one)
	b.schedule()
	queued := len(one.assigned) == 0
	b.mu.Unlock()

	// Waiting for a free node is not hanging.
	if watch := watchOf(ctx); queued && watch != nil {
		watch.Waiting(true)
		defer watch.Waiting(false)
	}

	select {
	case taken, ok := <-one.assigned:
		if !ok {
			return Assignment{}, fmt.Errorf("%w: %s", ErrNoRunner, errand.Group)
		}
		return taken, nil
	case <-ctx.Done():
		b.mu.Lock()
		defer b.mu.Unlock()
		b.waiting = slices.DeleteFunc(b.waiting, func(w *waiter) bool { return w == one })
		// It may have been assigned between the cancel and the lock.
		select {
		case taken, ok := <-one.assigned:
			if ok {
				b.release(taken.Node, errand)
				b.schedule()
			}
		default:
		}
		return Assignment{}, ctx.Err()
	}
}

func (b *Broker) done(node int64, errand Errand) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.release(node, errand)
	b.schedule()
}

func (b *Broker) release(node int64, errand Errand) {
	held := b.running[node]
	if at := slices.IndexFunc(held, func(r Running) bool { return r.ID == errand.ID && r.Group == errand.Group }); at >= 0 {
		b.running[node] = slices.Delete(held, at, at+1)
	}
}

// schedule assigns what it can; b.mu is held.
func (b *Broker) schedule() {
	if len(b.waiting) == 0 {
		return
	}
	states := b.states()
	for index := range states {
		states[index].Running = b.running[states[index].ID]
	}
	waiting := make([]Errand, len(b.waiting))
	for index, one := range b.waiting {
		waiting[index] = one.errand
	}
	gone := make([]bool, len(b.waiting))
	for _, assignment := range Assign(waiting, states) {
		errand := waiting[assignment.Errand]
		b.running[assignment.Node] = append(b.running[assignment.Node], Running{ID: errand.ID, Kind: errand.Kind, Group: errand.Group, Lane: assignment.Lane, Work: errand.Work})
		b.waiting[assignment.Errand].assigned <- assignment
		gone[assignment.Errand] = true
	}
	kept := b.waiting[:0]
	for index, one := range b.waiting {
		switch {
		case gone[index]:
		case !slices.ContainsFunc(states, func(node NodeState) bool { _, ok := could(node, one.errand); return ok }):
			close(one.assigned)
		default:
			kept = append(kept, one)
		}
	}
	clear(b.waiting[len(kept):])
	b.waiting = kept
}

// Slots says who could take errands of a group for a root now: the built-in node, and how many at once the others.
func (b *Broker) Slots(group Group, root int64) (builtin bool, remote int) {
	b.mu.Lock()
	states := b.states()
	b.mu.Unlock()
	errand := Errand{Group: group, Root: root, Transferable: group != GroupFiles}
	for _, node := range states {
		if _, ok := could(node, errand); !ok || node.Paused || !node.Online {
			continue
		}
		if node.Builtin {
			builtin = true
			continue
		}
		slots := node.MaxParallel
		if node.Capped {
			slots = min(slots, node.Cap)
		}
		remote += max(0, slots)
	}
	return builtin, remote
}
