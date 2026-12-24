package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/statistics"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/iogate"
)

// Database maintenance, backups and their cleanup, all scheduler tasks since 2026-09-24.
const (
	databaseMaintenanceJobType = jobs.Type("database.maintenance")
	databaseAnalyzeJobType     = jobs.Type("database.analyze")
	backupJobType              = jobs.Type("database.backup")
	backupCleanupJobType       = jobs.Type("database.backup_cleanup")
	recycleBinCleanupJobType   = jobs.Type("library.recycle_bin_cleanup")
	decisionRetentionJobType   = jobs.Type("library.decision_retention")
	jobRetentionJobType        = jobs.Type("jobs.retention")
	historyRetentionJobType    = jobs.Type("library.history_retention")
)

// decisionRetentionPages bounds one run, so a first pass over an old backlog is spread over several nights.
const decisionRetentionPages = 250

// finishedJobsKept is how long a finished job stays listed; without a limit jobs.db only grows, by thousands a day.
const finishedJobsKept = 14 * 24 * time.Hour

// downloadSpeedKept is how long a download's speed row stays; the page shows the last 30 days.
const downloadSpeedKept = 90 * 24 * time.Hour

// jobRetentionBatch and jobRetentionPages bound one run's transactions and its length (Invariant 2).
const (
	jobRetentionBatch = 200
	jobRetentionPages = 500
)

var maintenanceDefinitions = []jobs.Definition{
	{Type: databaseMaintenanceJobType, Name: "Maintaining the databases", Pool: jobs.PoolMaintenance, Mutating: false, MaxAttempts: 1},
	{Type: databaseAnalyzeJobType, Name: "Refreshing query statistics", Pool: jobs.PoolMaintenance, Mutating: false, MaxAttempts: 1},
	{Type: backupJobType, Name: "Backing up", Pool: jobs.PoolMaintenance, Mutating: false, MaxAttempts: 3},
	{Type: backupCleanupJobType, Pool: jobs.PoolHousekeeping, Mutating: true, MaxAttempts: 3},
	{Type: recycleBinCleanupJobType, Pool: jobs.PoolHousekeeping, Mutating: true, MaxAttempts: 3},
	{Type: decisionRetentionJobType, Name: "Cleaning old search results", Pool: jobs.PoolHousekeeping, Mutating: true, MaxAttempts: 3},
	previewCleanupDefinition,
	{Type: historyRetentionJobType, Name: "Cleaning old import history", Pool: jobs.PoolHousekeeping, Mutating: true, MaxAttempts: 3},
	{Type: jobRetentionJobType, Name: "Cleaning old jobs", Pool: jobs.PoolHousekeeping, Mutating: true, MaxAttempts: 3},
}

// decisionRetentionJob ages search decisions past retention.decisions_full into the daily rollup and deletes the
// expired releases nothing refers to any more (section 5.7); without it both tables only grow.
type decisionRetentionJob struct {
	candidates statistics.Candidates
	speeds     statistics.DownloadSpeeds
	keepFull   time.Duration
	clock      clock.Clock
	logger     *slog.Logger
}

func (j decisionRetentionJob) Run(ctx context.Context, _ jobs.Job) error {
	now := j.clock.Now()
	retired, err := j.candidates.Retire(ctx, now, now.Add(-j.keepFull), decisionRetentionPages)
	if err != nil {
		return err
	}
	if _, err := j.speeds.Retire(ctx, now.Add(-downloadSpeedKept), decisionRetentionPages); err != nil {
		return err
	}
	if retired.Decisions > 0 || retired.Candidates > 0 {
		j.logger.Info("old search results cleaned", slog.Int64("decisions", retired.Decisions), slog.Int64("releases", retired.Candidates))
	}
	return nil
}

// historyRetentionJob deletes finished imports, downloads and move jobs older than the import.history_keep_days setting that nothing
// needs any more, and activity older than history.activity_keep_days, a batch at a time.
type historyRetentionJob struct {
	sessions     library.ImportSessions
	acquisitions library.Acquisitions
	moves        library.MoveJobs
	// keepDays is the days finished history is kept, read at each run so a changed setting applies at once.
	keepDays func() int64
	events   jobs.History
	// eventDays is the days of activity kept.
	eventDays func() int
	clock     clock.Clock
	logger    *slog.Logger
}

