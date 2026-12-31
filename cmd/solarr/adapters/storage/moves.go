package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/moving/drainjob"
	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/moving/moverjob"
	"github.com/makearr/Solarr/internal/moving/renamejob"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// Drain satisfies apiserver.DrainStarter over drainjob, mapping its sentinels to ones writeError knows (404, 409).
type Drain struct {
	Config drainjob.Config
	Cache  *settings.Cache
}

func (a Drain) StartDrain(ctx context.Context, rootFolderID int64, preview bool) (apiserver.DrainPlanResult, error) {
	result, err := drainjob.Start(ctx, a.Config, rootFolderID, preview)
	switch {
	case errors.Is(err, drainjob.ErrRootFolderNotFound):
		return apiserver.DrainPlanResult{}, settings.ErrNotFound
	case errors.Is(err, drainjob.ErrNoFiles):
		return apiserver.DrainPlanResult{}, apiserver.ErrNothingToDrain
	case err != nil:
		return apiserver.DrainPlanResult{}, err
	}
	return drainPlanResult(result), nil
}

// WorkMove satisfies apiserver.WorkMover over drainjob.StartWorkMove.
type WorkMove struct {
	Config drainjob.Config
	Files  drainjob.WorkFiles
	Works  library.Works
	Cache  *settings.Cache
}

func (a WorkMove) StartWorkMove(ctx context.Context, workID, rootFolderID int64, preview bool) (apiserver.DrainPlanResult, error) {
	mediaType, err := a.Works.MediaTypeOf(ctx, workID)
	if err != nil {
		return apiserver.DrainPlanResult{}, err
	}
	snapshot := a.Cache.Snapshot()
	inLibrary := false
	for _, attachment := range snapshot.CategoryRoots() {
		category, found := snapshot.Category(attachment.CategoryID)
		inLibrary = inLibrary || (attachment.RootFolderID == rootFolderID && found && category.MediaType == mediaType)
	}
	if !inLibrary {
		return apiserver.DrainPlanResult{}, apiserver.ErrRootNotInWorkLibrary
	}
	result, err := drainjob.StartWorkMove(ctx, a.Config, a.Files, workID, rootFolderID, preview)
	switch {
	case errors.Is(err, drainjob.ErrRootFolderNotFound):
		return apiserver.DrainPlanResult{}, settings.ErrNotFound
	case errors.Is(err, drainjob.ErrNothingToMove):
		return apiserver.DrainPlanResult{}, apiserver.ErrNothingToMove
	case err != nil:
		return apiserver.DrainPlanResult{}, err
	}
	return drainPlanResult(result), nil
}

// StopDrain clears drain_state and restores accepts_new -- the settings-only
// half of ADR-51's own "stop draining", not a cancellation of any move job
// already running (DELETE /moves/{id} is that, once it exists).
func (a Drain) StopDrain(ctx context.Context, rootFolderID int64) error {
	if _, found := a.Cache.Snapshot().RootFolder(rootFolderID); !found {
		return settings.ErrNotFound
	}
	if err := a.Cache.SetAcceptsNewForRootFolder(ctx, rootFolderID, true); err != nil {
		return err
	}
	return a.Cache.SetRootFolderDrainState(ctx, rootFolderID, settings.DrainStateNone, nil)
}

func drainPlanResult(result drainjob.Result) apiserver.DrainPlanResult {
	return movePlanResult(result.Plan, result.Accepted, result.MoveJobID)
}

