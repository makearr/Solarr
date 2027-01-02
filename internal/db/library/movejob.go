package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// Move job states (move_job.state).
const (
	MoveJobPlanned = "PLANNED"
	MoveJobRunning = "RUNNING"
	MoveJobPaused  = "PAUSED"
	// MoveJobCancelled keeps the files already moved where they landed and leaves the rest untouched.
	MoveJobCancelled = "CANCELLED"
	MoveJobDone      = "DONE"
	MoveJobFailed    = "FAILED"
)

// Move item states (move_item.state) follow ADR-51's Apply: PENDING, COPIED once bytes are written (same-filesystem rename skips to VERIFIED), VERIFIED when size and hash match, DONE once library_path is repointed and the source unlinked.
const (
	MoveItemPending  = "PENDING"
	MoveItemVerified = "VERIFIED"
	MoveItemDone     = "DONE"
	MoveItemFailed   = "FAILED"
)

// MoveJobs is ADR-51's persistence: a row per move and per file, where a caller stores an accepted plan (mover.Plan is in-memory, ADR-23) so a restart can resume.
type MoveJobs struct{ store *store.Store }

// NewMoveJobs builds it over an open library store.
func NewMoveJobs(opened *store.Store) MoveJobs { return MoveJobs{store: opened} }

// Job is one move_job row.
type Job struct {
	ID           int64
	Reason       string
	SourceRootID *int64
	State        string
	FilesTotal   int64
	FilesDone    int64
	BytesTotal   int64
	BytesDone    int64
	PlanJSON     string
	CreatedAt    int64
	FinishedAt   *int64
	Error        string
	// CategoryID is the library a rename ran for; nil for a move that is not one library's.
	CategoryID *int64
}

// NewMoveJob is what Create needs to start one job.
type NewMoveJob struct {
	Reason       string
	SourceRootID *int64
	FilesTotal   int64
	BytesTotal   int64
	PlanJSON     string
	CreatedAt    int64
	CategoryID   *int64
	// LibraryChange is the change the job's files follow, stored with the job so it is there before any file moves.
	LibraryChange string
}

// Item is one move_item row.
type Item struct {
	MoveJobID     int64
	MediaObjectID int64
	AffinityKey   string
	DestRootID    int64
	DestRelPath   string
	Bytes         int64
	State         string
	Error         string
	// KeepSource copies the file to its destination as a further path instead of moving it.
	KeepSource bool
	// SourceRootID and SourceRelPath say where the file was when planned; zero and empty on an item of an older job.
	SourceRootID  int64
	SourceRelPath string
}

// NewMoveItem is what AddItems needs for one file a plan approved.
type NewMoveItem struct {
	MediaObjectID int64
	AffinityKey   string
	DestRootID    int64
	DestRelPath   string
	Bytes         int64
	// Companions move with the file: its subtitles, nfo, pictures, which are no media objects of their own.
	Companions []MoveCompanion
	// KeepSource copies instead of moving: the file stays and the copy is a further path of it.
	KeepSource bool
	// SourceRootID and SourceRelPath are where the file is when planned, kept so a resumed job can tidy the old path.
	SourceRootID  int64
	SourceRelPath string
}

// MoveCompanion is one file that moves with an item, within the item's root.
type MoveCompanion struct {
	SourceRelPath, DestRelPath string
}

// Create starts one job in MoveJobPlanned, with no items yet.
func (m MoveJobs) Create(ctx context.Context, params NewMoveJob) (int64, error) {
	var id int64
	err := m.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		row, err := librarydb.New(tx).CreateMoveJob(ctx, librarydb.CreateMoveJobParams{
			Reason: params.Reason, SourceRootID: nullInt64(params.SourceRootID),
			FilesTotal: params.FilesTotal, BytesTotal: params.BytesTotal,
			PlanJson: params.PlanJSON, CreatedAt: params.CreatedAt, CategoryID: nullInt64(params.CategoryID),
		})
		if err != nil {
			return err
		}
		id = row.ID
		if params.LibraryChange == "" {
			return nil
		}
		return librarydb.New(tx).SetMoveJobLibraryChange(ctx, librarydb.SetMoveJobLibraryChangeParams{MoveJobID: id, ChangeJson: params.LibraryChange})
	})
	if err != nil {
		return 0, fmt.Errorf("library: create move job: %w", err)
	}
	return id, nil
}

