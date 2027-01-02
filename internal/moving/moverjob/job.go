// Package moverjob is ADR-51's resumable Apply: per move_item it calls mover.ApplyOne, RECORDs (Physical.Relocate), UNLINKs the old path and TIDYs empty directories, mirroring importjob's pure-engine/persist/orchestrate split.
package moverjob

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"path"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/iogate"
)

// JobType is the registered type of one Apply run over an accepted move plan.
const JobType = jobs.Type("move.apply")

// Definition declares how the job behaves -- bulk, resumable, and never in
// front of anything interactive, the same reasoning importjob.Definition
// already gives.
var Definition = jobs.Definition{
	Name: "Moving files",
	Type: JobType, Pool: jobs.PoolMove, Mutating: true, MaxAttempts: 3,
}

// ActionKeyFor deduplicates concurrent submissions of the same move job.
func ActionKeyFor(moveJobID int64) string {
	return fmt.Sprintf("%s:%d", JobType, moveJobID)
}

// Payload is what an Apply run carries: which already-persisted move_job to
// work through. The plan itself is not re-derived here -- library.MoveJobs
// already holds it, one move_item row per file mover.Plan approved.
type Payload struct {
	MoveJobID int64 `json:"move_job_id"`
}

// RootFolder is the subset of settings.RootFolder Apply needs; FSID is not persisted on move_item, so Apply re-derives it fresh from the root the file lives under.
type RootFolder struct {
	Path string
	FSID string
}

// RootFolders resolves a root id to its path and filesystem; the package does not import internal/db/settings, and a cmd/solarr adapter bridges the cache.
type RootFolders interface {
	RootFolder(rootFolderID int64) (RootFolder, bool)
}

// DrainCompletion closes ADR-51's drain lifecycle, advancing DRAINING to DRAINED when a root is emptied; optional (nil leaves drain_state alone), and an adapter over drainjob answers it since this package cannot list a root's paths.
type DrainCompletion interface {
	CompleteDrainIfEmpty(ctx context.Context, rootFolderID, moveJobID int64) error
}

// Permissions answers a library's Set Permissions; ok is false when it is off.
type Permissions func(categoryID int64) (permissions mover.Permissions, ok bool, err error)

// Job runs one move.apply execution: claim the next pending item, apply it,
// record and unlink, repeat until the job's items are all terminal.
type Job struct {
	fsys            fsx.FS
	moveJobs        library.MoveJobs
	physical        library.Physical
	links           library.ObjectLinks
	roots           RootFolders
	drainCompletion DrainCompletion
	finished        func(ctx context.Context, moveJobID int64)
	failed          func(ctx context.Context, moveJobID int64)
	permissions     Permissions
	crossCopy       mover.Placer
	place           mover.Placer
	clock           clock.Clock
	logger          *slog.Logger
}

// Config is what a Job needs. Every field is required except Logger and
// DrainCompletion.
type Config struct {
	FS       fsx.FS
	MoveJobs library.MoveJobs
	Physical library.Physical
	// Links records the further path a copy to another library places.
	Links           library.ObjectLinks
	Roots           RootFolders
	DrainCompletion DrainCompletion
	// Finished runs after a job's files have moved, for the libraries' counts that follow the files; nil does nothing.
	Finished func(ctx context.Context, moveJobID int64)
	// Failed runs when a job moved no file at all, to undo what was changed for the files to follow; nil does nothing.
	Failed func(ctx context.Context, moveJobID int64)
	// Permissions is optional; a rename run for one library applies it to what it moves.
	Permissions Permissions
	// Place runs the copy step, through the node broker when one is wired; nil copies here.
	Place  mover.Placer
	Clock  clock.Clock
	Logger *slog.Logger
}

// NewJob builds the handler.
func NewJob(config Config) *Job {
	logger := config.Logger
	if logger == nil {
		logger = slog.Default()
	}
	place := config.Place
	if place == nil {
		place = func(ctx context.Context, sourceAbs, destAbs string, sizeBytes int64, ladder []mover.PlaceMethod) (mover.PlaceMethod, error) {
			return mover.PlaceOne(ctx, config.FS, sourceAbs, destAbs, sizeBytes, ladder)
		}
	}
	return &Job{
		crossCopy: config.Place, place: place,
		fsys: config.FS, moveJobs: config.MoveJobs, physical: config.Physical, links: config.Links,
		roots: config.Roots, drainCompletion: config.DrainCompletion, finished: config.Finished, failed: config.Failed, permissions: config.Permissions,
		clock: config.Clock, logger: logger,
	}
}