func (j historyRetentionJob) Run(ctx context.Context, _ jobs.Job) error {
	before := j.clock.Now().Add(-time.Duration(j.keepDays()) * 24 * time.Hour).Unix()
	sessions, err := deleteInBatches(ctx, before, j.sessions.DeleteOldSessions)
	if err != nil {
		return err
	}
	acquisitions, err := deleteInBatches(ctx, before, j.acquisitions.DeleteOldFinished)
	if err != nil {
		return err
	}
	moves, err := deleteInBatches(ctx, before, j.moves.DeleteOldFinished)
	if err != nil {
		return err
	}
	events, err := deleteInBatches(ctx, j.clock.Now().AddDate(0, 0, -j.eventDays()).Unix(), j.events.DeleteOldEvents)
	if err != nil {
		return err
	}
	if sessions+acquisitions+moves+events > 0 {
		j.logger.Info("old history cleaned", slog.Int64("import_sessions", sessions), slog.Int64("downloads", acquisitions),
			slog.Int64("move_jobs", moves), slog.Int64("activity", events))
	}
	return nil
}

// deleteInBatches calls remove until a batch comes back short or the page limit is reached, and sums what went.
func deleteInBatches(ctx context.Context, before int64, remove func(ctx context.Context, before, limit int64) (int64, error)) (int64, error) {
	var total int64
	for range jobRetentionPages {
		deleted, err := remove(ctx, before, jobRetentionBatch)
		if err != nil {
			return total, err
		}
		total += deleted
		if deleted < jobRetentionBatch {
			break
		}
	}
	return total, nil
}

// jobRetentionJob deletes jobs finished more than finishedJobsKept ago, a page at a time.
type jobRetentionJob struct {
	queue  *jobs.Queue
	clock  clock.Clock
	logger *slog.Logger
}

func (j jobRetentionJob) Run(ctx context.Context, _ jobs.Job) error {
	before := j.clock.Now().Add(-finishedJobsKept)
	var total int64
	for range jobRetentionPages {
		deleted, err := j.queue.PruneFinished(ctx, before, jobRetentionBatch)
		if err != nil {
			return err
		}
		total += deleted
		if deleted < jobRetentionBatch {
			break
		}
	}
	if total > 0 {
		j.logger.Info("old jobs cleaned", slog.Int64("jobs", total))
	}
	return nil
}

// recycleBinCleanupJob purges recycle bin entries past the retention their library gave them
// (section 10.8; Sonarr's recycling bin cleanup).
type recycleBinCleanupJob struct {
	recycleBin library.RecycleBin
	cache      *settings.Cache
	logger     *slog.Logger
}

func (j recycleBinCleanupJob) Run(ctx context.Context, _ jobs.Job) error {
	snapshot := j.cache.Snapshot()
	limits := snapshot.RecycleBinLimits()
	var rootFolderIDs []int64
	for _, root := range snapshot.RootFolders() {
		rootFolderIDs = append(rootFolderIDs, root.ID)
	}
	capacity := func(rootFolderID int64) (int64, bool) {
		root, found := snapshot.RootFolder(rootFolderID)
		if !found || root.TotalBytes == nil {
			return 0, false
		}
		return *root.TotalBytes, true
	}
	free := func(rootFolderID int64) (int64, int64, bool) {
		root, found := snapshot.RootFolder(rootFolderID)
		if !found || root.TotalBytes == nil || root.FreeBytes == nil {
			return 0, 0, false
		}
		return *root.FreeBytes, *root.TotalBytes, true
	}
	result, err := j.recycleBin.Sweep(ctx, library.RecycleBinConfig{
		MaxBytes: limits.MaxBytes, MaxPercentOfRoot: float64(limits.MaxPercentOfRoot),
		MinFreeBytes: limits.MinFreeBytes, MinFreePercent: float64(limits.MinFreePercent), Free: free,
		OnDisk: func(ctx context.Context, paths []string, fn func() error) error {
			return iogate.OnDisk(ctx, "", paths, fn)
		},
	}, capacity, rootFolderIDs)
	if err != nil {
		return err
	}
	for _, failure := range result.Errors {
		j.logger.Warn("recycling bin: could not purge an entry", slog.Any("error", failure))
	}
	if result.Purged > 0 {
		j.logger.Info("recycling bin cleaned", slog.Int("purged", result.Purged), slog.Int64("bytes_freed", result.BytesFreed))
	}
	return nil
}

// databaseMaintenanceJob runs Store.Maintain on every database in turn, so only one is paused at
// a time. A failure on one is reported and the others still run.
type databaseMaintenanceJob struct {
	stores []*store.Store
	logger *slog.Logger
}

func (j databaseMaintenanceJob) Run(ctx context.Context, _ jobs.Job) error {
	var failures []error
	for _, target := range j.stores {
		report, err := target.Maintain(ctx)
		if err != nil {
			failures = append(failures, err)
			j.logger.Error("database maintenance failed", slog.String("database", target.Name()), slog.Any("error", err))
			continue
		}
		j.logger.Info("database maintained", slog.String("database", report.Database),
			slog.Int64("bytes_before", report.SizeBefore), slog.Int64("bytes_after", report.SizeAfter),
			slog.Duration("duration", report.Duration), slog.Bool("vacuumed", report.Vacuumed), slog.String("vacuum_skipped", report.VacuumSkipped),
			slog.Bool("checkpoint_blocked", report.Checkpoint.Blocked))
	}
	return errors.Join(failures...)
}

