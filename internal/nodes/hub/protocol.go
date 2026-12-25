package hub

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/nodes/runner"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// maxBlob bounds the bytes of one picture sent back beside an answer.
const maxBlob = 32 << 20

// Held is one errand a node says it runs.
type Held struct{ Token, ID string }

// Poll is what a node says when it asks for work.
type Poll struct {
	Running  []Held
	TempFree int64
	// Free is the room left under the node's own cap; Capped says it has one.
	Free   int
	Capped bool
}

// Errand is one errand as it is handed out.
type Errand struct {
	Token   string
	ID      string
	Kind    nodes.Kind
	Group   nodes.Group
	Payload []byte
}

// Orders is what a poll is answered with.
type Orders struct {
	Errands []Errand
	Cancel  []string
	Detect  bool
	// Woken answers a poll with nothing else to say: what the node is allowed or where its folders are changed.
	Woken bool
}

func (o Orders) empty() bool {
	return len(o.Errands) == 0 && len(o.Cancel) == 0 && !o.Detect && !o.Woken
}

// Detect asks a node to look for its folders again with its next poll.
func (h *Hub) Detect(node int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.session(node)
	s.detect = true
	s.signal()
}

// Wake answers a node's open poll, after something it should hear changed.
func (h *Hub) Wake(node int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.session(node)
	s.woken = true
	s.signal()
}

// Poll notes what the node runs and waits, up to the poll wait, for something to tell it. A node that may not work is
// answered at once with nothing.
func (h *Hub) Poll(ctx context.Context, node int64, report Poll, mayWork bool) (Orders, error) {
	wait, _, _ := h.config.Waits()
	h.mu.Lock()
	s := h.session(node)
	s.sequence++
	sequence := s.sequence
	s.lastContact = h.config.Clock.Now()
	s.tempFree, s.free, s.capped = report.TempFree, report.Free, report.Capped
	s.polling++
	arrived := s.presence != nodes.Online
	s.presence = nodes.Online
	h.reconcile(node, s, sequence, report.Running)
	h.mu.Unlock()
	if arrived {
		h.config.Seen(node, h.config.Clock.Now())
	}
	// Every poll is news to the broker: the node's room may have grown.
	h.config.Changed()
	defer func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		s.polling--
		s.lastContact = h.config.Clock.Now()
	}()
	if !mayWork {
		return Orders{}, nil
	}

	waiting, stop := context.WithCancel(ctx)
	defer stop()
	expired := make(chan struct{})
	go func() {
		if h.config.Clock.Sleep(waiting, wait) == nil {
			close(expired)
		}
	}()
	for {
		h.mu.Lock()
		orders := h.collect(s, sequence)
		h.mu.Unlock()
		if !orders.empty() {
			return orders, nil
		}
		select {
		case <-s.wake:
		case <-expired:
			return Orders{}, nil
		case <-ctx.Done():
			return Orders{}, ctx.Err()
		}
	}
}

// reconcile squares what the node says it runs with what it was given; h.mu is held.
func (h *Hub) reconcile(node int64, s *session, sequence int, running []Held) {
	reported := map[string]bool{}
	for _, one := range running {
		reported[one.Token] = true
		if _, ours := h.held[one.Token]; ours {
			continue
		}
		if _, known := s.orphans[one.Token]; !known {
			s.orphans[one.Token] = orphan{id: one.ID, since: h.config.Clock.Now()}
		}
	}
	for _, a := range h.of(node) {
		if a.delivered > 0 && a.delivered < sequence && !reported[a.token] && len(a.result) == 0 {
			h.lose(a)
		}
	}
}

// collect takes what is waiting for the node; h.mu is held.
func (h *Hub) collect(s *session, sequence int) Orders {
	orders := Orders{Cancel: s.cancel, Detect: s.detect, Woken: s.woken}
	s.cancel, s.detect, s.woken = nil, false, false
	for _, a := range s.outbox {
		a.delivered = sequence
		orders.Errands = append(orders.Errands, Errand{Token: a.token, ID: a.errand.ID, Kind: a.errand.Kind, Group: a.errand.Group, Payload: a.payload})
	}
	s.outbox = nil
	return orders
}

// Owner is the node an errand token belongs to.
func (h *Hub) Owner(token string) (int64, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if a := h.held[token]; a != nil {
		return a.node, nil
	}
	for node, s := range h.sessions {
		if _, kept := s.orphans[token]; kept {
			return node, ErrNotYet
		}
	}
	return 0, ErrStale
}

func (h *Hub) assignment(token string) (*assignment, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	a := h.held[token]
	if a == nil {
		return nil, ErrStale
	}
	if s := h.sessions[a.node]; s != nil {
		s.lastContact = h.config.Clock.Now()
	}
	return a, nil
}