// Run works through the job's pending items until none remain; one item's failure is recorded as MoveItemFailed without stopping the rest, and a retry resumes since NextPendingItem skips DONE and FAILED.
func (j *Job) Run(ctx context.Context, job jobs.Job) error {
	var payload Payload
	if err := json.Unmarshal(job.Payload, &payload); err != nil {
		return jobs.Terminalf("moverjob.payload", string(job.Type), err)
	}

	moveJob, err := j.moveJobs.Get(ctx, payload.MoveJobID)
	if err != nil {
		return fmt.Errorf("moverjob: get move job %d: %w", payload.MoveJobID, err)
	}
	if stopped(moveJob.State) {
		return nil
	}
	if moveJob.State == library.MoveJobPlanned {
		if err := j.moveJobs.SetRunning(ctx, moveJob.ID); err != nil {
			return fmt.Errorf("moverjob: set move job %d running: %w", moveJob.ID, err)
		}
	}
	olderPlan, err := j.olderJobPlan(ctx, moveJob.ID)
	if err != nil {
		return err
	}

	permissions := j.permissionsFor(moveJob)
	names, err := j.orderOf(ctx, moveJob.ID)
	if err != nil {
		return err
	}
	run := run{job: job, moveJob: moveJob, names: names, olderPlan: olderPlan, permissions: permissions}
	for {
		current, err := j.moveJobs.Get(ctx, moveJob.ID)
		if err != nil {
			return fmt.Errorf("moverjob: reread move job %d: %w", moveJob.ID, err)
		}
		if stopped(current.State) {
			j.logger.Info("move job stopped", slog.Int64("move_job_id", moveJob.ID), slog.String("state", current.State))
			return nil
		}
		item, err := j.moveJobs.NextPendingItem(ctx, moveJob.ID)
		if errors.Is(err, sql.ErrNoRows) {
			break
		}
		if err != nil {
			return fmt.Errorf("moverjob: next pending item for job %d: %w", moveJob.ID, err)
		}

		if err := j.moveInOrder(ctx, run, item); err != nil {
			return err
		}
	}

	if reason, none, err := j.movedNothing(ctx, moveJob); err != nil {
		return err
	} else if none {
		j.logger.Warn("move job moved no file", slog.Int64("move_job_id", moveJob.ID), slog.String("error", reason))
		if err := j.moveJobs.Finish(ctx, moveJob.ID, library.MoveJobFailed, j.clock.Now().Unix(), reason); err != nil {
			return err
		}
		if j.failed != nil {
			j.failed(ctx, moveJob.ID)
		}
		return nil
	}
	j.logger.Info("move job finished", slog.Int64("move_job_id", moveJob.ID))
	if err := j.moveJobs.Finish(ctx, moveJob.ID, library.MoveJobDone, j.clock.Now().Unix(), ""); err != nil {
		return err
	}
	if j.finished != nil {
		j.finished(ctx, moveJob.ID)
	}

	if j.drainCompletion != nil && moveJob.Reason == string(mover.ReasonDrain) && moveJob.SourceRootID != nil {
		if err := j.drainCompletion.CompleteDrainIfEmpty(ctx, *moveJob.SourceRootID, moveJob.ID); err != nil {
			// The move itself already succeeded and is recorded -- failing
			// the whole job over a drain_state bookkeeping error would only
			// cause a pointless retry of already-finished work.
			j.logger.Warn("drain completion check failed",
				slog.Int64("move_job_id", moveJob.ID), slog.Int64("root_folder_id", *moveJob.SourceRootID),
				slog.String("error", err.Error()))
		}
	}
	return nil
}

// run is what every item of one Apply run shares.
type run struct {
	job         jobs.Job
	moveJob     library.Job
	names       *order
	olderPlan   map[int64]mover.PlannedMove
	permissions *mover.Permissions
}

// moveInOrder moves item after whatever stands at its new name; files waiting for each other move as one, so a pause
// never leaves one of them set aside.
func (j *Job) moveInOrder(ctx context.Context, r run, item library.Item) error {
	chain, cycle := r.names.ahead(item)
	if len(cycle) > 0 {
		turn := opened(cycle)
		first := turn[len(turn)-1]
		if err := j.park(ctx, first); err != nil {
			if errors.Is(err, context.Canceled) {
				return err
			}
			return j.settle(ctx, r, first, err)
		}
		r.names.release(first)
		for _, member := range turn {
			if err := j.moveOne(ctx, r, member); err != nil {
				return err
			}
		}
	}
	for index := len(chain) - 1; index >= 0; index-- {
		current, err := j.moveJobs.Get(ctx, r.moveJob.ID)
		if err != nil {
			return fmt.Errorf("moverjob: reread move job %d: %w", r.moveJob.ID, err)
		}
		if stopped(current.State) {
			return nil
		}
		if err := j.moveOne(ctx, r, chain[index]); err != nil {
			return err
		}
	}
	return nil
}

// moveOne moves one item; only an error that ends the whole run comes back.
func (j *Job) moveOne(ctx context.Context, r run, item library.Item) error {
	err := j.applyItem(ctx, r.names, item, diskKind(r.moveJob.Reason), r.permissions, plannedMoveOf(item, r.olderPlan))
	if err == nil {
		r.names.release(item)
		return nil
	}
	return j.settle(ctx, r, item, err)
}