// movePlanResult converts a mover.MovePlan to apiserver's plain data; Drain and Rename share it because both answer the same DrainPlanResult DTO.
func movePlanResult(plan mover.MovePlan, accepted bool, moveJobID int64) apiserver.DrainPlanResult {
	view := apiserver.DrainPlanResult{Accepted: accepted, MoveJobID: moveJobID}
	for _, m := range plan.Moves {
		view.FilesTotal++
		view.BytesTotal += m.SizeBytes
		row := apiserver.DrainMoveRow{
			MediaObjectID: m.MediaObjectID, SourceRelPath: m.SourceRelPath, DestRootFolderID: m.DestRootFolderID,
			DestRelPath: m.DestRelPath, SizeBytes: m.SizeBytes, AffinityKey: m.AffinityKey,
		}
		for _, companion := range m.Companions {
			row.Companions = append(row.Companions, apiserver.MoveCompanionRow(companion))
		}
		view.Moves = append(view.Moves, row)
	}
	for _, r := range plan.Refused {
		view.Refused = append(view.Refused, apiserver.DrainRefusalRow{
			MediaObjectID: r.MediaObjectID, SourceRelPath: r.SourceRelPath, AffinityKey: r.AffinityKey, Reason: r.Reason,
		})
	}
	for _, d := range plan.RootDeltas {
		view.RootDeltas = append(view.RootDeltas, apiserver.RootDeltaRow{
			RootFolderID: d.RootFolderID, BytesIn: d.BytesIn, BytesOut: d.BytesOut,
			ResultingFreeBytes: d.ResultingFreeBytes,
		})
	}
	return view
}

// Rename satisfies apiserver.RenameStarter: the one rename engine, with the names from the library's media type.
type Rename struct {
	Registry *media.Registry
	// Settings answers which roots a library uses.
	Settings *settings.Cache
	Engine   renamejob.Engine
}

// renaming is the library and its media type's naming; a type without one is refused, never renamed by another's formats.
func (a Rename) renaming(categoryID int64) (settings.Category, media.Renaming, error) {
	category, found := a.Settings.Snapshot().Category(categoryID)
	if !found {
		return settings.Category{}, nil, fmt.Errorf("%w: category %d", settings.ErrNotFound, categoryID)
	}
	renaming, ok := media.Capability[media.Renaming](a.Registry, media.Key(category.MediaType))
	if !ok {
		return settings.Category{}, nil, fmt.Errorf("%w: a %s library has no naming to rename by", apiserver.ErrNotBuiltForMediaType, category.MediaType)
	}
	if category.Naming != nil && category.Naming.RenameMode() == settings.RenameExistingNever {
		return settings.Category{}, nil, fmt.Errorf("%w: %s", apiserver.ErrRenameOff, category.Name)
	}
	return category, renaming, nil
}

// StartLibraryRename renames the library's works on each of its roots.
func (a Rename) StartLibraryRename(
	ctx context.Context, categoryID, workID int64, preview bool,
) ([]apiserver.RootRename, error) {
	category, renaming, err := a.renaming(categoryID)
	if err != nil {
		return nil, err
	}
	return a.renameRoots(ctx, renaming, category, workID, preview)
}

func (a Rename) renameRoots(
	ctx context.Context, renaming media.Renaming, category settings.Category, workID int64, preview bool,
) ([]apiserver.RootRename, error) {
	var renames []apiserver.RootRename
	for _, root := range a.Settings.Snapshot().RootFoldersForCategory(category.ID) {
		result, err := a.start(ctx, renaming, category, root.ID, workID, preview)
		if err != nil {
			return nil, err
		}
		renames = append(renames, apiserver.RootRename{RootFolderID: root.ID, Plan: result})
	}
	return renames, nil
}

// PreviewAs answers what one work's files would be renamed to under another naming, such as one for an order not
// yet applied; ErrRenameOff and the refusals of a preview are the same.
func (a Rename) PreviewAs(ctx context.Context, categoryID, workID int64, naming media.Renaming) ([]apiserver.RootRename, error) {
	category, _, err := a.renaming(categoryID)
	if err != nil {
		return nil, err
	}
	return a.renameRoots(ctx, naming, category, workID, true)
}

// StartRename renames every file of the library a root belongs to on that root.
func (a Rename) StartRename(ctx context.Context, rootFolderID int64, preview bool) (apiserver.DrainPlanResult, error) {
	for _, attachment := range a.Settings.Snapshot().CategoryRoots() {
		if attachment.RootFolderID != rootFolderID {
			continue
		}
		category, renaming, err := a.renaming(attachment.CategoryID)
		if err != nil {
			return apiserver.DrainPlanResult{}, err
		}
		return a.start(ctx, renaming, category, rootFolderID, 0, preview)
	}
	return apiserver.DrainPlanResult{}, fmt.Errorf("%w: root folder %d belongs to no library", settings.ErrNotFound, rootFolderID)
}

