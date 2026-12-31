// Package aliasfill reads once more what the library held before every provider's other names were kept.
package aliasfill

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// JobType is one run of the fill.
const JobType = jobs.Type("aliasfill.run")

// Definition declares the run: background metadata work, resumed by the next run.
var Definition = jobs.Definition{Name: "Reading other names of titles already in the library", Type: JobType, Pool: jobs.PoolMetadata, Mutating: true, MaxAttempts: 1}

// perRun bounds one hourly run, so a large library is spread over days.
const perRun = 40

// retryAfter is how soon an item is read again after its source did not answer.
const retryAfter = 24 * time.Hour

// Backlog is the list of what is still to read.
type Backlog interface {
	Due(ctx context.Context, now time.Time, limit int) ([]library.BacklogItem, error)
	Done(ctx context.Context, item library.BacklogItem) error
	PutOff(ctx context.Context, item library.BacklogItem, until time.Time) error
}

// Service is the job's handler.
type Service struct {
	Backlog Backlog
	// Works are the media types' own refresh of one work; a type without one has nothing to read.
	Works map[string]func(ctx context.Context, candidate library.RefreshCandidate) error
	// Label reads one label's details again.
	Label  func(ctx context.Context, organisationID int64, externalID string) error
	Clock  clock.Clock
	Logger *slog.Logger
}

// Run reads one batch, one item at a time: the providers' own paces apply and nothing waits for this.
func (s Service) Run(ctx context.Context, job jobs.Job) error {
	logger := s.Logger
	if logger == nil {
		logger = slog.Default()
	}
	due, err := s.Backlog.Due(ctx, s.Clock.Now(), perRun)
	if err != nil {
		return jobs.Retryablef("aliasfill.due", string(job.Type), err)
	}
	read, later := 0, 0
	for _, item := range due {
		err := s.read(ctx, item)
		if ctx.Err() != nil {
			return jobs.Retryablef("aliasfill.context", string(job.Type), ctx.Err())
		}
		// A label has no other sweep to come back to it, so only a source that lacks it ends its wait.
		if errors.Is(err, media.ErrSourceUnavailable) || err != nil && item.Entity == library.BacklogLabel {
			later++
			err = s.Backlog.PutOff(ctx, item, s.Clock.Now().Add(retryAfter))
		} else {
			if err != nil {
				logger.InfoContext(ctx, "other names not read, left to the next refresh", slog.Int64("id", item.ID), slog.Any("error", err))
			}
			read++
			err = s.Backlog.Done(ctx, item)
		}
		if err != nil {
			return fmt.Errorf("aliasfill: %w", err)
		}
	}
	if len(due) > 0 {
		logger.InfoContext(ctx, "other names read", slog.Int("read", read), slog.Int("put_off", later))
	}
	return nil
}

func (s Service) read(ctx context.Context, item library.BacklogItem) error {
	switch {
	case item.Entity == library.BacklogLabel && item.ExternalID != "" && s.Label != nil:
		return s.Label(ctx, item.ID, item.ExternalID)
	case item.Entity == library.BacklogWork && s.Works[item.MediaType] != nil:
		return s.Works[item.MediaType](ctx, library.RefreshCandidate{WorkID: item.ID, CategoryID: item.CategoryID})
	default:
		return nil
	}
}

// Enqueue asks for a run, deduplicated.
func Enqueue(ctx context.Context, queue *jobs.Queue) (jobs.EnqueueResult, error) {
	return queue.Enqueue(ctx, jobs.Request{Type: JobType, ActionKey: string(JobType), Priority: jobs.PriorityLow, Payload: []byte("{}")})
}
