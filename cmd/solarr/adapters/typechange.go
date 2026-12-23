package adapters

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/moving/renamejob"
)

// How a work changes type and comes back: documentation/reference/library-suggestions.md, "Into a library of another type".

// typeChange is what a type-changing move keeps on its job: the work as it was, and how far the change has come.
type typeChange struct {
	MediaType   string       `json:"media_type"`
	Title       string       `json:"title"`
	ExternalIDs []externalID `json:"external_ids"`
	// Settled is set once the moved files have left the work and the work its library.
	Settled bool `json:"settled,omitempty"`
	// MovedBackBy is the move job taking the files back.
	MovedBackBy int64 `json:"moved_back_by,omitempty"`
}

// externalID is one provider id the work had, for finding it again on the way back.
type externalID struct {
	Provider   string `json:"provider"`
	ExternalID string `json:"external_id"`
}

// TypeChangeJobs is the move-job persistence a type change reads and writes; satisfied by library.MoveJobs.
type TypeChangeJobs interface {
	Get(ctx context.Context, id int64) (library.Job, error)
	ListItems(ctx context.Context, jobID int64) ([]library.Item, error)
	Companions(ctx context.Context, jobID, mediaObjectID int64) ([]library.MoveCompanion, error)
	LibraryChange(ctx context.Context, jobID int64) (string, error)
	SetLibraryChange(ctx context.Context, jobID int64, changeJSON string) error
}

// TypeChangeWorks takes files off works and removes a work; satisfied by library.Identity.
type TypeChangeWorks interface {
	GiveUpFiles(ctx context.Context, workID int64, mediaObjectIDs []int64) error
	RemoveWork(ctx context.Context, workID int64, withFiles bool) (library.RemoveWorkResult, error)
	LetFilesGo(ctx context.Context, mediaObjectIDs []int64) ([]string, error)
}

// TypeChangeFiles reads where a file is and queues files for a person; satisfied by library.Physical and library.Unidentified.
type TypeChangeFiles interface {
	LiveLocation(ctx context.Context, mediaObjectID int64) (library.FileLocation, bool, error)
	Record(ctx context.Context, entries []library.QueueEntry) error
}

// adopts says whether a library of target's type takes a work of mediaType moved into it as its own.
func adopts(registry *media.Registry, target settings.Category, mediaType string) bool {
	if registry == nil || target.MediaType == mediaType {
		return false
	}
	into, found := registry.Module(media.Key(target.MediaType))
	if !found || !into.Descriptor().AdoptsVideoWorks {
		return false
	}
	from, found := registry.Module(media.Key(mediaType))
	return found && from.Descriptor().VideoFiles
}

// moveIntoType plans, and unless preview starts, a work's move into a library of another type that adopts it.
func (a LibraryMove) moveIntoType(
	ctx context.Context, snapshot *settings.Snapshot, request apiserver.LibraryMoveRequest, detail library.WorkDetail,
	target settings.Category, planned map[int64]int64,
) (apiserver.DrainPlanResult, string, error) {
	source, refusal := typeChangeSource(snapshot, detail, target, request)
	if refusal != "" {
		return apiserver.DrainPlanResult{}, refusal, nil
	}
	dest, found := a.destinationRoot(ctx, snapshot, target, detail, planned)
	if !found {
		return apiserver.DrainPlanResult{}, fmt.Sprintf("%s has no root folder that takes new files", target.Name), nil
	}
	change := libraryChange{WorkID: request.WorkID, FromCategoryID: source.ID, ToCategoryID: target.ID, TypeChange: &typeChange{
		MediaType: detail.Work.MediaType, Title: detail.Work.CanonicalTitle,
	}}
	for _, id := range detail.ExternalIDs {
		change.TypeChange.ExternalIDs = append(change.TypeChange.ExternalIDs, externalID{Provider: id.Provider, ExternalID: id.ExternalID})
	}
	encoded, err := json.Marshal(change)
	if err != nil {
		return apiserver.DrainPlanResult{}, "", err
	}
	plan, jobID, warnings, err := a.Engine.StartLibraryMove(ctx, keptPaths{}, renamejob.LibraryMove{
		WorkID: request.WorkID, Source: source, Target: target, SourceRoots: rootIDs(snapshot.RootFoldersForCategory(source.ID)),
		DestRoot: dest, Change: string(encoded),
	}, request.Preview)
	if err != nil {
		return apiserver.DrainPlanResult{}, "", err
	}
	if len(plan.Moves) == 0 && len(plan.Refused) == 0 {
		return apiserver.DrainPlanResult{}, fmt.Sprintf("it has no files in %s to move", source.Name), nil
	}
	result := movePlanResult(plan, jobID != 0, jobID)
	for i, move := range result.Moves {
		result.Moves[i].Warnings = warnings[move.MediaObjectID]
	}
	if jobID == 0 {
		return result, "", nil
	}
	if planned != nil {
		planned[dest] += result.BytesTotal
	}
	result.Accepted = true
	return result, "", nil
}

