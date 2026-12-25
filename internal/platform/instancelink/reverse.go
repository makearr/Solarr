package instancelink

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
)

// The bounds of one instance's reverse link: how long a poll is held open and how much may wait.
const (
	PollWait    = 25 * time.Second
	maxPolls    = 4
	maxWaiting  = 8
	maxSentBody = 4 << 20
	// openGrace keeps the link counted as open between one poll's answer and the next poll.
	openGrace = 10 * time.Second
)

var (
	// ErrLinkBusy is more waiting on the link than it holds.
	ErrLinkBusy = errors.New("instancelink: too much is waiting on the other instance's connection")
	// ErrLinkGone is an answer to a call nobody waits for any more.
	ErrLinkGone = errors.New("instancelink: nothing waits for this answer")
)

// Request is one call queued for a side that cannot be connected to, which fetches it itself.
type Request struct {
	ID     string
	Method string
	// Path is the path and query from the API prefix on.
	Path   string
	Header http.Header
	Body   []byte
}

// Reverse carries calls to an instance that only connects outwards: it queues them until that side's poll fetches them.
type Reverse struct {
	clock clock.Clock

	mu       sync.Mutex
	queue    []*pending
	waiting  map[string]*pending
	arrived  chan struct{}
	polls    int
	lastPoll time.Time
	next     int64
}

type pending struct {
	request Request
	answer  chan *http.Response
}

// NewReverse builds the queue for one instance.
func NewReverse(c clock.Clock) *Reverse {
	return &Reverse{clock: c, waiting: map[string]*pending{}, arrived: make(chan struct{})}
}

// Open says whether the other side is fetching calls.
func (r *Reverse) Open() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.polls > 0 || (!r.lastPoll.IsZero() && r.clock.Since(r.lastPoll) < openGrace)
}

// Opening notes a poll about to begin, so a call may be queued for it.
func (r *Reverse) Opening() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lastPoll = r.clock.Now()
}

// RoundTrip queues the request and waits for the other side's answer, so a Client works over it unchanged.
func (r *Reverse) RoundTrip(request *http.Request) (*http.Response, error) {
	var body []byte
	if request.Body != nil {
		defer func() { _ = request.Body.Close() }()
		read, err := io.ReadAll(io.LimitReader(request.Body, maxSentBody+1))
		if err != nil {
			return nil, fmt.Errorf("instancelink: read the call: %w", err)
		}
		if len(read) > maxSentBody {
			return nil, errors.New("instancelink: the call is too large for the reverse link")
		}
		body = read
	}
	one := &pending{answer: make(chan *http.Response, 1)}
	r.mu.Lock()
	if len(r.waiting) >= maxWaiting {
		r.mu.Unlock()
		return nil, ErrLinkBusy
	}
	r.next++
	one.request = Request{
		ID: strconv.FormatInt(r.next, 10), Method: request.Method, Path: request.URL.RequestURI(),
		Header: request.Header.Clone(), Body: body,
	}
	r.waiting[one.request.ID] = one
	r.queue = append(r.queue, one)
	close(r.arrived)
	r.arrived = make(chan struct{})
	r.mu.Unlock()

	select {
	case response := <-one.answer:
		response.Request = request
		return response, nil
	case <-request.Context().Done():
		r.mu.Lock()
		delete(r.waiting, one.request.ID)
		r.queue = slices.DeleteFunc(r.queue, func(queued *pending) bool { return queued == one })
		r.mu.Unlock()
		// An answer that crossed the deadline is released, or its sender would wait for a reader.
		select {
		case response := <-one.answer:
			_ = response.Body.Close()
		default:
		}
		return nil, request.Context().Err()
	}
}

// Poll answers the queued calls, waiting up to PollWait for one.
func (r *Reverse) Poll(ctx context.Context) ([]Request, error) {
	r.mu.Lock()
	if r.polls >= maxPolls {
		r.mu.Unlock()
		return nil, ErrLinkBusy
	}
	r.polls++
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.polls--
		r.lastPoll = r.clock.Now()
		r.mu.Unlock()
	}()
	timer := r.clock.NewTimer(PollWait)
	defer timer.Stop()
	for {
		r.mu.Lock()
		taken := make([]Request, 0, len(r.queue))
		for _, queued := range r.queue {
			taken = append(taken, queued.request)
		}
		r.queue = nil
		arrived := r.arrived
		r.mu.Unlock()
		if len(taken) > 0 {
			return taken, nil
		}
		select {
		case <-arrived:
		case <-timer.C():
			return taken, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// Answer hands the other side's answer to the caller, and returns once the body is read: it is streamed, never held.
func (r *Reverse) Answer(ctx context.Context, id string, status int, header http.Header, body io.Reader) error {
	handed := &handover{Reader: body, done: make(chan struct{})}
	response := &http.Response{
		StatusCode: status, Status: http.StatusText(status), Header: header, Body: handed, ContentLength: -1,
		Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
	}
	if length, err := strconv.ParseInt(header.Get("Content-Length"), 10, 64); err == nil {
		response.ContentLength = length
	}
	if response.Header == nil {
		response.Header = http.Header{}
	}
	r.mu.Lock()
	one, found := r.waiting[id]
	if found {
		delete(r.waiting, id)
		one.answer <- response
	}
	r.mu.Unlock()
	if !found {
		return ErrLinkGone
	}
	select {
	case <-handed.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type handover struct {
	io.Reader
	once sync.Once
	done chan struct{}
}

func (h *handover) Close() error {
	h.once.Do(func() { close(h.done) })
	return nil
}

// emptyBody is a request body for a call that carries none.
func emptyBody(body []byte) io.Reader { return bytes.NewReader(body) }