// settle records an item's failure, or hands back the error the job is to be retried for.
func (j *Job) settle(ctx context.Context, r run, item library.Item, err error) error {
	// FAILED is terminal, and no node to copy with is no fault of the item: the job is asked again.
	if errors.Is(err, nodes.ErrNoRunner) {
		return jobs.Retryablef("moverjob.no_node", string(r.job.Type), err)
	}
	if errors.Is(err, errAfterMove) {
		// The bytes are already at the new path: FAILED is terminal, so the job fails retryably and the next run's
		// recovery (destination present, source gone) finishes the bookkeeping.
		return fmt.Errorf("moverjob: move job %d: %w", r.moveJob.ID, err)
	}
	if ctx.Err() != nil {
		return fmt.Errorf("moverjob: move job %d: %w", r.moveJob.ID, err)
	}
	if back := j.unpark(ctx, item); back != nil {
		err = errors.Join(err, back)
	}
	j.logger.Warn("move item failed",
		slog.Int64("move_job_id", r.moveJob.ID), slog.Int64("media_object_id", item.MediaObjectID),
		slog.String("error", err.Error()))
	if setErr := j.moveJobs.SetItemState(ctx, r.moveJob.ID, item.MediaObjectID, library.MoveItemFailed, err.Error()); setErr != nil {
		return fmt.Errorf("moverjob: record failure for item %d: %w", item.MediaObjectID, setErr)
	}
	r.names.release(item)
	r.names.stuck[source(item)] = true
	return nil
}

// movedNothing says whether every item of a job failed, and the first failure's text.
func (j *Job) movedNothing(ctx context.Context, moveJob library.Job) (reason string, none bool, err error) {
	items, err := j.moveJobs.ListItems(ctx, moveJob.ID)
	if err != nil {
		return "", false, fmt.Errorf("moverjob: list items of job %d: %w", moveJob.ID, err)
	}
	for _, item := range items {
		if item.State != library.MoveItemFailed {
			return "", false, nil
		}
		if reason == "" {
			reason = item.Error
		}
	}
	return reason, len(items) > 0, nil
}

// errAfterMove marks a failure after the bytes reached their destination, which must be retried and never ends the item.
var errAfterMove = errors.New("moverjob: bytes moved, bookkeeping failed")

// stopped is a job a person paused or cancelled; the loop ends after the file in hand and a resume enqueues it again.
func stopped(state string) bool {
	return state == library.MoveJobPaused || state == library.MoveJobCancelled
}

// DiskKindRename is the disk-turn kind of a move that only renames; every other reason is a drain's kind of work.
const DiskKindRename = "rename"

func diskKind(reason string) string {
	if reason == string(mover.ReasonRename) {
		return DiskKindRename
	}
	return ""
}

