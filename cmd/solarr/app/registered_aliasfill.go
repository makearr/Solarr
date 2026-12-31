package app

import (
	"context"
	"log/slog"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media/adult"
	"github.com/makearr/Solarr/internal/media/comic"
	"github.com/makearr/Solarr/internal/media/movie"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/service/aliasfill"
)

// registerAliasFillJob hands the fill each type's own refresh, so a work is read as any refresh reads it.
func (p *process) registerAliasFillJob(registry *jobs.Registry, executor *jobs.Executor) error {
	if err := registry.Register(aliasfill.Definition); err != nil {
		return err
	}
	reader, system := library.NewSeriesReader(p.library), clock.NewSystem()
	films := movie.NewRefreshJob(movie.RefreshConfig{Reader: reader, Service: p.movieService(), Clock: system, Logger: p.logger})
	comics := comic.NewRefreshJob(reader, p.comicService(), system, p.logger)
	scenes := adult.NewRefreshJob(reader, p.adultService(), system, p.logger)
	series := p.tvRefreshSweep()
	executor.Handle(aliasfill.JobType, aliasfill.Service{
		Backlog: library.NewAliasBacklog(p.library),
		Works: map[string]func(context.Context, library.RefreshCandidate) error{
			films.Name: films.Refresh, series.Name: series.Refresh, comics.Name: comics.Refresh, scenes.Name: scenes.Refresh,
		},
		Label:  p.musicEnrichment().RereadLabel,
		Clock:  system,
		Logger: p.logger,
	})
	return nil
}

// enqueueAliasFill submits one run; registered as a task, so it also runs on its own schedule.
func (p *process) enqueueAliasFill(ctx context.Context) (jobs.EnqueueResult, error) {
	result, err := aliasfill.Enqueue(ctx, p.queue)
	if err != nil {
		p.logger.Warn("enqueue alias fill", slog.Any("error", err))
	}
	return result, err
}
