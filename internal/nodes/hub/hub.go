// Package hub is the instance's side of the node protocol: what each worker node holds, hears and answers. It keeps
// everything in memory; after a restart the jobs ask again.
package hub

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/nodes/runner"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

var (
	// ErrStale is a token nobody holds any more: the errand was finished, withdrawn or given to another node.
	ErrStale = errors.New("hub: the errand is no longer yours")
	// ErrNotYet is an answer for an errand from before a restart that no job has asked for again.
	ErrNotYet = errors.New("hub: nobody has asked for this errand again yet")
)

// orphanKept is how long work from before a restart waits for its job to ask again.
const orphanKept = 120 * time.Second

// sweepEvery is how often nodes are checked for having gone.
const sweepEvery = 5 * time.Second

// fresh is how long after its last poll a node without one open still gets work.
const fresh = 10 * time.Second

// Config is what the hub needs of the instance.
type Config struct {
	Clock clock.Clock
	FS    fsx.FS
	// Roots are the root folders by id.
	Roots func() map[int64]string
	// Waits are the poll wait, and the quiet after which a node is unreachable and offline.
	Waits func() (poll, unreachable, grace time.Duration)
	// QuickHash is the content check a sent file carries.
	QuickHash func(name string, size int64) (string, error)
	// Changed is told when a node can take work it could not before, or no longer can.
	Changed func()
	// Seen notes a node's last contact when its presence changes.
	Seen func(node int64, at time.Time)
}

// Hub holds the sessions of the remote nodes.
type Hub struct {
	config Config

	mu       sync.Mutex
	sessions map[int64]*session
	held     map[string]*assignment
}

// New builds an empty hub.
func New(config Config) *Hub {
	return &Hub{config: config, sessions: map[int64]*session{}, held: map[string]*assignment{}}
}

type session struct {
	polling     int
	sequence    int
	lastContact time.Time
	presence    nodes.Presence
	tempFree    int64
	// free is what the node's own cap still has room for; capped says it has one.
	free   int
	capped bool
	wake   chan struct{}

	outbox  []*assignment
	cancel  []string
	detect  bool
	woken   bool
	orphans map[string]orphan
}

type orphan struct {
	id    string
	since time.Time
}

type assignment struct {
	token  string
	node   int64
	errand nodes.Errand
	call   runner.Call
	// payload is the call as it was sent.
	payload []byte
	// delivered is the poll that handed it out; zero is not yet.
	delivered int
	nextPart  int
	done      int64
	total     int64
	blobs     map[string][]byte

	parts  chan partIn
	result chan resultIn
	lost   chan struct{}
	closed chan struct{}
}

type partIn struct {
	seq   int
	piece runner.Part
	ack   chan error
}

type resultIn struct {
	answer []byte
	fault  *runner.Fault
}

func newToken() string {
	var b [16]byte
	// crypto/rand does not fail on the systems Solarr runs on.
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// session finds or starts a node's; h.mu is held.
func (h *Hub) session(node int64) *session {
	s := h.sessions[node]
	if s == nil {
		s = &session{wake: make(chan struct{}, 1), orphans: map[string]orphan{}, presence: nodes.Offline}
		h.sessions[node] = s
	}
	return s
}

func (s *session) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Runner runs errands on one remote node.
func (h *Hub) Runner(node int64) nodes.Runner { return remote{hub: h, node: node} }

type remote struct {
	hub  *Hub
	node int64
}

// Run hands the errand to the node and applies what comes back to the caller's call.
func (r remote) Run(ctx context.Context, errand nodes.Errand) error {
	call, ok := errand.Work.(runner.Call)
	if !ok {
		return fmt.Errorf("hub: %s cannot be sent to a node", errand.Kind)
	}
	payload, err := runner.Encode(call)
	if err != nil {
		return fmt.Errorf("hub: %s: %w", errand.Kind, err)
	}
	a := &assignment{
		node: r.node, errand: errand, call: call, payload: payload, blobs: map[string][]byte{},
		parts: make(chan partIn), result: make(chan resultIn, 1), lost: make(chan struct{}), closed: make(chan struct{}),
	}
	r.hub.give(a)
	defer r.hub.end(a)
	for {
		select {
		case in := <-a.parts:
			err := apply(ctx, a, in)
			in.ack <- err
			if err != nil {
				r.hub.withdraw(a)
				return err
			}
		case in := <-a.result:
			return finish(a, in)
		case <-a.lost:
			// An answer that arrived before the node went counts.
			select {
			case in := <-a.result:
				return finish(a, in)
			default:
				return nodes.ErrLost
			}
		case <-ctx.Done():
			r.hub.withdraw(a)
			return ctx.Err()
		}
	}
}

func apply(ctx context.Context, a *assignment, in partIn) error {
	// A part sent again after a lost answer is already applied.
	if in.seq < a.nextPart {
		return nil
	}
	streamer, ok := a.call.(runner.Streamer)
	if !ok {
		return fmt.Errorf("hub: %s does not answer in parts", a.errand.Kind)
	}
	if err := streamer.Take(ctx, in.piece); err != nil {
		return err
	}
	a.nextPart = in.seq + 1
	nodes.Beat(ctx)
	return nil
}

func finish(a *assignment, in resultIn) error {
	if in.fault != nil {
		return in.fault.Err()
	}
	if err := runner.Accept(a.call, in.answer); err != nil {
		return err
	}
	if blobbing, ok := a.call.(runner.Blobbing); ok {
		for _, blob := range blobbing.Blobs() {
			*blob.Data = a.blobs[blob.Name]
		}
	}
	return nil
}

func (h *Hub) give(a *assignment) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.session(a.node)
	// Work the node still holds from before a restart is taken over rather than sent again.
	for token, one := range s.orphans {
		if one.id == a.errand.ID {
			delete(s.orphans, token)
			a.token, a.delivered = token, s.sequence
			h.held[token] = a
			return
		}
	}
	a.token = newToken()
	h.held[a.token] = a
	s.outbox = append(s.outbox, a)
	s.signal()
}