// applyItem moves one file in ADR-51's copy-verify-repoint-unlink order (Invariant 77): ApplyOne, RECORD, UNLINK, then TIDY; repoint and unlink are here because ApplyOne imports no store.
func (j *Job) applyItem(
	ctx context.Context, names *order, item library.Item, kind string, permissions *mover.Permissions, planned mover.PlannedMove,
) error {
	paths, err := j.physical.PathsForObject(ctx, item.MediaObjectID)
	if err != nil {
		return fmt.Errorf("paths for media object %d: %w", item.MediaObjectID, err)
	}
	if len(paths) == 0 {
		return fmt.Errorf("media object %d has no library_path left to move", item.MediaObjectID)
	}
	primary := paths[0]
	// A rescan after a folder was renamed by hand leaves the old row, missing, before the file's present one.
	for _, candidate := range paths {
		if candidate.IsPrimary == 1 && !candidate.MissingSince.Valid {
			primary = candidate
			break
		}
	}
	// A rename of a shared file's further path names that path; the primary is only the default.
	for _, candidate := range paths {
		if item.SourceRootID != 0 && candidate.RootFolderID == item.SourceRootID && !candidate.MissingSince.Valid &&
			(candidate.RelPath == item.SourceRelPath || candidate.RelPath == parkedName(item.SourceRelPath, item.MoveJobID)) {
			primary = candidate
		}
	}

	if primary.RootFolderID != item.DestRootID || primary.RelPath != item.DestRelPath {
		if primary, item, err = j.settleNames(ctx, names, paths, primary, item); err != nil {
			return err
		}
	}

	if primary.RootFolderID == item.DestRootID && primary.RelPath == item.DestRelPath {
		// The saved plan supplies the old path if a crash followed RECORD but preceded UNLINK.
		// A name another item moves to may hold that item's file by now.
		if !item.KeepSource && planned.MediaObjectID == item.MediaObjectID && !names.claimed[place{planned.SourceRootFolderID, planned.SourceRelPath}] {
			j.removeMovedSource(ctx, planned)
		}
		j.moveCompanions(ctx, item, primary.RootFolderID, permissions)
		return j.moveJobs.SetItemState(ctx, item.MoveJobID, item.MediaObjectID, library.MoveItemDone, "")
	}

	sourceRoot, ok := j.roots.RootFolder(primary.RootFolderID)
	if !ok {
		return fmt.Errorf("source root %d has no known path", primary.RootFolderID)
	}
	if item.KeepSource {
		copyRoot, _ := j.roots.RootFolder(item.DestRootID)
		return iogate.OnDisk(ctx, kind, []string{sourceRoot.Path, copyRoot.Path}, func() error {
			return j.copyItem(ctx, item, primary.RootFolderID, primary.RelPath, sourceRoot, permissions)
		})
	}
	destRoot, ok := j.roots.RootFolder(item.DestRootID)
	if !ok {
		return fmt.Errorf("destination root %d has no known path", item.DestRootID)
	}

	move := mover.PlannedMove{
		MediaObjectID: item.MediaObjectID, SourceRootFolderID: primary.RootFolderID,
		SourceRelPath: primary.RelPath, DestRootFolderID: item.DestRootID, DestRelPath: item.DestRelPath,
		SizeBytes: item.Bytes, AffinityKey: item.AffinityKey,
		SameFilesystem: sourceRoot.FSID != "" && sourceRoot.FSID == destRoot.FSID,
	}
	rootPath := func(rootFolderID int64) (string, bool) {
		root, ok := j.roots.RootFolder(rootFolderID)
		return root.Path, ok
	}
	if err := iogate.OnDisk(ctx, kind, []string{sourceRoot.Path, destRoot.Path}, func() error {
		return mover.ApplyOne(ctx, j.fsys, move, rootPath, j.crossCopy)
	}); err != nil {
		return fmt.Errorf("apply: %w", err)
	}
	if permissions != nil {
		destAbs, err := mover.RootRelativePath(j.fsys, destRoot.Path, item.DestRelPath)
		if err == nil {
			err = mover.ApplyPermissions(j.fsys, destRoot.Path, destAbs, *permissions)
		}
		if err != nil {
			j.logger.Warn("permissions not set", slog.String("path", destAbs), slog.Any("error", err))
		}
	}
	if err := j.moveJobs.SetItemState(ctx, item.MoveJobID, item.MediaObjectID, library.MoveItemVerified, ""); err != nil {
		return fmt.Errorf("%w: record verified: %w", errAfterMove, err)
	}

	if err := j.physical.Relocate(
		ctx, primary.RootFolderID, primary.RelPath, item.DestRootID, item.DestRelPath,
	); err != nil {
		if errors.Is(err, library.ErrDestinationOccupied) || errors.Is(err, library.ErrPathNotFound) {
			// No retry can change either answer, so the item ends and the file is back where its record says.
			return errors.Join(fmt.Errorf("record relocation: %w", err), j.undoRename(move, sourceRoot, destRoot))
		}
		return fmt.Errorf("%w: record relocation: %w", errAfterMove, err)
	}

	sourceAbs, err := mover.RootRelativePath(j.fsys, sourceRoot.Path, primary.RelPath)
	if err != nil {
		return fmt.Errorf("%w: source path before unlink: %w", errAfterMove, err)
	}
	// A move onto itself did nothing, and unlinking its "source" would delete the only copy.
	if destAbs, err := mover.RootRelativePath(j.fsys, destRoot.Path, item.DestRelPath); err == nil && destAbs == sourceAbs {
		return j.moveJobs.SetItemState(ctx, item.MoveJobID, item.MediaObjectID, library.MoveItemDone, "")
	}
	if err := j.fsys.Remove(sourceAbs); err != nil && !errors.Is(err, fs.ErrNotExist) {
		// SameFilesystem's own rename(2) already moved the file, so a
		// same-filesystem move reaches here with nothing left to unlink --
		// ErrNotExist is the expected outcome then, not a failure.
		return fmt.Errorf("%w: unlink source %q: %w", errAfterMove, sourceAbs, err)
	}
	j.moveCompanions(ctx, item, primary.RootFolderID, permissions)
	j.tidy(path.Dir(sourceAbs), sourceRoot.Path)

	return j.moveJobs.SetItemState(ctx, item.MoveJobID, item.MediaObjectID, library.MoveItemDone, "")
}

// errSourceGone is a file no longer where the library last saw it: renamed or removed since the move was planned.
var errSourceGone = errors.New("the source file is gone")