// Progress records how far an errand is.
func (h *Hub) Progress(token string, done, total int64) error {
	a, err := h.assignment(token)
	if err != nil {
		return err
	}
	h.mu.Lock()
	a.done, a.total = done, total
	h.mu.Unlock()
	if progressing, ok := a.call.(runner.Progressing); ok && progressing.JobProgress() != nil {
		progressing.JobProgress().Set(done, total)
	}
	return nil
}

// Part applies one piece of an errand, and returns once it is applied: the answer is the acknowledgement.
func (h *Hub) Part(ctx context.Context, token string, seq int, piece runner.Part) error {
	a, err := h.assignment(token)
	if err != nil {
		return err
	}
	in := partIn{seq: seq, piece: piece, ack: make(chan error, 1)}
	select {
	case a.parts <- in:
	case <-a.closed:
		return ErrStale
	case <-a.lost:
		return ErrStale
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-in.ack:
		if err != nil {
			return fmt.Errorf("%w: %w", ErrStale, err)
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Result ends an errand with the node's answer or its error.
func (h *Hub) Result(token string, answer []byte, fault *runner.Fault) error {
	a, err := h.assignment(token)
	if err != nil {
		return err
	}
	select {
	case a.result <- resultIn{answer: answer, fault: fault}:
	default:
		// Sent twice: the first one counts.
	}
	return nil
}

// Input is the file of the instance an errand lets its node read under name.
func (h *Hub) Input(token, name string) (string, error) {
	a, err := h.assignment(token)
	if err != nil {
		return "", err
	}
	if index, found := strings.CutPrefix(name, RefName); found {
		refs, ok := a.call.(runner.Referring)
		at, convErr := strconv.Atoi(index)
		if !ok || convErr != nil || at < 0 || at >= len(refs.Inputs()) {
			return "", fmt.Errorf("%w: no file %q", ErrStale, name)
		}
		mapping := nodes.Mapping{Roots: h.config.Roots()}
		return mapping.Path(refs.Inputs()[at])
	}
	if attaching, ok := a.call.(runner.Attaching); ok {
		for _, one := range attaching.Attachments() {
			if one.Name == name {
				return *one.Path, nil
			}
		}
	}
	return "", fmt.Errorf("%w: no file %q", ErrStale, name)
}

// Hash is the content check a file is sent with.
func (h *Hub) Hash(name string, size int64) (string, error) { return h.config.QuickHash(name, size) }

// The file names of an errand: RefName plus a call's input index, and OutputName for what it produced.
const (
	RefName    = "ref-"
	OutputName = "output"
)

// Store takes a file a node sends: a picture of an answer, or the output of an errand at ref.
func (h *Hub) Store(token, name string, ref nodes.Ref, body io.Reader) error {
	a, err := h.assignment(token)
	if err != nil {
		return err
	}
	if blobbing, ok := a.call.(runner.Blobbing); ok {
		for _, blob := range blobbing.Blobs() {
			if blob.Name != name {
				continue
			}
			data, err := io.ReadAll(io.LimitReader(body, maxBlob+1))
			if err != nil {
				return fmt.Errorf("hub: receive %s: %w", name, err)
			}
			if len(data) > maxBlob {
				return fmt.Errorf("hub: %s is larger than %d bytes", name, maxBlob)
			}
			h.mu.Lock()
			defer h.mu.Unlock()
			a.blobs[name] = data
			return nil
		}
	}
	producing, ok := a.call.(runner.Producing)
	if name != OutputName || !ok || !producing.Accepts(ref) {
		return fmt.Errorf("%w: %q is not expected", ErrStale, name)
	}
	mapping := nodes.Mapping{Roots: h.config.Roots()}
	target, err := mapping.Path(ref)
	if err != nil {
		return err
	}
	return receive(h.config.FS, target, a.errand.SizeBytes, body)
}

// errTooLarge refuses an output far larger than what it was made from.
var errTooLarge = errors.New("hub: the output is larger than the errand allows")

func receive(fsys fsx.FS, target string, sourceBytes int64, body io.Reader) error {
	if err := fsys.MkdirAll(path.Dir(target), 0o755); err != nil {
		return fmt.Errorf("hub: receive the output: %w", err)
	}
	out, err := fsys.Create(target)
	if err != nil {
		return fmt.Errorf("hub: receive the output: %w", err)
	}
	limit := int64(1 << 40)
	if sourceBytes > 0 {
		limit = 2*sourceBytes + 1<<30
	}
	written, err := io.Copy(out, io.LimitReader(body, limit+1))
	if err == nil && written > limit {
		err = errTooLarge
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = fsys.Remove(target)
		return fmt.Errorf("hub: receive the output: %w", err)
	}
	return nil
}
