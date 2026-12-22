package jobs

import (
	"context"
	"sync/atomic"
)

// Operation is a long action run by a request, listed among the running jobs so that a person can follow it and stop it
// between two items; what is done by then stays done.
type Operation struct {
	running  *Running
	id       int64
	progress *Progress
	stopped  atomic.Bool
}

type operationContext struct{}

// Begin lists an operation as running for userID and returns ctx carrying it; a nil Running answers a nil Operation,
// whose methods do nothing.
func (r *Running) Begin(ctx context.Context, name string, userID int64) (context.Context, *Operation) {
	if r == nil {
		return ctx, nil
	}
	now := r.clock.Now()
	progress := &Progress{clock: r.clock, started: now}
	r.mu.Lock()
	defer r.mu.Unlock()
	// Negative, so an operation never takes a stored job's id.
	r.operations--
	operation := &Operation{running: r, id: r.operations, progress: progress}
	r.jobs[operation.id] = runningEntry{job: Job{ID: operation.id, UserID: userID}, name: name, started: now, progress: progress, operation: operation}
	return context.WithValue(ctx, operationContext{}, operation), operation
}

// OperationFrom is the operation ctx belongs to, nil for none.
func OperationFrom(ctx context.Context) *Operation {
	operation, _ := ctx.Value(operationContext{}).(*Operation)
	return operation
}

// Total records how many items there are.
func (o *Operation) Total(total int) {
	if o != nil {
		o.progress.Set(0, int64(total))
	}
}

// Done counts one item as handled.
func (o *Operation) Done() {
	if o != nil {
		o.progress.Add(1)
	}
}

// Stopped says a person asked for no further item to be started.
func (o *Operation) Stopped() bool { return o != nil && o.stopped.Load() }

// End takes the operation off the running list.
func (o *Operation) End() {
	if o != nil {
		o.running.Finish(o.id)
	}
}

// Stop asks the operation with this id to stop, if it is running and userID started it or is zero (an administrator).
func (r *Running) Stop(id, userID int64) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, found := r.jobs[id]
	if !found || entry.operation == nil || (userID != 0 && entry.job.UserID != userID) {
		return false
	}
	entry.operation.stopped.Store(true)
	return true
}