// settleNames reads where the file is now, and gives it a numbered name when its destination holds other content.
func (j *Job) settleNames(
	ctx context.Context, names *order, paths []library.PathRow, primary library.PathRow, item library.Item,
) (library.PathRow, library.Item, error) {
	sourceRoot, sourceKnown := j.roots.RootFolder(primary.RootFolderID)
	destRoot, destKnown := j.roots.RootFolder(item.DestRootID)
	if !sourceKnown || !destKnown {
		return primary, item, nil
	}
	sourceAbs, there, err := j.present(sourceRoot.Path, primary.RelPath)
	// A rescan may have recorded the file's new name beside the one the move was planned from.
	for _, candidate := range paths {
		if err != nil || there {
			break
		}
		if root, ok := j.roots.RootFolder(candidate.RootFolderID); ok && candidate.IsPrimary == 1 && !candidate.MissingSince.Valid {
			abs, found, statErr := j.present(root.Path, candidate.RelPath)
			if statErr == nil && found {
				primary, sourceRoot, sourceAbs, there = candidate, root, abs, true
			}
		}
	}
	if err != nil {
		return primary, item, fmt.Errorf("source path: %w", err)
	}
	if !there {
		// A rename that went through before the process stopped leaves the file at its destination.
		destAbs, err := mover.RootRelativePath(j.fsys, destRoot.Path, item.DestRelPath)
		if err == nil && !item.KeepSource && sourceRoot.FSID != "" && sourceRoot.FSID == destRoot.FSID {
			if info, err := j.fsys.Lstat(destAbs); err == nil && info.Size == item.Bytes {
				return primary, item, nil
			}
		}
		return primary, item, fmt.Errorf("%w: %q, renamed or removed since the move was planned; a rescan of the library finds it again", errSourceGone, sourceAbs)
	}
	// A swap whose other half failed stays as it was: numbering would leave both files under names nobody asked for.
	if names.stuck[place{item.DestRootID, item.DestRelPath}] {
		return primary, item, nil
	}
	used, err := mover.FreeDestination(ctx, j.fsys, sourceAbs, destRoot.Path, item.DestRelPath, item.Bytes)
	if err != nil || used == item.DestRelPath {
		return primary, item, err
	}
	companions, err := j.moveJobs.Companions(ctx, item.MoveJobID, item.MediaObjectID)
	if err != nil {
		return primary, item, err
	}
	// Kept before anything moves, so a process that stops mid-way looks for the file at the name it was given.
	if err := j.moveJobs.SetItemDestination(ctx, item.MoveJobID, item.MediaObjectID, used, renumbered(companions, item.DestRelPath, used)); err != nil {
		return primary, item, err
	}
	item.DestRelPath = used
	return primary, item, nil
}

func (j *Job) present(root, rel string) (string, bool, error) {
	abs, err := mover.RootRelativePath(j.fsys, root, rel)
	if err != nil {
		return "", false, err
	}
	if _, err := j.fsys.Lstat(abs); errors.Is(err, fs.ErrNotExist) {
		return abs, false, nil
	} else if err != nil {
		return abs, false, err
	}
	return abs, true, nil
}

// renumbered gives the companions named after the file its new name.
func renumbered(companions []library.MoveCompanion, planned, used string) []library.MoveCompanion {
	oldStem, newStem := strings.TrimSuffix(planned, path.Ext(planned)), strings.TrimSuffix(used, path.Ext(used))
	out := slices.Clone(companions)
	for index, companion := range out {
		if ending, ok := strings.CutPrefix(companion.DestRelPath, oldStem); ok && ending != "" && strings.ContainsRune(".-_ ", rune(ending[0])) {
			out[index].DestRelPath = newStem + ending
		}
	}
	return out
}

// undoRename puts a file renamed on one filesystem back to its old name; a copy left its source, so nothing is undone.
func (j *Job) undoRename(move mover.PlannedMove, sourceRoot, destRoot RootFolder) error {
	if !move.SameFilesystem {
		return nil
	}
	sourceAbs, err := mover.RootRelativePath(j.fsys, sourceRoot.Path, move.SourceRelPath)
	if err != nil {
		return fmt.Errorf("put the file back: %w", err)
	}
	if _, err := j.fsys.Lstat(sourceAbs); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	destAbs, err := mover.RootRelativePath(j.fsys, destRoot.Path, move.DestRelPath)
	if err != nil {
		return fmt.Errorf("put the file back: %w", err)
	}
	if err := j.fsys.Rename(destAbs, sourceAbs); err != nil {
		return fmt.Errorf("put the file back: %w", err)
	}
	j.tidy(path.Dir(destAbs), destRoot.Path)
	return nil
}

// olderJobPlan is the saved plan of a job made before items carried their own source; empty for any newer job.
func (j *Job) olderJobPlan(ctx context.Context, jobID int64) (map[int64]mover.PlannedMove, error) {
	planJSON, err := j.moveJobs.Plan(ctx, jobID)
	if err != nil {
		return nil, fmt.Errorf("moverjob: read plan of move job %d: %w", jobID, err)
	}
	if planJSON == "" {
		return nil, nil
	}
	var plan mover.MovePlan
	if err := json.Unmarshal([]byte(planJSON), &plan); err != nil {
		return nil, fmt.Errorf("moverjob: decode plan for job %d: %w", jobID, err)
	}
	planned := make(map[int64]mover.PlannedMove, len(plan.Moves))
	for _, move := range plan.Moves {
		planned[move.MediaObjectID] = move
	}
	return planned, nil
}