// AddItems records every file one accepted plan approved, in one
// transaction (Invariant 2) -- each starts MoveItemPending, Apply's own
// job to work through them.
func (m MoveJobs) AddItems(ctx context.Context, jobID int64, items []NewMoveItem) error {
	if len(items) == 0 {
		return nil
	}
	for chunk := range slices.Chunk(items, moveItemChunk) {
		err := m.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			queries := librarydb.New(tx)
			for _, item := range chunk {
				if err := queries.InsertMoveItem(ctx, librarydb.InsertMoveItemParams{
					MoveJobID: jobID, MediaObjectID: item.MediaObjectID, AffinityKey: item.AffinityKey,
					DestRootID: item.DestRootID, DestRelPath: item.DestRelPath, Bytes: item.Bytes,
					State: MoveItemPending, KeepSource: boolToInt(item.KeepSource),
					SourceRootID: item.SourceRootID, SourceRelPath: item.SourceRelPath,
				}); err != nil {
					return fmt.Errorf("insert item for media object %d: %w", item.MediaObjectID, err)
				}
				for _, companion := range item.Companions {
					if err := queries.InsertMoveItemCompanion(ctx, librarydb.InsertMoveItemCompanionParams{
						MoveJobID: jobID, MediaObjectID: item.MediaObjectID,
						SourceRelPath: companion.SourceRelPath, DestRelPath: companion.DestRelPath,
					}); err != nil {
						return fmt.Errorf("insert companion %q of media object %d: %w", companion.SourceRelPath, item.MediaObjectID, err)
					}
				}
			}
			return nil
		})
		if err != nil {
			return fmt.Errorf("library: add items to move job %d: %w", jobID, err)
		}
	}
	return nil
}

// moveItemChunk is how many items one write adds, so a whole root's rename stays within the bulk-write budget.
const moveItemChunk = 200

// Companions answers the files that move with one item.
func (m MoveJobs) Companions(ctx context.Context, jobID, mediaObjectID int64) ([]MoveCompanion, error) {
	rows, err := librarydb.New(m.store.Read()).ListMoveItemCompanions(ctx, librarydb.ListMoveItemCompanionsParams{
		MoveJobID: jobID, MediaObjectID: mediaObjectID,
	})
	if err != nil {
		return nil, fmt.Errorf("library: companions of item %d in move job %d: %w", mediaObjectID, jobID, err)
	}
	companions := make([]MoveCompanion, len(rows))
	for index, row := range rows {
		companions[index] = MoveCompanion{SourceRelPath: row.SourceRelPath, DestRelPath: row.DestRelPath}
	}
	return companions, nil
}

// SetItemDestination records the name an item's file and its companions take instead of the planned one.
func (m MoveJobs) SetItemDestination(ctx context.Context, jobID, mediaObjectID int64, relPath string, companions []MoveCompanion) error {
	err := m.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if err := queries.SetMoveItemDestination(ctx, librarydb.SetMoveItemDestinationParams{DestRelPath: relPath, MoveJobID: jobID, MediaObjectID: mediaObjectID}); err != nil {
			return err
		}
		for _, companion := range companions {
			if err := queries.SetMoveItemCompanionDestination(ctx, librarydb.SetMoveItemCompanionDestinationParams{
				DestRelPath: companion.DestRelPath, MoveJobID: jobID, MediaObjectID: mediaObjectID, SourceRelPath: companion.SourceRelPath,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("library: destination of move item %d/%d: %w", jobID, mediaObjectID, err)
	}
	return nil
}

// SetRunning transitions a job from PLANNED to RUNNING -- once, at the start
// of the first Apply attempt; a resumed Apply on an already-RUNNING job
// leaves this alone.
func (m MoveJobs) SetRunning(ctx context.Context, jobID int64) error {
	err := m.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).SetMoveJobRunning(ctx, jobID)
	})
	if err != nil {
		return fmt.Errorf("library: set move job %d running: %w", jobID, err)
	}
	return nil
}

// NextPendingItem answers the next item for Apply, ordered by media_object_id so a resume is deterministic; sql.ErrNoRows means every item is DONE or FAILED.
func (m MoveJobs) NextPendingItem(ctx context.Context, jobID int64) (Item, error) {
	row, err := librarydb.New(m.store.Read()).NextPendingMoveItem(ctx, jobID)
	if err != nil {
		return Item{}, err
	}
	return itemFromRow(row), nil
}

