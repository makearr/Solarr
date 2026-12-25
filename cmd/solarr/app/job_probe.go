package app

import (
	"context"
	"log/slog"
	"path/filepath"
	"slices"

	"github.com/makearr/Solarr/cmd/solarr/adapters/settingsview"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/measure"
	"github.com/makearr/Solarr/internal/scanning/probe"
	"github.com/makearr/Solarr/internal/service/subtitles"
)

// registerProbeJob wires ADR-39's measured-half sweep with its own mediatool.Tool, separate from the scan's, since probing is background work at another priority (todo 4.2).
func (p *process) registerProbeJob(registry *jobs.Registry, executor *jobs.Executor) error {
	if err := registry.Register(probe.Definition); err != nil {
		return err
	}
	job := probe.NewJob(probe.Config{
		Physical:          library.NewPhysical(p.library),
		Subtitles:         library.NewSubtitles(p.library),
		Coverage:          library.NewProbeCoverage(p.library, clock.NewSystem()),
		Roots:             settingsview.Roots{Cache: p.cache},
		Tool:              p.fileTool(),
		OSHash:            p.seam().OSHash(p.localOSHash),
		FS:                p.fsys,
		PerceptualHashing: func() bool { return p.cache.Snapshot().VideoPerceptualHash() },
		VerifyFiles:       func() bool { return p.cache.Snapshot().VerifyFiles() },
		VideoPreviews:     func() bool { return p.cache.Snapshot().VideoPreviews() },
		ParallelFiles:     func() int { return p.cache.Snapshot().VideoParallelFiles() },
		RootPressure:      func(rootPath string) float64 { return p.timings.rec.LoadOf(measure.Disk, rootPath) },
		PreviewsDir:       filepath.Join(p.config.Paths.ConfigDir, "previews"),
		Clock:             clock.NewSystem(),
		Logger:            p.logger,
		OthersWaiting: func(ctx context.Context) bool {
			waiting, err := p.queue.ClaimableIn(ctx, jobs.PoolFiles)
			return err != nil || waiting > 0
		},
		DiskQuiet:       p.diskTurns.rootQuietForProbe,
		Slots:           p.nodeSlots,
		Audio:           p.libraryChecks(),
		Peers:           peerFileFacts{p: p},
		StashPhashRoots: p.stashPhashRoots,
		Probed: func(ctx context.Context) {
			if _, err := subtitles.Enqueue(ctx, p.queue); err != nil {
				p.logger.Warn("enqueue subtitle fetch after probe", slog.Any("error", err))
			}
		},
		StashPhashed: func(ctx context.Context) {
			if _, err := p.identifyWaiting(ctx, p.stashPhashLibrary, false); err != nil {
				p.logger.Warn("enqueue identify after stash phash", slog.Any("error", err))
			}
		},
	})
	p.probeJob = job
	executor.Handle(probe.JobType, job)
	if err := registry.Register(probe.PicturesDefinition); err != nil {
		return err
	}
	executor.Handle(probe.PicturesJobType, probe.NewPicturesJob(job, p.queue))
	return nil
}

// stashPhashLibrary says the library's type knows files by Stash's phash.
func (p *process) stashPhashLibrary(category settings.Category) bool {
	module, found := p.media.Module(media.Key(category.MediaType))
	return found && module.Descriptor().StashPhash
}

// stashPhashRoots are the root folders of the libraries whose files the probe sweep takes Stash's phash of.
func (p *process) stashPhashRoots() []int64 {
	snapshot := p.cache.Snapshot()
	var roots []int64
	for _, category := range snapshot.Categories() {
		if !p.stashPhashLibrary(category) {
			continue
		}
		for _, root := range snapshot.RootFoldersForCategory(category.ID) {
			roots = append(roots, root.ID)
		}
	}
	slices.Sort(roots)
	return slices.Compact(roots)
}

// enqueueProbe submits one probe sweep. Registered as a task with
// internal/jobs.TaskRunner (todo 4.19), so it also fires on its own
// schedule, not only once at startup.
func (p *process) enqueueProbe(ctx context.Context) (jobs.EnqueueResult, error) {
	result, err := probe.Enqueue(ctx, p.queue)
	if err != nil {
		p.logger.Warn("enqueue probe sweep", slog.Any("error", err))
	}
	return result, err
}

// videoPictures starts the on-demand preview and hash sweeps of Settings, General.
type videoPictures struct{ process *process }

func (v videoPictures) Generate(ctx context.Context, withPreviews bool) error {
	mode := probe.PicturesHashesOnly
	if withPreviews {
		mode = probe.PicturesWithPreviews
	}
	_, err := v.process.probeJob.RequestPictures(ctx, v.process.queue, mode)
	return err
}

// afterSweep catches counts up and measures newly registered files now rather than at the next 02:00 sweep.
func (p *process) afterSweep(ctx context.Context) {
	p.enqueueAnalyze(ctx)
	p.requestCategoryCounts(ctx)
	_, _ = p.enqueueProbe(ctx)
}

// unreadableFiles makes the files ffprobe could not read due again and queues the sweep that reads them.
type unreadableFiles struct{ process *process }

func (u unreadableFiles) Retry(ctx context.Context) (int64, error) {
	count, err := library.NewPhysical(u.process.library).ForgetProbeFailures(ctx)
	if err != nil {
		return 0, err
	}
	_, err = u.process.enqueueProbe(ctx)
	return count, err
}