// plannedMoveOf is what the item itself says of its move, or the older job's saved plan when it says nothing.
func plannedMoveOf(item library.Item, older map[int64]mover.PlannedMove) mover.PlannedMove {
	if item.SourceRelPath == "" {
		return older[item.MediaObjectID]
	}
	return mover.PlannedMove{
		MediaObjectID: item.MediaObjectID, SourceRootFolderID: item.SourceRootID, SourceRelPath: item.SourceRelPath,
		DestRootFolderID: item.DestRootID, DestRelPath: item.DestRelPath, SizeBytes: item.Bytes, AffinityKey: item.AffinityKey,
	}
}

func (j *Job) removeMovedSource(ctx context.Context, move mover.PlannedMove) {
	sourceRoot, sourceOK := j.roots.RootFolder(move.SourceRootFolderID)
	destRoot, destOK := j.roots.RootFolder(move.DestRootFolderID)
	if !sourceOK || !destOK {
		return
	}
	sourceAbs, err := mover.RootRelativePath(j.fsys, sourceRoot.Path, move.SourceRelPath)
	if err != nil {
		j.logger.Warn("old move source left in place because its path is invalid", slog.Any("error", err))
		return
	}
	destAbs, err := mover.RootRelativePath(j.fsys, destRoot.Path, move.DestRelPath)
	if err != nil {
		j.logger.Warn("old move source left in place because its destination path is invalid", slog.Any("error", err))
		return
	}
	if sourceAbs == destAbs {
		return
	}
	info, err := j.fsys.Lstat(sourceAbs)
	if errors.Is(err, fs.ErrNotExist) {
		j.tidy(path.Dir(sourceAbs), sourceRoot.Path)
		return
	}
	if err != nil {
		j.logger.Warn("old move source left in place", slog.String("path", sourceAbs), slog.Any("error", err))
		return
	}
	if !info.Mode.IsRegular() {
		j.logger.Warn("old move source left in place because it is not a regular file", slog.String("path", sourceAbs))
		return
	}
	if err := mover.Verify(ctx, j.fsys, destAbs, sourceAbs, move.SizeBytes); err != nil {
		j.logger.Warn("old move source left in place because its content differs",
			slog.String("path", sourceAbs), slog.Any("error", err))
		return
	}
	if err := j.fsys.Remove(sourceAbs); err != nil && !errors.Is(err, fs.ErrNotExist) {
		j.logger.Warn("old move source could not be removed", slog.String("path", sourceAbs), slog.Any("error", err))
		return
	}
	j.tidy(path.Dir(sourceAbs), sourceRoot.Path)
}

// moveCompanions moves the item's subtitles, nfo and pictures after it from sourceRootID; one already moved or gone is
// done, one whose new name is taken stays (documentation/reference/naming.md).
func (j *Job) moveCompanions(ctx context.Context, item library.Item, sourceRootID int64, permissions *mover.Permissions) {
	companions, err := j.moveJobs.Companions(ctx, item.MoveJobID, item.MediaObjectID)
	if err != nil {
		j.logger.Warn("companions not read", slog.Int64("media_object_id", item.MediaObjectID), slog.Any("error", err))
		return
	}
	sourceRoot, sourceKnown := j.roots.RootFolder(sourceRootID)
	destRoot, destKnown := j.roots.RootFolder(item.DestRootID)
	if len(companions) == 0 || !sourceKnown || !destKnown {
		return
	}
	rootPath := func(rootFolderID int64) (string, bool) {
		root, ok := j.roots.RootFolder(rootFolderID)
		return root.Path, ok
	}
	for _, companion := range companions {
		sourceAbs, err := mover.RootRelativePath(j.fsys, sourceRoot.Path, companion.SourceRelPath)
		if err != nil {
			j.logger.Warn("companion not moved because its source path is invalid", slog.Any("error", err))
			continue
		}
		destAbs, err := mover.RootRelativePath(j.fsys, destRoot.Path, companion.DestRelPath)
		if err != nil {
			j.logger.Warn("companion not moved because its destination path is invalid", slog.Any("error", err))
			continue
		}
		from := companion.SourceRelPath
		if waiting, err := mover.RootRelativePath(j.fsys, sourceRoot.Path, parkedName(from, item.MoveJobID)); err == nil {
			if _, err := j.fsys.Stat(waiting); err == nil {
				sourceAbs, from = waiting, parkedName(from, item.MoveJobID)
			}
		}
		info, err := j.fsys.Stat(sourceAbs)
		if err != nil || sourceAbs == destAbs {
			continue
		}
		if _, err := j.fsys.Stat(destAbs); err == nil {
			j.logger.Warn("companion left where it is: its new name is taken", slog.String("path", sourceAbs), slog.String("taken", destAbs))
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			j.logger.Warn("companion left where it is: destination could not be checked", slog.String("path", destAbs), slog.Any("error", err))
			continue
		}
		move := mover.PlannedMove{
			MediaObjectID: item.MediaObjectID, SourceRootFolderID: sourceRootID, SourceRelPath: from,
			DestRootFolderID: item.DestRootID, DestRelPath: companion.DestRelPath, SizeBytes: info.Size,
			SameFilesystem: sourceRoot.FSID != "" && sourceRoot.FSID == destRoot.FSID,
		}
		if err := mover.ApplyOne(ctx, j.fsys, move, rootPath, j.crossCopy); err != nil {
			j.logger.Warn("companion not moved", slog.String("path", sourceAbs), slog.Any("error", err))
			continue
		}
		if !move.SameFilesystem && sourceAbs != destAbs {
			if err := j.fsys.Remove(sourceAbs); err != nil && !errors.Is(err, fs.ErrNotExist) {
				j.logger.Warn("companion copied but its old name not removed", slog.String("path", sourceAbs), slog.Any("error", err))
			}
		}
		if permissions != nil {
			if err := mover.ApplyPermissions(j.fsys, destRoot.Path, destAbs, *permissions); err != nil {
				j.logger.Warn("permissions not set", slog.String("path", destAbs), slog.Any("error", err))
			}
		}
		j.tidy(path.Dir(sourceAbs), sourceRoot.Path)
	}
}