// SetItemState records one item's progress; an item done for the first time adds to the job's totals, which Finish counts afresh.
func (m MoveJobs) SetItemState(ctx context.Context, jobID, mediaObjectID int64, state, errMsg string) error {
	err := m.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if state == MoveItemDone {
			if err := queries.CountMoveItemDone(ctx, librarydb.CountMoveItemDoneParams{MoveJobID: jobID, MediaObjectID: mediaObjectID}); err != nil {
				return err
			}
		}
		return queries.SetMoveItemState(ctx, librarydb.SetMoveItemStateParams{
			MoveJobID: jobID, MediaObjectID: mediaObjectID, State: state, Error: nullString(errMsg),
		})
	})
	if err != nil {
		return fmt.Errorf("library: set move item %d/%d state: %w", jobID, mediaObjectID, err)
	}
	return nil
}

// Pause stops a PLANNED or RUNNING job after the file in hand; changed is false when the job was in no such state.
func (m MoveJobs) Pause(ctx context.Context, jobID int64) (changed bool, err error) {
	return m.transition(ctx, "pause", jobID, func(queries *librarydb.Queries) (int64, error) { return queries.PauseMoveJob(ctx, jobID) })
}

// Resume returns a PAUSED job to RUNNING; the caller enqueues the work.
func (m MoveJobs) Resume(ctx context.Context, jobID int64) (changed bool, err error) {
	return m.transition(ctx, "resume", jobID, func(queries *librarydb.Queries) (int64, error) { return queries.ResumeMoveJob(ctx, jobID) })
}

// Cancel ends a job that has not finished; files already moved stay where they landed.
func (m MoveJobs) Cancel(ctx context.Context, jobID, at int64) (changed bool, err error) {
	return m.transition(ctx, "cancel", jobID, func(queries *librarydb.Queries) (int64, error) {
		return queries.CancelMoveJob(ctx, librarydb.CancelMoveJobParams{ID: jobID, FinishedAt: nullInt64(&at)})
	})
}

func (m MoveJobs) transition(ctx context.Context, verb string, jobID int64, apply func(*librarydb.Queries) (int64, error)) (bool, error) {
	var rows int64
	err := m.store.Write(ctx, store.PrioBulk, func(_ context.Context, tx *sql.Tx) error {
		var err error
		rows, err = apply(librarydb.New(tx))
		return err
	})
	if err != nil {
		return false, fmt.Errorf("library: %s move job %d: %w", verb, jobID, err)
	}
	return rows > 0, nil
}

// DeleteOldFinished removes up to limit move jobs that finished or were cancelled before finishedBefore, and answers how many went.
func (m MoveJobs) DeleteOldFinished(ctx context.Context, finishedBefore, limit int64) (int64, error) {
	var deleted int64
	err := m.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		var err error
		deleted, err = librarydb.New(tx).DeleteOldMoveJobs(ctx, librarydb.DeleteOldMoveJobsParams{FinishedBefore: sql.NullInt64{Int64: finishedBefore, Valid: true}, RowLimit: limit})
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("library: delete old move jobs: %w", err)
	}
	return deleted, nil
}

// Finish transitions a job to a terminal state (MoveJobDone/MoveJobFailed)
// and records when and why.
func (m MoveJobs) Finish(ctx context.Context, jobID int64, state string, finishedAt int64, errMsg string) error {
	err := m.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if err := queries.RecomputeMoveJobProgress(ctx, jobID); err != nil {
			return err
		}
		return queries.FinishMoveJob(ctx, librarydb.FinishMoveJobParams{
			ID: jobID, State: state, FinishedAt: nullInt64(&finishedAt), Error: nullString(errMsg),
		})
	})
	if err != nil {
		return fmt.Errorf("library: finish move job %d: %w", jobID, err)
	}
	return nil
}

// SetLibraryChange remembers the library change a job's files follow, as JSON the caller reads back to undo it.
func (m MoveJobs) SetLibraryChange(ctx context.Context, jobID int64, changeJSON string) error {
	err := m.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).SetMoveJobLibraryChange(ctx, librarydb.SetMoveJobLibraryChangeParams{MoveJobID: jobID, ChangeJson: changeJSON})
	})
	if err != nil {
		return fmt.Errorf("library: record library change of move job %d: %w", jobID, err)
	}
	return nil
}