func (h *Hub) end(a *assignment) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.held, a.token)
	if s := h.sessions[a.node]; s != nil {
		s.outbox = slices.DeleteFunc(s.outbox, func(one *assignment) bool { return one == a })
	}
	close(a.closed)
}

// withdraw tells the node to stop an errand it was sent.
func (h *Hub) withdraw(a *assignment) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s := h.sessions[a.node]; s != nil && a.delivered > 0 {
		s.cancel = append(s.cancel, a.token)
		s.signal()
	}
}

// lose takes an errand back from its node; h.mu is held.
func (h *Hub) lose(a *assignment) {
	if h.held[a.token] != a {
		return
	}
	delete(h.held, a.token)
	close(a.lost)
}

// of lists what a node holds; h.mu is held.
func (h *Hub) of(node int64) []*assignment {
	var out []*assignment
	for _, a := range h.held {
		if a.node == node {
			out = append(out, a)
		}
	}
	slices.SortFunc(out, func(x, y *assignment) int { return cmp.Compare(x.token, y.token) })
	return out
}

// StopWork takes everything a node runs away from it, for other nodes to do.
func (h *Hub) StopWork(node int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.session(node)
	for _, a := range h.of(node) {
		if a.delivered > 0 {
			s.cancel = append(s.cancel, a.token)
		}
		h.lose(a)
	}
	s.outbox = nil
	s.signal()
}

// Forget drops a removed node's session.
func (h *Hub) Forget(node int64) {
	h.StopWork(node)
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.sessions, node)
}

// Run notices nodes that have gone until ctx ends.
func (h *Hub) Run(ctx context.Context) {
	ticker := h.config.Clock.NewTicker(sweepEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C():
			h.Sweep()
		}
	}
}

// Sweep judges every node's presence once, and takes its work from one that is offline.
func (h *Hub) Sweep() {
	now := h.config.Clock.Now()
	_, unreachable, grace := h.config.Waits()
	h.mu.Lock()
	changed := false
	seen := map[int64]time.Time{}
	for node, s := range h.sessions {
		presence := nodes.Liveness(now, s.lastContact, unreachable, grace)
		if s.polling > 0 {
			presence = nodes.Online
		}
		for token, one := range s.orphans {
			if now.Sub(one.since) > orphanKept {
				delete(s.orphans, token)
				s.cancel = append(s.cancel, token)
				s.signal()
			}
		}
		if presence == s.presence {
			continue
		}
		s.presence, changed = presence, true
		if !s.lastContact.IsZero() {
			seen[node] = s.lastContact
		}
		if presence == nodes.Offline {
			for _, a := range h.of(node) {
				h.lose(a)
			}
			s.outbox, s.cancel = nil, nil
		}
	}
	h.mu.Unlock()
	for node, at := range seen {
		h.config.Seen(node, at)
	}
	if changed {
		h.config.Changed()
	}
}

// Status is how a remote node stands now.
type Status struct {
	Presence    nodes.Presence
	LastContact time.Time
	// Ready says new work would be picked up at once.
	Ready    bool
	TempFree int64
	// Free is what the node's own cap has room for, beside what it was given; Capped says it has one.
	Free   int
	Capped bool
}

// Status reports one node; a node never heard from is offline.
func (h *Hub) Status(node int64) Status {
	now := h.config.Clock.Now()
	_, unreachable, grace := h.config.Waits()
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessions[node]
	if s == nil {
		return Status{Presence: nodes.Offline}
	}
	status := Status{
		Presence: nodes.Liveness(now, s.lastContact, unreachable, grace), LastContact: s.lastContact,
		Ready: s.polling > 0 || (!s.lastContact.IsZero() && now.Sub(s.lastContact) <= fresh), TempFree: s.tempFree,
		Free: s.free, Capped: s.capped,
	}
	if s.polling > 0 {
		status.Presence = nodes.Online
	}
	return status
}

// Work is one errand a node holds, for the screens.
type Work struct {
	Kind  nodes.Kind
	Group nodes.Group
	File  string
	// Lane is the queue a conversion runs in; empty for other work.
	Lane        string
	Done, Total int64
}

// Working lists what a node holds now.
func (h *Hub) Working(node int64) []Work {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []Work
	for _, a := range h.of(node) {
		work := WorkOf(a.errand.Kind, a.errand.Group, a.errand.Lane, a.call)
		work.Done, work.Total = a.done, a.total
		out = append(out, work)
	}
	return out
}

// WorkOf describes a call by the first file it reads.
func WorkOf(kind nodes.Kind, group nodes.Group, lane string, call any) Work {
	work := Work{Kind: kind, Group: group, Lane: lane}
	if refs, ok := call.(runner.Referring); ok && len(refs.Inputs()) > 0 {
		work.File = refs.Inputs()[0].Rel
	}
	return work
}