// typeChangeSource is the library a work changing type leaves, or why it cannot: it is moved whole, out of its one library.
func typeChangeSource(
	snapshot *settings.Snapshot, detail library.WorkDetail, target settings.Category, request apiserver.LibraryMoveRequest,
) (settings.Category, string) {
	if request.Copy {
		return settings.Category{}, "a work that changes type is moved, not copied"
	}
	if len(detail.CategoryIDs) > 1 {
		return settings.Category{}, "it is in more than one library; remove it from the others first"
	}
	if len(detail.CategoryIDs) == 0 || (request.FromCategoryID != 0 && request.FromCategoryID != detail.CategoryIDs[0]) {
		return settings.Category{}, "it is in no library to leave"
	}
	source, found := snapshot.Category(detail.CategoryIDs[0])
	if !found {
		return settings.Category{}, "it is in no library to leave"
	}
	if !target.AdmitsAge(detail.RatingAge) {
		return settings.Category{}, fmt.Sprintf("%s's maximum rating does not admit it", target.Name)
	}
	return source, ""
}

// keptPaths names each file as it is named now: the adopting type names it only once it has identified it.
type keptPaths struct{}

// NameFiles implements renamejob.Namer.
func (keptPaths) NameFiles(_ context.Context, _ settings.Category, _ int64, files []renamejob.File) ([]renamejob.Named, error) {
	named := make([]renamejob.Named, len(files))
	for i, file := range files {
		named[i] = renamejob.Named{MediaObjectID: file.MediaObjectID, RelPath: file.RelPath}
	}
	return named, nil
}

// SettleTypeChange finishes what a move job's files followed, once they have moved: a work leaving its type gives the
// moved files up and is removed, and the adopting library reads their folders; a move back files them as the work again.
func (a LibraryMove) SettleTypeChange(ctx context.Context, moveJobID int64) error {
	change, found, err := a.storedChange(ctx, moveJobID)
	if err != nil || !found {
		return err
	}
	switch {
	case change.TypeChange != nil && !change.TypeChange.Settled:
		return a.leaveType(ctx, moveJobID, change)
	case change.MoveBackOf != 0:
		return a.restoreType(ctx, moveJobID, change)
	}
	return nil
}

func (a LibraryMove) leaveType(ctx context.Context, moveJobID int64, change libraryChange) error {
	items, err := a.TypeChangeJobs.ListItems(ctx, moveJobID)
	if err != nil {
		return err
	}
	moved := movedItems(items)
	if err := a.TypeChangeWorks.GiveUpFiles(ctx, change.WorkID, mediaObjectIDsOf(moved)); err != nil {
		return err
	}
	// A file that did not move stays the work's, so the work stays too, where it was.
	if len(moved) == len(items) {
		if _, err := a.TypeChangeWorks.RemoveWork(ctx, change.WorkID, false); err != nil {
			return err
		}
	}
	directories := map[int64][]string{}
	for _, item := range moved {
		directories[item.DestRootID] = append(directories[item.DestRootID], path.Dir(item.DestRelPath))
	}
	for rootID, list := range directories {
		if err := a.Rescan(ctx, rootID, change.ToCategoryID, list); err != nil {
			return err
		}
	}
	change.TypeChange.Settled = true
	if err := a.storeChange(ctx, moveJobID, change); err != nil {
		return err
	}
	if a.OnMoved != nil {
		a.OnMoved(ctx)
	}
	return nil
}