// permissionsFor is the job's library's Set Permissions, or nil when it has none or it is off.
func (j *Job) permissionsFor(moveJob library.Job) *mover.Permissions {
	if j.permissions == nil || moveJob.CategoryID == nil {
		return nil
	}
	permissions, ok, err := j.permissions(*moveJob.CategoryID)
	if err != nil {
		j.logger.Warn("permissions not resolved", slog.Int64("move_job_id", moveJob.ID), slog.Any("error", err))
		return nil
	}
	if !ok {
		return nil
	}
	return &permissions
}

// tidy removes now-empty directories from dir up to (never including)
// rootBase. Best-effort: any error, including "not empty", just stops --
// TIDY is a courtesy cleanup, not a correctness guarantee.
func (j *Job) tidy(dir, rootBase string) {
	// dir comes from mover.RootRelativePath, so it is compared with the resolved root, never the configured spelling.
	root, err := j.fsys.Resolve(path.Clean(rootBase))
	if err != nil {
		return
	}
	for dir != root && fsx.Within(root, dir) {
		if err := j.fsys.Remove(dir); err != nil {
			return
		}
		dir = path.Dir(dir)
	}
}

// PlanStore persists a planned move job.
type PlanStore interface {
	Create(ctx context.Context, params library.NewMoveJob) (int64, error)
	AddItems(ctx context.Context, jobID int64, items []library.NewMoveItem) error
}

// Record persists an accepted plan as job, whose totals it fills in; Enqueue then starts it.
func Record(ctx context.Context, plans PlanStore, job library.NewMoveJob, plan mover.MovePlan, keepSource bool) (int64, error) {
	items := make([]library.NewMoveItem, len(plan.Moves))
	job.FilesTotal, job.BytesTotal = int64(len(items)), 0
	for index, move := range plan.Moves {
		items[index] = library.NewMoveItem{
			MediaObjectID: move.MediaObjectID, AffinityKey: move.AffinityKey, KeepSource: keepSource,
			DestRootID: move.DestRootFolderID, DestRelPath: move.DestRelPath, Bytes: move.SizeBytes,
			SourceRootID: move.SourceRootFolderID, SourceRelPath: move.SourceRelPath,
		}
		for _, companion := range move.Companions {
			items[index].Companions = append(items[index].Companions, library.MoveCompanion(companion))
		}
		job.BytesTotal += move.SizeBytes
	}
	jobID, err := plans.Create(ctx, job)
	if err != nil {
		return 0, fmt.Errorf("moverjob: create move job: %w", err)
	}
	if err := plans.AddItems(ctx, jobID, items); err != nil {
		return 0, fmt.Errorf("moverjob: add items to move job %d: %w", jobID, err)
	}
	return jobID, nil
}

// Enqueue submits an Apply run for one already-persisted move job,
// deduplicated by ActionKeyFor.
func Enqueue(ctx context.Context, queue *jobs.Queue, moveJobID int64) (jobs.EnqueueResult, error) {
	data, err := json.Marshal(Payload{MoveJobID: moveJobID})
	if err != nil {
		return jobs.EnqueueResult{}, fmt.Errorf("moverjob: encode payload: %w", err)
	}
	return queue.Enqueue(ctx, jobs.Request{
		Type:      JobType,
		ActionKey: ActionKeyFor(moveJobID),
		Priority:  jobs.PriorityLow,
		Payload:   data,
	})
}

