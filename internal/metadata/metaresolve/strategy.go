package metaresolve

import (
	"context"

	"github.com/makearr/Solarr/internal/platform/parallel"
)

// Answer is what one source said.
type Answer[S, T any] struct {
	Source S
	Value  T
	Err    error
}

// FallThrough asks sources in order and stops at the first answer (ADR-29: proxies first, direct last); a source that panics counts as a failure and the next is asked; ask false skips a source without counting a failure; answered is false when none did, and errs holds every failure in order (none means no source could be asked).
func FallThrough[S, T any](
	ctx context.Context, sources []S, ask func(ctx context.Context, source S) (value T, can bool, err error),
) (answer Answer[S, T], answered bool, errs []error) {
	for _, source := range sources {
		var value T
		var can bool
		err := parallel.Protect(func() (askErr error) {
			value, can, askErr = ask(ctx, source)
			return askErr
		})
		if !can && err == nil {
			continue
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		return Answer[S, T]{Source: source, Value: value}, true, nil
	}
	return Answer[S, T]{}, false, errs
}

// AskAll asks every source at once, each paced by its own rate bucket, and answers each one's reply at its index;
// the caller merges them in its own priority.
func AskAll[S, T any](ctx context.Context, sources []S, ask func(ctx context.Context, source S) (T, error)) []Answer[S, T] {
	answers := make([]Answer[S, T], len(sources))
	errs := parallel.Do(ctx, len(sources), 0, func(ctx context.Context, index int) error {
		value, err := ask(ctx, sources[index])
		answers[index] = Answer[S, T]{Source: sources[index], Value: value}
		return err
	})
	for index, err := range errs {
		answers[index].Source, answers[index].Err = sources[index], err
	}
	return answers
}