// LibraryChange is what SetLibraryChange stored; "" when the job changed no library.
func (m MoveJobs) LibraryChange(ctx context.Context, jobID int64) (string, error) {
	changeJSON, err := librarydb.New(m.store.Read()).GetMoveJobLibraryChange(ctx, jobID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("library: library change of move job %d: %w", jobID, err)
	}
	return changeJSON, nil
}

// LibraryChanges is every stored library change, by job.
func (m MoveJobs) LibraryChanges(ctx context.Context) (map[int64]string, error) {
	rows, err := librarydb.New(m.store.Read()).ListMoveJobLibraryChanges(ctx)
	if err != nil {
		return nil, fmt.Errorf("library: library changes of move jobs: %w", err)
	}
	changes := make(map[int64]string, len(rows))
	for _, row := range rows {
		changes[row.MoveJobID] = row.ChangeJson
	}
	return changes, nil
}

// ForgetLibraryChange drops the record once the change is settled.
func (m MoveJobs) ForgetLibraryChange(ctx context.Context, jobID int64) error {
	return m.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).DeleteMoveJobLibraryChange(ctx, jobID)
	})
}

// Get answers one job by id.
func (m MoveJobs) Get(ctx context.Context, id int64) (Job, error) {
	row, err := librarydb.New(m.store.Read()).GetMoveJob(ctx, id)
	if err != nil {
		return Job{}, fmt.Errorf("library: get move job %d: %w", id, err)
	}
	return Job{
		ID: row.ID, Reason: row.Reason, SourceRootID: int64Ptr(row.SourceRootID), State: row.State,
		FilesTotal: row.FilesTotal, FilesDone: row.FilesDone, BytesTotal: row.BytesTotal, BytesDone: row.BytesDone,
		CreatedAt: row.CreatedAt, FinishedAt: int64Ptr(row.FinishedAt), Error: row.Error.String, CategoryID: int64Ptr(row.CategoryID),
	}, nil
}

// Plan is the plan the job was accepted with, "" once the job finished; only the job that applies it reads it.
func (m MoveJobs) Plan(ctx context.Context, id int64) (string, error) {
	plan, err := librarydb.New(m.store.Read()).GetMoveJobPlan(ctx, id)
	if err != nil {
		return "", fmt.Errorf("library: get plan of move job %d: %w", id, err)
	}
	return plan, nil
}

// List returns every job, newest first, optionally filtered to one state --
// a plain list, not cursor-paginated: move job counts never approach
// library scale, the same reasoning ImportSessions.List's own comment gives.
func (m MoveJobs) List(ctx context.Context, filterState string) ([]Job, error) {
	rows, err := librarydb.New(m.store.Read()).ListMoveJobs(ctx, librarydb.ListMoveJobsParams{
		FilterByState: boolToInt(filterState != ""), State: filterState,
	})
	if err != nil {
		return nil, fmt.Errorf("library: list move jobs: %w", err)
	}
	jobs := make([]Job, len(rows))
	for i, row := range rows {
		jobs[i] = Job{
			ID: row.ID, Reason: row.Reason, SourceRootID: int64Ptr(row.SourceRootID), State: row.State,
			FilesTotal: row.FilesTotal, FilesDone: row.FilesDone, BytesTotal: row.BytesTotal, BytesDone: row.BytesDone,
			CreatedAt: row.CreatedAt, FinishedAt: int64Ptr(row.FinishedAt), Error: row.Error.String, CategoryID: int64Ptr(row.CategoryID),
		}
	}
	return jobs, nil
}

// ListItems returns every item one job holds, in media_object_id order.
func (m MoveJobs) ListItems(ctx context.Context, jobID int64) ([]Item, error) {
	rows, err := librarydb.New(m.store.Read()).ListMoveItems(ctx, jobID)
	if err != nil {
		return nil, fmt.Errorf("library: list items for move job %d: %w", jobID, err)
	}
	items := make([]Item, len(rows))
	for i, row := range rows {
		items[i] = itemFromRow(row)
	}
	return items, nil
}

func itemFromRow(row librarydb.MoveItem) Item {
	return Item{
		MoveJobID: row.MoveJobID, MediaObjectID: row.MediaObjectID, AffinityKey: row.AffinityKey,
		DestRootID: row.DestRootID, DestRelPath: row.DestRelPath, Bytes: row.Bytes,
		State: row.State, Error: row.Error.String, KeepSource: row.KeepSource == 1,
		SourceRootID: row.SourceRootID, SourceRelPath: row.SourceRelPath,
	}
}
