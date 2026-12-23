package app

import (
	"context"
	"log/slog"

	"github.com/makearr/Solarr/cmd/solarr/adapters/settingsview"
	"github.com/makearr/Solarr/cmd/solarr/adapters/storage"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/moving/drainjob"
	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/moving/moverjob"
	"github.com/makearr/Solarr/internal/moving/placement"
	"github.com/makearr/Solarr/internal/moving/renamejob"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// registerMoverJob wires ADR-51's move.apply into the registry and executor; DrainCompletion marks the source root DRAINED once a DRAIN job's files have all moved and it is empty.
func (p *process) registerMoverJob(registry *jobs.Registry, executor *jobs.Executor) error {
	if err := registry.Register(moverjob.Definition); err != nil {
		return err
	}
	job := moverjob.NewJob(moverjob.Config{
		FS: p.fsys, MoveJobs: library.NewMoveJobs(p.library), Physical: library.NewPhysical(p.library), Links: library.NewObjectLinks(p.library),
		Roots: settingsview.MoverRoots{Roots: settingsview.Roots{Cache: p.cache}},
		DrainCompletion: drainjob.Completer{
			Roots: settingsview.DrainRoots{Cache: p.cache}, Files: library.NewPhysical(p.library),
		},
		Finished: func(ctx context.Context, moveJobID int64) {
			if err := p.libraryMove().SettleTypeChange(ctx, moveJobID); err != nil {
				p.logger.Warn("type change of a finished move not settled", slog.Int64("move_job_id", moveJobID), slog.Any("error", err))
			}
			p.requestCategoryCounts(ctx)
			p.recordMoveJobPush(ctx, moveJobID)
		},
		Failed: func(ctx context.Context, moveJobID int64) {
			if err := p.libraryMove().UndoLibraryChange(ctx, moveJobID); err != nil {
				p.logger.Warn("library change of a failed move not undone", slog.Int64("move_job_id", moveJobID), slog.Any("error", err))
			}
		},
		Permissions: p.libraryPermissions, Clock: clock.NewSystem(), Logger: p.logger,
	})
	executor.Handle(moverjob.JobType, job)
	if err := registry.Register(renamejob.AutomaticDefinition); err != nil {
		return err
	}
	renamer := storage.Rename{Registry: p.media, Settings: p.cache, Engine: p.renameEngine()}
	executor.Handle(renamejob.AutomaticJobType, renamejob.NewAutomaticJob(renamejob.AutomaticConfig{
		Libraries: p.automaticRenameLibraries,
		Rename: func(ctx context.Context, categoryID int64) error {
			_, err := renamer.StartLibraryRename(ctx, categoryID, 0, false)
			return err
		},
		MoveJobs: library.NewMoveJobs(p.library), Logger: p.logger,
	}))
	return nil
}

// automaticRenameLibraries are the libraries whose naming renames existing files without being asked.
func (p *process) automaticRenameLibraries() []int64 {
	var ids []int64
	for _, category := range p.cache.Snapshot().Categories() {
		if category.Naming != nil && category.Naming.RenameMode() == settings.RenameExistingAutomatic {
			ids = append(ids, category.ID)
		}
	}
	return ids
}

// automaticRenameTask is the registered sweep that renames libraries set to rename automatically.
func (p *process) automaticRenameTask() jobs.Task {
	return jobs.Task{
		Key: renamejob.AutomaticScheduleKey, Name: "Rename libraries set to rename automatically", DefaultCadence: automaticRenameScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryLibrary,
		Enqueue: func(ctx context.Context) (jobs.EnqueueResult, error) { return renamejob.EnqueueAutomatic(ctx, p.queue) },
	}
}

// libraryPermissions is a library's Set Permissions for the move engine; ok is false when it is off.
func (p *process) libraryPermissions(categoryID int64) (mover.Permissions, bool, error) {
	category, found := p.cache.Snapshot().Category(categoryID)
	if !found || !category.FileManagement.SetPermissions {
		return mover.Permissions{}, false, nil
	}
	management := category.FileManagement
	permissions, err := mover.PermissionsOf(management.FolderMode(), management.FileMode(), management.ChownGroup, lookupGroupID)
	return permissions, err == nil, err
}

// renameEngine is the one rename every library uses; its media type only names the files.
// libraryMove moves works between libraries, into a type that adopts them and back.
func (p *process) libraryMove() storage.LibraryMove {
	moveJobs := library.NewMoveJobs(p.library)
	return storage.LibraryMove{
		Registry: p.media, Settings: p.cache, Engine: p.renameEngine(), Works: library.NewWorks(p.library),
		Desired: library.NewDesired(p.library), MoveJobs: moveJobs, Clock: clock.NewSystem(),
		Selection: p.worksMonitor(), DefaultProfileID: p.defaultQualityProfileID, Affinity: p.cache,
		KeepWork:       library.NewWorks(p.library).KeepWorkInPlace,
		OnMoved:        func(ctx context.Context) { p.requestCategoryCounts(ctx) },
		TypeChangeJobs: moveJobs, TypeChangeWorks: library.NewIdentity(p.library),
		TypeChangeFiles: typeChangeFiles{Physical: library.NewPhysical(p.library), Unidentified: library.NewUnidentified(p.library)},
		Rescan: func(ctx context.Context, rootFolderID, categoryID int64, directories []string) error {
			_, err := scan.EnqueueDirectories(ctx, p.queue, rootFolderID, categoryID, directories)
			return err
		},
		Logger: p.logger,
	}
}

// typeChangeFiles reads where files are and queues them for a person.
type typeChangeFiles struct {
	library.Physical
	library.Unidentified
}

func (p *process) renameEngine() renamejob.Engine {
	return renamejob.Engine{
		Config: renamejob.Config{
			Roots: settingsview.DrainRoots{Cache: p.cache}, MoveJobs: library.NewMoveJobs(p.library), Queue: p.queue, Clock: clock.NewSystem(),
			LibraryRoots: p.libraryRootCandidates,
		},
		Files: library.NewPhysical(p.library), FS: p.fsys,
	}
}

// libraryRootCandidates are a library's roots as placement reads them: the same candidates new files are placed from.
func (p *process) libraryRootCandidates(categoryID int64) []placement.RootCandidate {
	snapshot := p.cache.Snapshot()
	var candidates []placement.RootCandidate
	for _, attachment := range snapshot.CategoryRoots() {
		if attachment.CategoryID != categoryID {
			continue
		}
		if root, found := snapshot.RootFolder(attachment.RootFolderID); found {
			candidates = append(candidates, placement.CandidateOf(root, attachment.AcceptsNew))
		}
	}
	return candidates
}
