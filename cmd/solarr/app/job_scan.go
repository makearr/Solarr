package app

import (
	"context"
	"errors"
	"log/slog"

	"github.com/makearr/Solarr/cmd/solarr/adapters/settingsview"
	"github.com/makearr/Solarr/internal/acquiring/releasefacts"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// registerScanJob wires the library sweep: one job for every media type, which hands each library's files to the
// sweep its own type declares. The registry entry is required before Enqueue will accept the type at all.
func (p *process) registerScanJob(ctx context.Context, registry *jobs.Registry, executor *jobs.Executor) error {
	if err := registry.Register(scan.Definition); err != nil {
		return err
	}
	if err := registry.Register(scan.RescanDefinition); err != nil {
		return err
	}
	reportToolReadiness(ctx, p.tool, p.logger)
	handler := scan.NewJob(scan.Config{
		FS:       p.fsys,
		Scans:    library.NewScans(p.library),
		Roots:    settingsview.Roots{Cache: p.cache},
		Tool:     scanningTool(p.tool),
		Walker:   func(local scan.Sweeper) scan.Walker { return p.seam().Walker(local) },
		Sweeps:   p.mediaSweeps(),
		Physical: library.NewPhysical(p.library),
		// The probe job is registered after this one, and no scan runs before both are.
		Measurements: scanMeasurements{p},
		Waiting:      library.NewUnidentified(p.library),
		ReleaseName:  releasefacts.FromName,
		Slots:        p.nodeSlots,
		Clock:        clock.NewSystem(),
		Logger:       p.logger,
	})
	// What a scan finds is new content: its lookups go ahead of the sweeps that fill in what is already shown.
	fresh := jobs.HandlerFunc(func(ctx context.Context, job jobs.Job) error {
		return handler.Run(httpx.WithPriorityAtLeast(ctx, httpx.PriorityFresh), job)
	})
	executor.Handle(scan.JobType, jobs.HandlerFunc(func(ctx context.Context, job jobs.Job) error {
		err := fresh.Run(ctx, job)
		if err == nil {
			p.recheckAfterScan(ctx)
		}
		return err
	}))
	executor.Handle(scan.RescanJobType, fresh)
	return p.registerMediaJobs(registry, executor)
}

// scanMeasurements hands what a scan probed to the probe sweep's own recording.
type scanMeasurements struct{ p *process }

// Keep implements scan.Measurements.
func (m scanMeasurements) Keep(ctx context.Context, rootFolderID int64, probes map[string]mediatool.Probe) error {
	if m.p.probeJob == nil {
		return nil
	}
	return m.p.probeJob.Keep(ctx, rootFolderID, probes)
}

// enrichRefreshers reads each type's work again through the registry's refresh, as the enrich job after a fast add does.
func (p *process) enrichRefreshers() map[string]func(ctx context.Context, workID int64) error {
	refreshers := map[string]func(ctx context.Context, workID int64) error{}
	for _, descriptor := range p.media.Descriptors() {
		module, ok := media.Capability[media.Refreshing](p.media, descriptor.Key)
		if !ok {
			continue
		}
		key := descriptor.Key
		refreshers[string(key)] = func(ctx context.Context, workID int64) error {
			_, err := module.RefreshWork(ctx, workID)
			return err
		}
	}
	return refreshers
}

// enrichAfterAdd is what a type's add calls once the work is stored from its fast providers: the slow ones are asked by a low-priority job.
func (p *process) enrichAfterAdd(mediaType string) func(ctx context.Context, workID int64) {
	return func(ctx context.Context, workID int64) {
		if _, err := media.EnqueueEnrich(ctx, p.queue, mediaType, workID); err != nil {
			p.logger.Warn("enrich after add not queued", "media_type", mediaType, "work_id", workID, "error", err)
		}
	}
}

// registerMediaJobs registers the job types each media type brings of its own.
func (p *process) registerMediaJobs(registry *jobs.Registry, executor *jobs.Executor) error {
	register := func(definition jobs.Definition, handler jobs.Handler) error {
		if err := registry.Register(definition); err != nil {
			return err
		}
		executor.Handle(definition.Type, handler)
		return nil
	}
	if err := register(media.EnrichDefinition, media.EnrichJob{Refresh: p.enrichRefreshers(), Done: p.compareAfterRefresh}); err != nil {
		return err
	}
	for _, descriptor := range p.media.Descriptors() {
		module, ok := media.Capability[media.Jobs](p.media, descriptor.Key)
		if !ok {
			continue
		}
		if err := module.RegisterJobs(p.media.ObservedJobs(descriptor.Key, register)); err != nil {
			return err
		}
	}
	return nil
}

// reportToolReadiness logs once at startup which ADR-30 external tools are missing (reported, never enforced, like section 20.2), instead of every file failing its probe.
func reportToolReadiness(ctx context.Context, tool mediatool.Tool, logger *slog.Logger) {
	if err := tool.Available(ctx); err != nil {
		logger.Warn("media tools unavailable; file identification will fail until they are installed",
			slog.Any("error", err))
	}
}

// enqueueLibraryScans submits an incremental sweep per online root of a scanned library, also scheduled via jobs.TaskRunner (todo 4.19); a never-swept root reads everything, so this makes a new root browsable.
func (p *process) enqueueLibraryScans(ctx context.Context) (jobs.EnqueueResult, error) {
	return p.enqueueScans(ctx, false, false, !p.scanStarted.Swap(true))
}

// enqueueManualLibraryScans is "Run now": every root, whatever the schedule thinks it is due.
func (p *process) enqueueManualLibraryScans(ctx context.Context) (jobs.EnqueueResult, error) {
	p.scanStarted.Store(true)
	return p.enqueueScans(ctx, false, true, false)
}

// enqueueFullLibraryScans is scan's RunFull: it re-reads every directory regardless of mtime to backfill claimed attributes or catch up past the incremental watermark; manual only, since a timer would defeat the incremental sweep.
func (p *process) enqueueFullLibraryScans(ctx context.Context) (jobs.EnqueueResult, error) {
	p.scanStarted.Store(true)
	return p.enqueueScans(ctx, true, true, false)
}

// enqueueScans fans out one job per online root: the aggregate reports Duplicate only when every root was active and joins every root's error, so a partial failure is not hidden.
func (p *process) enqueueScans(ctx context.Context, full, manual, startup bool) (jobs.EnqueueResult, error) {
	snapshot := p.cache.Snapshot()
	var errs []error
	attempted, duplicates := 0, 0
	for _, category := range snapshot.Categories() {
		if _, scanned := media.Capability[media.Scanning](p.media, media.Key(category.MediaType)); !scanned {
			continue
		}
		for _, root := range snapshot.RootFoldersForCategory(category.ID) {
			if !root.Online {
				continue
			}
			if decision := p.scanDecision(ctx, root.ID, manual, startup, true); !decision.Due {
				p.logger.Debug("library scan not due", slog.Int64("root_folder_id", root.ID), slog.String("why", string(decision.Why)))
				continue
			}
			attempted++
			looks, known := p.rootFingerprint(root)
			result, err := scan.Enqueue(ctx, p.queue, root.ID, category.ID, full)
			if err != nil {
				p.logger.Warn("enqueue library scan",
					slog.Int64("root_folder_id", root.ID), slog.Bool("full", full), slog.Any("error", err))
				errs = append(errs, err)
				continue
			}
			if known {
				p.rememberFingerprint(ctx, root.ID, looks)
			}
			if result.Duplicate {
				duplicates++
			}
		}
	}
	if len(errs) > 0 {
		return jobs.EnqueueResult{}, errors.Join(errs...)
	}
	return jobs.EnqueueResult{Duplicate: attempted > 0 && duplicates == attempted}, nil
}