// backupJob takes one verified backup bundle of every database and config.yml.
type backupJob struct {
	backup bundleBackup
	logger *slog.Logger
}

func (j backupJob) Run(ctx context.Context, _ jobs.Job) error {
	path, err := j.backup.Take(ctx)
	if err != nil {
		return err
	}
	j.logger.Info("scheduled backup", slog.String("path", path))
	return nil
}

// backupCleanupJob applies the configured retention to the backup bundles and each database's older single copies.
type backupCleanupJob struct {
	fs     fsx.FS
	stores []*store.Store
	// migrated are the databases whose copies from before a migration are pruned; settings.db keeps its own on-change copies.
	migrated  []*store.Store
	directory string
	cache     *settings.Cache
	clock     clock.Clock
	logger    *slog.Logger
}

func (j backupCleanupJob) Run(ctx context.Context, _ jobs.Job) error {
	scratch := filepath.Join(j.directory, verifyingDirName)
	retention := j.cache.Snapshot().BackupRetention()
	var bundles []string
	var err error
	if retention.Mode == settings.BackupKeepDays {
		bundles, err = store.PruneBundles(ctx, j.fs, j.directory, scratch, 0, j.clock.Now().Add(-time.Duration(retention.KeepDays)*24*time.Hour))
	} else {
		bundles, err = store.PruneBundles(ctx, j.fs, j.directory, scratch, int(retention.KeepCount), time.Time{})
	}
	if err != nil {
		return fmt.Errorf("clean backup bundles: %w", err)
	}
	if len(bundles) > 0 {
		j.logger.Info("old backups removed", slog.Int("count", len(bundles)))
	}
	for _, target := range j.stores {
		var removed []string
		var err error
		if retention.Mode == settings.BackupKeepDays {
			cutoff := j.clock.Now().Add(-time.Duration(retention.KeepDays) * 24 * time.Hour)
			removed, err = target.PruneBackupsOlderThan(ctx, j.directory, cutoff)
		} else {
			removed, err = target.PruneBackups(ctx, j.directory, int(retention.KeepCount))
		}
		if err != nil {
			return fmt.Errorf("clean backups of %s: %w", target.Name(), err)
		}
		if len(removed) > 0 {
			j.logger.Info("old backups removed", slog.String("database", target.Name()), slog.Int("count", len(removed)))
		}
	}
	for _, target := range j.migrated {
		removed, err := target.PrunePreMigration(ctx, j.directory, preMigrationCopiesKept)
		if err != nil {
			return fmt.Errorf("clean pre-migration copies of %s: %w", target.Name(), err)
		}
		if len(removed) > 0 {
			j.logger.Info("old pre-migration copies removed", slog.String("database", target.Name()), slog.Int("count", len(removed)))
		}
	}
	return nil
}

// preMigrationCopiesKept is the copy from before the last migration run and the one before it.
const preMigrationCopiesKept = 2

// registerMaintenanceJobs wires the maintenance jobs into the registry and the executor.
func (p *process) registerMaintenanceJobs(registry *jobs.Registry, executor *jobs.Executor) error {
	for _, definition := range maintenanceDefinitions {
		if err := registry.Register(definition); err != nil {
			return err
		}
	}
	// settings.db backs itself up on every change and prunes by keep_settings, so it is left out.
	backedUp := []*store.Store{p.library, p.jobs, p.statistics}
	executor.Handle(databaseAnalyzeJobType, databaseAnalyzeJob{store: p.library, logger: p.logger})
	executor.Handle(databaseMaintenanceJobType, databaseMaintenanceJob{
		stores: []*store.Store{p.settings, p.jobs, p.library, p.statistics, p.metadata}, logger: p.logger,
	})
	executor.Handle(recycleBinCleanupJobType, recycleBinCleanupJob{
		recycleBin: library.NewRecycleBin(p.library, p.fsys, clock.NewSystem()).WithOnline(p.rootOnline), cache: p.cache, logger: p.logger,
	})
	executor.Handle(decisionRetentionJobType, decisionRetentionJob{
		candidates: statistics.NewCandidates(p.statistics), speeds: statistics.NewDownloadSpeeds(p.statistics), keepFull: p.config.Retention.DecisionsFull.AsDuration(),
		clock: clock.NewSystem(), logger: p.logger,
	})
	executor.Handle(previewCleanupJobType, previewCleanupJob{
		fs: p.fsys, dir: filepath.Join(p.config.Paths.ConfigDir, "previews"), physical: library.NewPhysical(p.library), logger: p.logger,
	})
	executor.Handle(historyRetentionJobType, historyRetentionJob{
		sessions: library.NewImportSessions(p.library), acquisitions: library.NewAcquisitions(p.library), moves: library.NewMoveJobs(p.library),
		keepDays: func() int64 { return p.cache.Snapshot().ImportHistoryKeepDays() },
		events:   jobs.NewHistory(p.jobs, clock.NewSystem()), eventDays: func() int { return p.cache.Snapshot().ActivityKeepDays() }, clock: clock.NewSystem(), logger: p.logger})
	executor.Handle(jobRetentionJobType, jobRetentionJob{queue: p.queue, clock: clock.NewSystem(), logger: p.logger})
	executor.Handle(backupJobType, backupJob{
		backup: bundleBackup{
			FS: p.fsys, Directory: p.config.Paths.BackupDir, ConfigPath: p.configPath, Clock: clock.NewSystem(),
			Stores: []*store.Store{p.settings, p.jobs, p.library, p.statistics}, Staging: &p.backupStaging, Version: p.build.Version,
		},
		logger: p.logger,
	})
	executor.Handle(backupCleanupJobType, backupCleanupJob{
		fs: p.fsys, stores: backedUp, migrated: []*store.Store{p.settings, p.jobs, p.library, p.statistics, p.metadata}, directory: p.config.Paths.BackupDir, cache: p.cache, clock: clock.NewSystem(), logger: p.logger,
	})
	return nil
}

