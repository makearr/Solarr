package app

import (
	"context"
	"log/slog"

	"github.com/makearr/Solarr/cmd/solarr/adapters/settingsview"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/tv"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// tvRefreshJob is the series refresh sweep: new episodes, seasons, air times and credits without a click.
func (p *process) tvRefreshJob() media.JobRegistration {
	return media.JobRegistration{Definition: tv.RefreshDefinition, Handler: p.repeating(p.tvRefreshSweep())}
}

func (p *process) tvRefreshSweep() works.RefreshJob {
	return tv.NewRefreshJob(tv.RefreshConfig{
		Reader: library.NewSeriesReader(p.library), Service: p.tvService(), DefaultProfileID: p.defaultQualityProfileID,
		Categories: settingsview.Categories{Cache: p.cache}, Clock: clock.NewSystem(), Logger: p.logger,
	})
}

// repeating lets a refresh sweep go on while works are due, so a library's provider answers are all fetched rather
// than one run's worth an hour; each provider's own rate still holds.
func (p *process) repeating(sweep works.RefreshJob) works.RefreshJob {
	sweep.Again = p.again(sweep.JobType)
	return sweep
}

// again queues the running sweep of a type once more behind itself, for one that stops at a chunk with more left.
func (p *process) again(jobType jobs.Type) func(ctx context.Context) {
	return func(ctx context.Context) {
		if _, err := p.queue.Enqueue(ctx, jobs.Request{
			Type: jobType, ActionKey: string(jobType), Priority: jobs.PriorityLow, Payload: []byte("{}"), Repeat: true,
		}); err != nil {
			p.logger.Warn("the rest of a sweep not queued", slog.String("sweep", string(jobType)), slog.Any("error", err))
		}
	}
}
