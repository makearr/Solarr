package app

import (
	"context"
	"encoding/json"
	"log/slog"
	"os/user"
	"path"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/makearr/Solarr/cmd/solarr/adapters/review"
	"github.com/makearr/Solarr/cmd/solarr/adapters/settingsview"
	"github.com/makearr/Solarr/cmd/solarr/adapters/workcatalog"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/learned"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/importjob"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/importing/journal"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/jobs/capacity"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// registerImportJob wires ADR-48's import.inspect job: each media type imports a batch its own way, and a session
// with no library yet is identified as music, which is what an unsorted download folder mostly is.
func (p *process) registerImportJob(registry *jobs.Registry, executor *jobs.Executor) error {
	if err := registry.Register(importjob.Definition); err != nil {
		return err
	}
	job := importjob.NewJob(p.importConfig())
	executor.Handle(importjob.JobType, p.settlingPeerFiles(job))
	if err := registry.Register(importjob.RetryDefinition); err != nil {
		return err
	}
	executor.Handle(importjob.RetryJobType, importjob.NewRetryJob(library.NewImportSessions(p.library), p.manualCommitter(), p.logger).WithMatching(job))
	if err := registry.Register(importjob.CommitDefinition); err != nil {
		return err
	}
	executor.Handle(importjob.CommitJobType, importjob.NewCommitJob(library.NewImportSessions(p.library), p.manualCommitter(), p.bus, p.logger))
	return nil
}

// settlingPeerFiles settles fetched files as soon as their import ends; the federation sweep catches what this misses.
func (p *process) settlingPeerFiles(next jobs.Handler) jobs.Handler {
	return jobs.HandlerFunc(func(ctx context.Context, job jobs.Job) error {
		err := next.Run(ctx, job)
		var payload importjob.Payload
		if json.Unmarshal(job.Payload, &payload) == nil && payload.Origin == library.ImportOriginPeer && ctx.Err() == nil {
			if failed := p.finishPeerFetches(ctx); failed != nil {
				p.logger.Warn("settle fetched files", slog.Any("error", failed))
			}
		}
		return err
	})
}

// importConfig is what the import job is built from.
func (p *process) importConfig() importjob.Config {
	return importjob.Config{
		FS:         p.fsys,
		Sessions:   library.NewImportSessions(p.library),
		Policy:     settingsview.ImportPolicy{Cache: p.cache},
		Packs:      library.NewPacks(p.library),
		Importers:  p.batchImporters(),
		Unassigned: unassignedImportType,
		Quality:    p.importQuality,
		MediaTypeOf: func(categoryID int64) string {
			if category, found := p.cache.Snapshot().Category(categoryID); found {
				return category.MediaType
			}
			return ""
		},
		WorkTitle:       library.NewWorks(p.library).TitleOf,
		Libraries:       p.suggester().ImportLibraries,
		Rules:           p.suggester().RouteImport,
		Tracked:         p.trackedDownloadAt,
		Acquisitions:    library.NewAcquisitions(p.library),
		Target:          p.importTarget,
		MaxArchiveBytes: func() int64 { return p.cache.Snapshot().ImportMaxArchiveBytes() },
		Workspace:       filepath.Join(p.config.Paths.CacheDir, "import-workspace"),
		// The bin sits on the source's own disk, so an archive is renamed into it, never copied.
		RecycleArchive: p.recycleSourceArchive,
		Events:         p.bus,
		PlaceUse: func(ctx context.Context, sessionID int64, use importjob.UseFile) error {
			return p.manualCommitter().PlaceFile(ctx, sessionID, use)
		},
		PartFilled: func(ctx context.Context, workID, partID int64) (bool, error) {
			detail, err := library.NewWorks(p.library).Detail(ctx, workID)
			if err != nil {
				return false, err
			}
			return slices.ContainsFunc(detail.Parts, func(part library.PartDetail) bool { return part.Part.ID == partID && part.File != nil }), nil
		},
		Journal:     p.placings,
		OnCommitted: p.afterImport,
		Clock:       clock.NewSystem(),
		Logger:      p.logger,
	}
}

// otherTypeReadings is what a library scan weighs a doubtful match against (batch.Readings).
func (p *process) otherTypeReadings(ctx context.Context, categoryID int64, sourcePath string, unit inspect.Unit) []model.Identification {
	category, found := p.cache.Snapshot().Category(categoryID)
	if !found {
		return nil
	}
	return importjob.Readings(ctx, p.batchImporters(), p.suggester().ImportLibraries(), category.MediaType, sourcePath, unit)
}

// importRunningFor says a download's import job is waiting or running.
func (p *process) importRunningFor(ctx context.Context, acquisitionID int64) bool {
	active, err := p.queue.HasActive(ctx, importjob.ActionKeyOf(importjob.Payload{AcquisitionID: &acquisitionID}))
	return err == nil && active
}

// trackedDownloadAt is the download still being followed whose folder is, or holds, sourcePath.
func (p *process) trackedDownloadAt(ctx context.Context, sourcePath string) (int64, bool) {
	active, err := library.NewAcquisitions(p.library).ListActive(ctx)
	if err != nil {
		return 0, false
	}
	for _, acquisition := range active {
		if acquisition.DownloadDir != "" && fsx.Within(acquisition.DownloadDir, sourcePath) {
			return acquisition.ID, true
		}
	}
	return 0, false
}

// closeOrphanedImportSessions fails the import sessions no job carries any more, so their downloads are not held for ever.
func (p *process) closeOrphanedImportSessions(ctx context.Context) {
	closed, err := importjob.CloseOrphanedSessions(ctx, library.NewImportSessions(p.library), p.queue.HasActive, clock.NewSystem().Now())
	if err != nil {
		p.logger.Warn("orphaned import sessions not closed", slog.Any("error", err))
		return
	}
	if closed > 0 {
		p.logger.Info("closed import sessions no job was carrying", slog.Int("count", closed))
	}
}

// newPlacingJournal builds the journal that lets a stopped import be taken back.
func (p *process) newPlacingJournal() *journal.Journal {
	return journal.New(journal.Config{
		FS: p.fsys, Placings: library.NewPlacings(p.library), Clock: clock.NewSystem(), Logger: p.logger,
		Roots: func() []journal.Root {
			folders := p.cache.Snapshot().RootFolders()
			roots := make([]journal.Root, len(folders))
			for index, folder := range folders {
				roots[index] = journal.Root{ID: folder.ID, Path: folder.Path}
			}
			return roots
		},
		Reachable: func(_ context.Context, rootFolderID int64) bool {
			root, found := p.cache.Snapshot().RootFolder(rootFolderID)
			if !found {
				return true
			}
			reached, _, _ := capacity.Reach(p.fsys, root)
			return root.Online && reached
		},
	})
}

// takeBackInterruptedImports undoes what an import was placing when the last process stopped; its job or a person
// places it again.
func (p *process) takeBackInterruptedImports(ctx context.Context) {
	if err := p.placings.Recover(ctx); err != nil {
		p.logger.Warn("interrupted import not taken back yet", slog.Any("error", err))
	}
}

// importRetryTask is the registered sweep that places what a library could not take when it was imported.
func (p *process) importRetryTask() jobs.Task {
	return jobs.Task{
		Key: importjob.RetryScheduleKey, Name: "Retry imports a library could not take or a source did not answer for", DefaultCadence: importRetryScheduleCron,
		Tier: string(settings.TierNormal), Category: jobs.CategoryDownloads, Startup: jobs.StartupOn,
		Enqueue: func(ctx context.Context) (jobs.EnqueueResult, error) { return importjob.EnqueueRetry(ctx, p.queue) },
	}
}

// transferLadder reads the configured order per commit, so changing it in the
// interface takes effect on the next import rather than the next restart.
func (p *process) transferLadder() []mover.PlaceMethod {
	configured := p.cache.Snapshot().ImportTransferLadder()
	ladder := make([]mover.PlaceMethod, 0, len(configured))
	for _, method := range configured {
		ladder = append(ladder, mover.PlaceMethod(method))
	}
	return ladder
}

// renameOnImport reads the switch per commit, the same live read the ladder
// above is.
func (p *process) renameOnImport() bool {
	return p.cache.Snapshot().ImportRenameOnImport()
}

// extraFileExtensions answers the extensions to bring along into a library, or none while its switch is off.
func (p *process) extraFileExtensions(categoryID int64) []string {
	category, found := p.cache.Snapshot().Category(categoryID)
	if !found {
		return nil
	}
	return workcatalog.MediaTypes{Registry: p.media}.ExtraFileExtensions(category)
}

// lookupGroupID resolves a library's "chown group" name in this container's own group database.
func lookupGroupID(name string) (int, error) {
	group, err := user.LookupGroup(name)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(group.Gid)
}

// mediaTool builds the ffprobe reader every import path needs, so manualCommitter builds the identical instance.
func (p *process) mediaTool() mediatool.Tool {
	return p.fileTool()
}

// manualCommitter is the Import screen's commit-what-was-held and place-once-assigned, through each type's importer.
func (p *process) manualCommitter() importjob.ManualCommitter {
	importers := p.batchImporters()
	return importjob.NewManualCommitter(p.fsys, library.NewImportSessions(p.library), library.NewPacks(p.library),
		func(categoryID int64) batch.Importer {
			category, found := p.cache.Snapshot().Category(categoryID)
			if !found {
				return nil
			}
			return importers[category.MediaType]
		}).WithTaught(p.teach()).WithReleases(library.NewAcquisitions(p.library), clock.NewSystem()).WithGuessFloor(func(categoryID int64) float64 {
		category, found := p.cache.Snapshot().Category(categoryID)
		if !found {
			return 0
		}
		module, found := p.media.Module(media.Key(category.MediaType))
		if !found {
			return 0
		}
		return module.Descriptor().GuessFloor
	}).WithCommitted(p.afterImport).WithJournal(p.placings)
}

// afterImport queues what follows files placed by an import or by hand. A new edition's tracklist is what lets them
// count towards the album.
func (p *process) afterImport(ctx context.Context) {
	_, _ = p.enrichmentPass(ctx, false)
	p.requestCategoryCounts(ctx)
	p.enqueueAnalyze(ctx)
	p.settleAfterImport(ctx)
}

// probeMeasured is what ffprobe measured of one file, for the import rules (sample by runtime, no audio track).
func (p *process) probeMeasured(ctx context.Context, absolutePath string) (mediatool.Measured, bool) {
	probes, err := p.tool.ReadTags(ctx, []string{absolutePath})
	if err != nil || len(probes) != 1 || probes[0].Err != nil {
		return mediatool.Measured{}, false
	}
	return probes[0].Measured, true
}

// fingerprintVideo takes a downloaded video's Stash phash and reads its length, for the import's duplicate check.
func (p *process) fingerprintVideo(ctx context.Context, absolutePath string) (uint64, int64, bool) {
	phash, err := p.fileTool().StashPhash(ctx, absolutePath)
	if err != nil {
		return 0, 0, false
	}
	measured, _ := p.probeMeasured(ctx, absolutePath)
	return phash, measured.Duration.Milliseconds(), true
}

// similarVideos is the duplicate finder over the library.
func (p *process) similarVideos() library.SimilarVideos { return library.NewSimilarVideos(p.library) }

// sameVideos are the files of a series that show the same pictures as a phash, at the finder's default level.
func (p *process) sameVideos(ctx context.Context, workID int64, phash uint64, durationMs int64) ([]int64, error) {
	return p.similarVideos().MatchInWork(ctx, workID, phash, durationMs, library.SimilarityMedium)
}

// seriesVideos reads a series' hashed files once for every file of a unit, at the finder's default level.
func (p *process) seriesVideos(ctx context.Context, workID int64) (func(uint64, int64) []int64, error) {
	return p.similarVideos().WorkMatcher(ctx, workID, library.SimilarityMedium)
}

// recycleSourceArchive moves one file of an imported source (an archive, or what a client left) into the recycle bin of the download folder that
// holds it (the source's parent when no download folder does), under its library's retention.
func (p *process) recycleSourceArchive(ctx context.Context, categoryID *int64, sourcePath, file string) error {
	root := path.Dir(sourcePath)
	if folders, err := p.pollDownloadFolders(ctx); err == nil {
		for _, folder := range folders {
			if fsx.Within(folder, file) {
				root = folder
				break
			}
		}
	}
	var categoryIDs []int64
	if categoryID != nil {
		categoryIDs = []int64{*categoryID}
	}
	recycling := settingsview.RecyclingFor(settingsview.Categories{Cache: p.cache}, categoryIDs)
	_, err := p.recycleBin().Put(ctx, library.PutRequest{
		RootPath: root, OriginalPath: file, Reason: library.ReasonImported, Retain: recycling.Retain,
	})
	return err
}

// libraryKind is a library's kind (Concert videos, Music videos), empty for none or an unknown library.
func (p *process) libraryKind(categoryID int64) string {
	category, found := p.cache.Snapshot().Category(categoryID)
	if !found {
		return ""
	}
	return category.Kind
}

// mediaSweeps answers the sweep of each library's type, the adult type claiming its files in other types' roots.
func (p *process) mediaSweeps() workcatalog.MediaSweeps {
	return workcatalog.MediaSweeps{
		Registry: p.media, Cache: p.cache, Screener: p.adultImporter(), ScreenType: screenMediaType,
		Hold: review.ScreenHold{FS: p.fsys, Physical: library.NewPhysical(p.library), Unidentified: library.NewUnidentified(p.library), Clock: clock.NewSystem()},
	}
}

// teachNumbering keeps a numbering a person's placing taught; a failure costs the lesson, never the placing.
func (p *process) teachNumbering() func(context.Context, learned.Rule) {
	rules := library.NewLearned(p.library)
	return func(ctx context.Context, rule learned.Rule) {
		if err := rules.TeachNumbering(ctx, clock.NewSystem().Now(), rule); err != nil {
			p.logger.Warn("numbering not learned", slog.Any("error", err))
		}
	}
}

// teach keeps what a person's placing said; a correction that cannot be kept does not undo the action it came from.
func (p *process) teach() func(context.Context, library.Teaching) {
	rules := library.NewLearned(p.library)
	return func(ctx context.Context, teaching library.Teaching) {
		if err := rules.Teach(ctx, clock.NewSystem().Now(), teaching); err != nil {
			p.logger.Warn("correction not learned", slog.Any("error", err))
		}
	}
}