// restoreType files the files a move back brought home as the work they were: off whatever the adopting type made of
// them, queued in the library they came from, then placed by its type as the work by the ids it had.
func (a LibraryMove) restoreType(ctx context.Context, moveJobID int64, change libraryChange) error {
	original, found, err := a.storedChange(ctx, change.MoveBackOf)
	if err != nil {
		return err
	}
	if !found || original.TypeChange == nil {
		return fmt.Errorf("move back %d: move job %d kept no type change", moveJobID, change.MoveBackOf)
	}
	items, err := a.TypeChangeJobs.ListItems(ctx, moveJobID)
	if err != nil {
		return err
	}
	moved := movedItems(items)
	if _, err := a.TypeChangeWorks.LetFilesGo(ctx, mediaObjectIDsOf(moved)); err != nil {
		return err
	}
	now := a.Clock.Now().Unix()
	entries := make([]library.QueueEntry, len(moved))
	for i, item := range moved {
		entries[i] = library.QueueEntry{MediaObjectID: item.MediaObjectID, RootFolderID: item.DestRootID, RelPath: item.DestRelPath, At: now}
	}
	if err := a.TypeChangeFiles.Record(ctx, entries); err != nil {
		return err
	}
	home, _ := a.Settings.Snapshot().Category(change.ToCategoryID)
	placer, ok := media.Capability[media.PlacingFiles](a.Registry, media.Key(home.MediaType))
	for _, item := range moved {
		workID, placed := int64(0), false
		if ok {
			workID, placed = placeByIDs(ctx, placer, home.ID, item.MediaObjectID, original.TypeChange.ExternalIDs)
		}
		if placed && a.KeepWork != nil {
			// Taken back by hand, it is where its owner wants it: the check does not suggest the move again.
			if err := a.KeepWork(ctx, workID, now); err != nil {
				return err
			}
		}
		if !placed {
			a.logger().Warn("a file moved back waits in Review: it could not be filed as the work it was",
				slog.Int64("move_job_id", moveJobID), slog.Int64("media_object_id", item.MediaObjectID))
		}
	}
	if a.OnMoved != nil {
		a.OnMoved(ctx)
	}
	return nil
}

// placeByIDs places one waiting file as the work the first of the ids that its type finds.
func placeByIDs(ctx context.Context, placer media.PlacingFiles, categoryID, mediaObjectID int64, ids []externalID) (int64, bool) {
	for _, id := range ids {
		if workID, placed, err := placer.PlaceFile(ctx, categoryID, mediaObjectID, media.Placement{Provider: id.Provider, ExternalID: id.ExternalID}, false); err == nil && placed > 0 {
			return workID, true
		}
	}
	return 0, false
}

// MoveBack implements apiserver.LibraryMover: a settled type change's files go back where they were, through the one
// move engine, as a job of the library they came from.
func (a LibraryMove) MoveBack(ctx context.Context, moveJobID int64) (string, error) {
	if _, err := a.TypeChangeJobs.Get(ctx, moveJobID); errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("%w: move job %d", settings.ErrNotFound, moveJobID)
	} else if err != nil {
		return "", err
	}
	change, found, err := a.storedChange(ctx, moveJobID)
	if err != nil {
		return "", err
	}
	if refusal := a.moveBackRefusal(ctx, change, found); refusal != "" {
		return refusal, nil
	}
	items, err := a.TypeChangeJobs.ListItems(ctx, moveJobID)
	if err != nil {
		return "", err
	}
	files, err := a.returnFiles(ctx, moveJobID, change.WorkID, movedItems(items))
	if err != nil {
		return "", err
	}
	if len(files) == 0 {
		return "none of its files is left to move back", nil
	}
	back, err := json.Marshal(libraryChange{FromCategoryID: change.ToCategoryID, ToCategoryID: change.FromCategoryID, MoveBackOf: moveJobID})
	if err != nil {
		return "", err
	}
	plan, jobID, err := a.Engine.StartFiles(ctx, files, change.FromCategoryID, string(back), false)
	if err != nil {
		return "", err
	}
	if len(plan.Refused) > 0 {
		return plan.Refused[0].Reason, nil
	}
	change.TypeChange.MovedBackBy = jobID
	return "", a.storeChange(ctx, moveJobID, change)
}

// moveBackRefusal is why a move job cannot be moved back, "" when it can.
func (a LibraryMove) moveBackRefusal(ctx context.Context, change libraryChange, found bool) string {
	switch {
	case !found || change.TypeChange == nil:
		return "it did not move a work into a library of another type"
	case !change.TypeChange.Settled:
		return "it has not finished"
	case change.TypeChange.MovedBackBy != 0 && !a.failedJob(ctx, change.TypeChange.MovedBackBy):
		return "it was moved back already"
	}
	if _, found := a.Settings.Snapshot().Category(change.FromCategoryID); !found {
		return "the library it came from is gone"
	}
	return ""
}

