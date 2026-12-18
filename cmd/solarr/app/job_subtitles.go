package app

import (
	"context"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/service/subtitles"
)

// subtitlesScheduleCron is nightly; a run is bounded by the providers' daily quotas and resumes where the last stopped.
const subtitlesScheduleCron = "20 4 * * *"

// registerSubtitleJob wires the fetch of wanted subtitles, which safe mode skips: it calls providers and writes files.
func (p *process) registerSubtitleJob(registry *jobs.Registry, executor *jobs.Executor) error {
	if err := registry.Register(subtitles.Definition); err != nil {
		return err
	}
	executor.Handle(subtitles.JobType, p.unlessSafe(&subtitles.Job{
		Profiles: p.cache, Fetcher: p.subtitleFetcher(), Logger: p.logger,
		Lister: subtitles.Lister{
			Profiles: p.cache, Files: library.NewSubtitles(p.library),
			Roots: func(categoryID int64) []int64 { return rootIDs(p.cache.Snapshot().RootFoldersForCategory(categoryID)) },
		},
	}))
	return nil
}

func (p *process) subtitlesTask() jobs.Task {
	return jobs.Task{
		Key: subtitles.TaskKey, Name: "Fetch missing subtitles", DefaultCadence: subtitlesScheduleCron,
		Tier: string(settings.TierNormal), Category: jobs.CategoryMetadata, Startup: jobs.StartupOff, JobType: subtitles.JobType,
		Enqueue: func(ctx context.Context) (jobs.EnqueueResult, error) { return subtitles.Enqueue(ctx, p.queue) },
	}
}
