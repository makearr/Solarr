package scan

import (
	"context"
	"errors"

	"github.com/makearr/Solarr/internal/platform/parallel"
)

// observeConcurrency is how many directories are identified at once. Identification waits on
// metadata lookups of 0.4-1.1s each (BrainzMash, measured 2026-09-27), not the disk or the
// database; eight in flight stays under its 10 requests a second, which the limiter enforces.
const observeConcurrency = 8

// observeWindow bounds the directories finished but not yet advanced past, so one slow directory
// no longer idles every other slot while the cursor waits for it (head-of-line blocking).
const observeWindow = 8 * observeConcurrency

// pipeline observes up to observeConcurrency batches at once and advances the cursor strictly in
// walk order, so a restart resumes after the last batch that, with every one before it, committed.
type pipeline struct {
	// work is what batches are identified and the cursor advanced under: the job's own context, which outlives the
	// slice, so a slice that ends starts nothing new but finishes what it began instead of throwing the lookups away.
	work     context.Context
	observe  func(ctx context.Context, batch Batch) error
	advance  func(ctx context.Context, directory string, files int64) error
	window   []pending
	running  int
	finished chan struct{}
	failed   error
	// unadvanced counts the settled files of a directory the cursor may not pass yet.
	unadvanced int64
}

type pending struct {
	directory string
	partial   bool
	files     int64
	done      chan error
}

// submit starts one batch once a slot and window room are free, advancing past every finished
// batch at the head of the window on the way; ctx is the walk's, and once it ends no batch is started.
func (p *pipeline) submit(ctx context.Context, batch Batch) error {
	if p.finished == nil {
		p.finished = make(chan struct{}, observeWindow)
	}
	for {
		if err := p.advanceFinished(p.work); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if p.running < observeConcurrency && len(p.window) < observeWindow {
			break
		}
		select {
		case <-p.finished:
			p.running--
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	slot := pending{directory: batch.Directory, partial: batch.Partial, files: int64(len(batch.Files)), done: make(chan error, 1)}
	p.window = append(p.window, slot)
	p.running++
	go func() {
		// A panic while identifying one directory fails the scan slice, which resumes from its cursor, instead of ending the process.
		slot.done <- parallel.Protect(func() error { return p.observe(p.work, batch) })
		p.finished <- struct{}{}
	}()
	return nil
}

// advanceFinished advances past the head of the window for as long as its batches are done.
func (p *pipeline) advanceFinished(ctx context.Context) error {
	if p.failed != nil {
		return p.failed
	}
	for len(p.window) > 0 {
		select {
		case err := <-p.window[0].done:
			if err := p.settleOldest(ctx, err); err != nil {
				return err
			}
		default:
			return nil
		}
	}
	return nil
}

// finishOldest waits for the oldest batch and advances the cursor past it.
func (p *pipeline) finishOldest(ctx context.Context) error {
	return p.settleOldest(ctx, <-p.window[0].done)
}

// settleOldest removes the oldest batch, whose outcome is observed, and advances past it.
func (p *pipeline) settleOldest(ctx context.Context, observed error) error {
	oldest := p.window[0]
	p.window = p.window[1:]
	if observed != nil {
		p.failed = observed
		return observed
	}
	p.unadvanced += oldest.files
	if oldest.partial {
		return nil
	}
	files := p.unadvanced
	p.unadvanced = 0
	if err := p.advance(ctx, oldest.directory, files); err != nil {
		p.failed = err
		return err
	}
	return nil
}

// wait finishes every batch still in flight; after a failure none of the later ones advances the
// cursor, but every one is still waited for, so nothing writes after the scan has returned.
func (p *pipeline) wait(ctx context.Context) error {
	var errs []error
	for len(p.window) > 0 {
		if p.failed != nil {
			oldest := p.window[0]
			p.window = p.window[1:]
			if err := <-oldest.done; err != nil {
				errs = append(errs, err)
			}
			continue
		}
		if err := p.finishOldest(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	if p.failed != nil && len(errs) == 0 {
		return p.failed
	}
	return errors.Join(errs...)
}