// failedJob says whether a move job ended having moved nothing, so what it was to do may be started again.
func (a LibraryMove) failedJob(ctx context.Context, moveJobID int64) bool {
	job, err := a.TypeChangeJobs.Get(ctx, moveJobID)
	return err == nil && job.State == library.MoveJobFailed
}

// returnFiles are the moved files going back where they were: from where each is now (a rename since leaves its
// companions behind) to the path it had; a file gone since (recycled, deleted) stays out.
func (a LibraryMove) returnFiles(ctx context.Context, moveJobID, workID int64, moved []library.Item) ([]mover.FileToMove, error) {
	var files []mover.FileToMove
	for _, item := range moved {
		current, found, err := a.TypeChangeFiles.LiveLocation(ctx, item.MediaObjectID)
		if err != nil {
			return nil, err
		}
		if !found || item.SourceRootID == 0 {
			continue
		}
		file := mover.FileToMove{
			MediaObjectID: item.MediaObjectID, SourceRootFolderID: current.RootFolderID, SourceRelPath: current.RelPath,
			SizeBytes: item.Bytes, AffinityKey: fmt.Sprintf("work:%d", workID),
			DestRootFolderID: item.SourceRootID, DestRelPath: item.SourceRelPath,
		}
		if current.RootFolderID == item.DestRootID && current.RelPath == item.DestRelPath {
			companions, err := a.TypeChangeJobs.Companions(ctx, moveJobID, item.MediaObjectID)
			if err != nil {
				return nil, err
			}
			for _, companion := range companions {
				file.Companions = append(file.Companions, mover.Companion{SourceRelPath: companion.DestRelPath, DestRelPath: companion.SourceRelPath})
			}
		}
		files = append(files, file)
	}
	return files, nil
}

// movedItems are the files of a job that reached their destination.
func movedItems(items []library.Item) []library.Item {
	var moved []library.Item
	for _, item := range items {
		if item.State == library.MoveItemDone {
			moved = append(moved, item)
		}
	}
	return moved
}

func mediaObjectIDsOf(items []library.Item) []int64 {
	ids := make([]int64, len(items))
	for i, item := range items {
		ids[i] = item.MediaObjectID
	}
	return ids
}

func (a LibraryMove) storedChange(ctx context.Context, moveJobID int64) (libraryChange, bool, error) {
	stored, err := a.TypeChangeJobs.LibraryChange(ctx, moveJobID)
	if err != nil || stored == "" {
		return libraryChange{}, false, err
	}
	var change libraryChange
	if err := json.Unmarshal([]byte(stored), &change); err != nil {
		return libraryChange{}, false, fmt.Errorf("library change of move job %d: %w", moveJobID, err)
	}
	return change, true, nil
}

func (a LibraryMove) storeChange(ctx context.Context, moveJobID int64, change libraryChange) error {
	encoded, err := json.Marshal(change)
	if err != nil {
		return err
	}
	return a.TypeChangeJobs.SetLibraryChange(ctx, moveJobID, string(encoded))
}

func (a LibraryMove) logger() *slog.Logger {
	if a.Logger == nil {
		return slog.Default()
	}
	return a.Logger
}

// typeChangeRow is what the move job list shows of a job's stored change: the type change it made, or the one it takes back.
func typeChangeRow(stored string, failed func(moveJobID int64) bool) (*apiserver.MoveJobTypeChange, int64) {
	var change libraryChange
	if stored == "" || json.Unmarshal([]byte(stored), &change) != nil {
		return nil, 0
	}
	if change.TypeChange == nil {
		return nil, change.MoveBackOf
	}
	movedBack := change.TypeChange.MovedBackBy
	return &apiserver.MoveJobTypeChange{
		Title: change.TypeChange.Title, FromCategoryID: change.FromCategoryID, ToCategoryID: change.ToCategoryID,
		Settled: change.TypeChange.Settled, MovedBackBy: movedBack,
		CanMoveBack: change.TypeChange.Settled && (movedBack == 0 || failed(movedBack)),
	}, 0
}