func (a Rename) start(
	ctx context.Context, renaming media.Renaming, category settings.Category, rootFolderID, workID int64, preview bool,
) (apiserver.DrainPlanResult, error) {
	plan, jobID, warnings, err := a.Engine.Start(ctx, renaming, category, rootFolderID, workID, preview)
	if err != nil {
		return apiserver.DrainPlanResult{}, err
	}
	result := movePlanResult(plan, jobID != 0, jobID)
	for i, move := range result.Moves {
		result.Moves[i].Warnings = warnings[move.MediaObjectID]
	}
	return result, nil
}

// MoveJobs satisfies apiserver.MoveJobLister; reason filtering happens in Go because library.MoveJobs.List filters only by state and move job counts are small.
type MoveJobs struct {
	MoveJobs library.MoveJobs
	// Queue runs the job again after a resume.
	Queue *jobs.Queue
	Clock clock.Clock
}

// PauseMoveJob stops the job after the file in hand.
func (a MoveJobs) PauseMoveJob(ctx context.Context, id int64) error {
	return a.transition(ctx, id, a.MoveJobs.Pause)
}

// ResumeMoveJob continues a paused job on the queue.
func (a MoveJobs) ResumeMoveJob(ctx context.Context, id int64) error {
	if err := a.transition(ctx, id, a.MoveJobs.Resume); err != nil {
		return err
	}
	if _, err := moverjob.Enqueue(ctx, a.Queue, id); err != nil {
		return fmt.Errorf("enqueue resumed move job %d: %w", id, err)
	}
	return nil
}

// CancelMoveJob ends a job that has not finished.
func (a MoveJobs) CancelMoveJob(ctx context.Context, id int64) error {
	return a.transition(ctx, id, func(ctx context.Context, id int64) (bool, error) {
		return a.MoveJobs.Cancel(ctx, id, a.Clock.Now().Unix())
	})
}

// transition applies one state change, telling a missing job from one in the wrong state.
func (a MoveJobs) transition(ctx context.Context, id int64, change func(context.Context, int64) (bool, error)) error {
	changed, err := change(ctx, id)
	if err != nil {
		return err
	}
	if changed {
		return nil
	}
	if _, err := a.MoveJobs.Get(ctx, id); errors.Is(err, sql.ErrNoRows) {
		return settings.ErrNotFound
	} else if err != nil {
		return err
	}
	return apiserver.ErrMoveJobNotInState
}

func (a MoveJobs) ListMoveJobs(ctx context.Context, filterReason, filterState string) ([]apiserver.MoveJobRow, error) {
	rows, err := a.MoveJobs.List(ctx, filterState)
	if err != nil {
		return nil, err
	}
	changes, err := a.MoveJobs.LibraryChanges(ctx)
	if err != nil {
		return nil, err
	}
	failed := func(id int64) bool {
		job, err := a.MoveJobs.Get(ctx, id)
		return err == nil && job.State == library.MoveJobFailed
	}
	var views []apiserver.MoveJobRow
	for _, row := range rows {
		if filterReason != "" && row.Reason != filterReason {
			continue
		}
		view := moveJobRow(row)
		view.TypeChange, view.MoveBackOf = typeChangeRow(changes[row.ID], failed)
		views = append(views, view)
	}
	return views, nil
}

func moveJobRow(row library.Job) apiserver.MoveJobRow {
	view := apiserver.MoveJobRow{
		ID: row.ID, Reason: row.Reason, State: row.State, SourceRootID: row.SourceRootID,
		FilesTotal: row.FilesTotal, FilesDone: row.FilesDone,
		BytesTotal: row.BytesTotal, BytesDone: row.BytesDone,
		CreatedAt: time.Unix(row.CreatedAt, 0), Error: row.Error,
	}
	if row.FinishedAt != nil {
		at := time.Unix(*row.FinishedAt, 0)
		view.FinishedAt = &at
	}
	return view
}
