package nodes

import "context"

// Watch is the sign of life of the job an errand is run for.
type Watch interface {
	// Waiting says the job is queued for a node, which is not hanging.
	Waiting(waiting bool)
	Beat()
}

type watchKey struct{}

// WithWatch carries the job's watch to the broker and the runners.
func WithWatch(ctx context.Context, watch Watch) context.Context {
	return context.WithValue(ctx, watchKey{}, watch)
}

func watchOf(ctx context.Context) Watch {
	watch, _ := ctx.Value(watchKey{}).(Watch)
	return watch
}

// Beat records a sign of life for the job ctx belongs to, if it is watched.
func Beat(ctx context.Context) {
	if watch := watchOf(ctx); watch != nil {
		watch.Beat()
	}
}