func (p *process) enqueueMaintenanceJob(ctx context.Context, jobType jobs.Type) (jobs.EnqueueResult, error) {
	result, err := p.queue.Enqueue(ctx, jobs.Request{
		Type: jobType, ActionKey: string(jobType), Priority: jobs.PriorityLow, Payload: []byte("{}"),
	})
	if err != nil {
		p.logger.Warn("enqueue maintenance", slog.String("type", string(jobType)), slog.Any("error", err))
	}
	return result, err
}

// analyzeDelay lets a burst of sweeps and imports end before the statistics are taken once.
const analyzeDelay = 5 * time.Minute

// databaseAnalyzeJob refreshes the planner statistics of the library after its tables changed size by orders of magnitude.
type databaseAnalyzeJob struct {
	store  *store.Store
	logger *slog.Logger
}

func (j databaseAnalyzeJob) Run(ctx context.Context, _ jobs.Job) error {
	if err := j.store.Analyze(ctx); err != nil {
		return err
	}
	j.logger.Info("query statistics refreshed", slog.String("database", j.store.Name()))
	return nil
}

// enqueueAnalyze asks for the library's statistics to be refreshed in a few minutes; a burst folds into one job.
func (p *process) enqueueAnalyze(ctx context.Context) {
	_, err := p.queue.Enqueue(ctx, jobs.Request{
		Type: databaseAnalyzeJobType, ActionKey: string(databaseAnalyzeJobType) + ":library", Priority: jobs.PriorityLow,
		Payload: []byte("{}"), RunAfter: clock.NewSystem().Now().Add(analyzeDelay),
	})
	if err != nil {
		p.logger.Warn("enqueue statistics refresh", slog.Any("error", err))
	}
}

func (p *process) enqueueDatabaseMaintenance(ctx context.Context) (jobs.EnqueueResult, error) {
	return p.enqueueMaintenanceJob(ctx, databaseMaintenanceJobType)
}

func (p *process) enqueueBackup(ctx context.Context) (jobs.EnqueueResult, error) {
	return p.enqueueMaintenanceJob(ctx, backupJobType)
}

func (p *process) enqueueRecycleBinCleanup(ctx context.Context) (jobs.EnqueueResult, error) {
	return p.enqueueMaintenanceJob(ctx, recycleBinCleanupJobType)
}

func (p *process) enqueueDecisionRetention(ctx context.Context) (jobs.EnqueueResult, error) {
	return p.enqueueMaintenanceJob(ctx, decisionRetentionJobType)
}

func (p *process) enqueueHistoryRetention(ctx context.Context) (jobs.EnqueueResult, error) {
	return p.enqueueMaintenanceJob(ctx, historyRetentionJobType)
}

func (p *process) enqueueJobRetention(ctx context.Context) (jobs.EnqueueResult, error) {
	return p.enqueueMaintenanceJob(ctx, jobRetentionJobType)
}

func (p *process) enqueueBackupCleanup(ctx context.Context) (jobs.EnqueueResult, error) {
	return p.enqueueMaintenanceJob(ctx, backupCleanupJobType)
}

// rootOnline says whether a root folder is reachable; one the settings do not know is taken for online.
func (p *process) rootOnline(rootFolderID int64) bool {
	root, found := p.cache.Snapshot().RootFolder(rootFolderID)
	return !found || root.Online
}