// copyLadder is how a copy to another library shares the file's bytes: independence first, never a symlink (ADR-11).
var copyLadder = []mover.PlaceMethod{mover.PlaceReflink, mover.PlaceHardlink, mover.PlaceCopy}

// copyItem places the file at its destination and records it as a further path of the same media object, leaving the
// source where it is; its companions are placed beside it the same way.
func (j *Job) copyItem(
	ctx context.Context, item library.Item, sourceRootID int64, sourceRel string, sourceRoot RootFolder, permissions *mover.Permissions,
) error {
	destRoot, ok := j.roots.RootFolder(item.DestRootID)
	if !ok {
		return fmt.Errorf("destination root %d has no known path", item.DestRootID)
	}
	sourceAbs, err := mover.RootRelativePath(j.fsys, sourceRoot.Path, sourceRel)
	if err != nil {
		return fmt.Errorf("copy source path: %w", err)
	}
	destAbs, err := mover.RootRelativePath(j.fsys, destRoot.Path, item.DestRelPath)
	if err != nil {
		return fmt.Errorf("copy destination path: %w", err)
	}
	if info, err := j.fsys.Lstat(destAbs); err == nil {
		if info.Mode&fs.ModeSymlink != 0 {
			return fmt.Errorf("copy destination %q is a symlink", destAbs)
		}
		if err := mover.Verify(ctx, j.fsys, sourceAbs, destAbs, item.Bytes); err != nil {
			return fmt.Errorf("destination %q is occupied by different content: %w", destAbs, err)
		}
		if err := j.links.AddLinkedPath(ctx, item.MediaObjectID, item.DestRootID, item.DestRelPath, library.LinkPrimary, 0); err != nil {
			return fmt.Errorf("record existing copy: %w", err)
		}
	} else if errors.Is(err, fs.ErrNotExist) {
		method, err := j.place(ctx, sourceAbs, destAbs, item.Bytes, copyLadder)
		if err != nil {
			return fmt.Errorf("copy %q: %w", sourceAbs, err)
		}
		if permissions != nil {
			if err := mover.ApplyPermissions(j.fsys, destRoot.Path, destAbs, *permissions); err != nil {
				j.logger.Warn("permissions not set", slog.String("path", destAbs), slog.Any("error", err))
			}
		}
		if err := j.links.AddLinkedPath(ctx, item.MediaObjectID, item.DestRootID, item.DestRelPath, linkKindOf(method), 0); err != nil {
			return errors.Join(fmt.Errorf("record the copy: %w", err), j.fsys.Remove(destAbs))
		}
	} else {
		return fmt.Errorf("check copy destination %q: %w", destAbs, err)
	}
	j.copyCompanions(ctx, item, sourceRootID, sourceRoot, destRoot)
	return j.moveJobs.SetItemState(ctx, item.MoveJobID, item.MediaObjectID, library.MoveItemDone, "")
}

// copyCompanions places the item's subtitles, nfo and pictures beside its copy; one whose name is taken is left out.
func (j *Job) copyCompanions(ctx context.Context, item library.Item, sourceRootID int64, sourceRoot, destRoot RootFolder) {
	companions, err := j.moveJobs.Companions(ctx, item.MoveJobID, item.MediaObjectID)
	if err != nil {
		j.logger.Warn("companions not read", slog.Int64("media_object_id", item.MediaObjectID), slog.Any("error", err))
		return
	}
	for _, companion := range companions {
		sourceAbs, err := mover.RootRelativePath(j.fsys, sourceRoot.Path, companion.SourceRelPath)
		if err != nil {
			j.logger.Warn("companion not copied because its source path is invalid", slog.Any("error", err))
			continue
		}
		destAbs, err := mover.RootRelativePath(j.fsys, destRoot.Path, companion.DestRelPath)
		if err != nil {
			j.logger.Warn("companion not copied because its destination path is invalid", slog.Any("error", err))
			continue
		}
		info, err := j.fsys.Stat(sourceAbs)
		if err != nil {
			continue
		}
		if _, err := j.fsys.Stat(destAbs); err == nil {
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			j.logger.Warn("companion not copied: destination could not be checked", slog.String("path", destAbs), slog.Any("error", err))
			continue
		}
		if _, err := j.place(ctx, sourceAbs, destAbs, info.Size, copyLadder); err != nil {
			j.logger.Warn("companion not copied", slog.String("path", sourceAbs), slog.Int64("source_root", sourceRootID), slog.Any("error", err))
		}
	}
}

// linkKindOf is how a placed copy is recorded: a link of its kind, or a primary copy of its own.
func linkKindOf(method mover.PlaceMethod) string {
	switch method {
	case mover.PlaceReflink:
		return library.LinkReflink
	case mover.PlaceHardlink:
		return library.LinkHardlink
	default:
		return library.LinkPrimary
	}
}
