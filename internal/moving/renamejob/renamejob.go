// Package renamejob plans and starts the rename of a root's files once a media type has said what each should be
// called: one planner and one move job for every type (ADR-51), the type supplying only the proposed names.
package renamejob

import (
	"context"
	"fmt"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/moving/moverjob"
	"github.com/makearr/Solarr/internal/moving/naming"
	"github.com/makearr/Solarr/internal/moving/placement"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// Target is one file and the path its library's naming gives it.
type Target struct {
	MediaObjectID   int64
	WorkID          int64
	SizeBytes       int64
	CurrentRelPath  string
	ProposedRelPath string
	// Warnings are naming.RenderPath's non-fatal notices about the proposed path.
	Warnings []naming.Warning
	// Companions move with the file: what is beside it and, when its whole folder moves, the folder's own files.
	Companions []mover.Companion
}

// Roots resolves one root folder's own policy and filesystem facts.
type Roots interface {
	RootFolder(id int64) (settings.RootFolder, bool)
}

// MoveJobs is the library-side persistence a started rename needs; satisfied by library.MoveJobs.
type MoveJobs interface {
	Create(ctx context.Context, params library.NewMoveJob) (int64, error)
	AddItems(ctx context.Context, jobID int64, items []library.NewMoveItem) error
}

// Config is what Start needs; Clock is optional and defaults to the real clock.
type Config struct {
	Roots    Roots
	MoveJobs MoveJobs
	Queue    *jobs.Queue
	Clock    clock.Clock
	// LibraryRoots are the candidate roots of a library, for copying a file off a read-only root; nil leaves such files refused.
	LibraryRoots func(categoryID int64) []placement.RootCandidate
}

// Start plans the targets on one root (one affinity group per work, under mover.Plan's guards); when previewing or the plan refuses or is empty nothing is persisted and the job id is 0, else the move job is persisted and applied; warnings are keyed by media object id and a non-zero categoryScope limits it to one library.
func Start(
	ctx context.Context, cfg Config, rootFolderID, categoryScope int64, targets []Target, preview bool,
) (mover.MovePlan, int64, map[int64][]string, error) {
	if len(targets) == 0 {
		return mover.MovePlan{}, 0, nil, nil
	}
	warnings := make(map[int64][]string, len(targets))
	for _, target := range targets {
		if len(target.Warnings) == 0 {
			continue
		}
		messages := make([]string, len(target.Warnings))
		for i, warning := range target.Warnings {
			messages[i] = warning.Message
		}
		warnings[target.MediaObjectID] = messages
	}

	root, ok := cfg.Roots.RootFolder(rootFolderID)
	if !ok {
		return mover.MovePlan{}, 0, nil, fmt.Errorf("renamejob: root folder %d not found", rootFolderID)
	}
	files := make([]mover.FileToMove, len(targets))
	for i, target := range targets {
		files[i] = mover.FileToMove{
			MediaObjectID: target.MediaObjectID, SourceRootFolderID: rootFolderID,
			SourceRelPath: target.CurrentRelPath, SizeBytes: target.SizeBytes,
			AffinityKey:      fmt.Sprintf("work:%d", target.WorkID),
			DestRootFolderID: rootFolderID, DestRelPath: target.ProposedRelPath, Companions: target.Companions,
		}
	}
	candidate := rootCandidate(rootFolderID, root)
	if copyTo, ok := copyDestination(cfg, root, categoryScope, files); ok {
		return planCopy(ctx, cfg, rootFolderID, categoryScope, files, candidate, copyTo, warnings, preview)
	}
	request := mover.Request{
		Reason: mover.ReasonRename, Files: files,
		Roots:             map[int64]placement.RootCandidate{rootFolderID: candidate},
		SourceReadOnly:    map[int64]bool{rootFolderID: root.ReadOnly},
		SourceAllowRename: map[int64]bool{rootFolderID: root.AllowRename},
	}
	plan, err := mover.Plan(request)
	if err != nil {
		return mover.MovePlan{}, 0, nil, fmt.Errorf("renamejob: plan rename for root %d: %w", rootFolderID, err)
	}
	if preview && len(plan.Refused) > 0 {
		// A preview names the files even on a root it may not change (user, 2026-10-23); the refusals stay beside them.
		plan.Moves, err = previewNames(request, candidate)
		if err != nil {
			return mover.MovePlan{}, 0, nil, fmt.Errorf("renamejob: preview names for root %d: %w", rootFolderID, err)
		}
	}
	if preview || len(plan.Moves) == 0 {
		return plan, 0, warnings, nil
	}

	var onlyCategoryID *int64
	if categoryScope != 0 {
		onlyCategoryID = &categoryScope
	}
	jobID, err := commit(ctx, cfg, plan, onlyCategoryID, false, "")
	if err != nil {
		return mover.MovePlan{}, 0, nil, fmt.Errorf("renamejob: root %d: %w", rootFolderID, err)
	}
	return plan, jobID, warnings, nil
}

// commit persists an accepted plan as a move job of its reason and enqueues it; keepSource copies instead of moving, and
// change is the library change its files follow ("" for none), stored before the job can run.
func commit(ctx context.Context, cfg Config, plan mover.MovePlan, categoryID *int64, keepSource bool, change string) (int64, error) {
	items := make([]library.NewMoveItem, len(plan.Moves))
	var bytesTotal int64
	for i, move := range plan.Moves {
		items[i] = library.NewMoveItem{
			MediaObjectID: move.MediaObjectID, AffinityKey: move.AffinityKey, KeepSource: keepSource,
			DestRootID: move.DestRootFolderID, DestRelPath: move.DestRelPath, Bytes: move.SizeBytes,
			SourceRootID: move.SourceRootFolderID, SourceRelPath: move.SourceRelPath,
		}
		for _, companion := range move.Companions {
			items[i].Companions = append(items[i].Companions, library.MoveCompanion(companion))
		}
		bytesTotal += move.SizeBytes
	}
	now := cfg.Clock
	if now == nil {
		now = clock.NewSystem()
	}
	jobID, err := cfg.MoveJobs.Create(ctx, library.NewMoveJob{
		Reason: string(plan.Reason), FilesTotal: int64(len(items)), BytesTotal: bytesTotal,
		CreatedAt: now.Now().Unix(), CategoryID: categoryID, LibraryChange: change,
	})
	if err != nil {
		return 0, fmt.Errorf("create the move job: %w", err)
	}
	if err := cfg.MoveJobs.AddItems(ctx, jobID, items); err != nil {
		return 0, fmt.Errorf("add items to move job %d: %w", jobID, err)
	}
	if _, err := moverjob.Enqueue(ctx, cfg.Queue, jobID); err != nil {
		return 0, fmt.Errorf("enqueue move job %d: %w", jobID, err)
	}
	return jobID, nil
}

// previewNames plans the request as if the root were online, writable and allowed to rename, for names alone.
func previewNames(request mover.Request, candidate placement.RootCandidate) ([]mover.PlannedMove, error) {
	candidate.Online, candidate.Writable, candidate.ReadOnly = true, true, false
	request.Roots = map[int64]placement.RootCandidate{candidate.RootFolderID: candidate}
	request.SourceReadOnly = nil
	names, err := mover.Plan(request)
	return names.Moves, err
}

func rootCandidate(rootFolderID int64, root settings.RootFolder) placement.RootCandidate {
	candidate := placement.CandidateOf(root, false)
	candidate.RootFolderID = rootFolderID
	return candidate
}

// copyDestination is the writable root a hand-started rename copies its files to when they sit on a read-only root
// that may not be renamed in place; the library's own writable root, the same one new files go to.
func copyDestination(cfg Config, root settings.RootFolder, categoryScope int64, files []mover.FileToMove) (placement.RootCandidate, bool) {
	if !root.ReadOnly || root.AllowRename || cfg.LibraryRoots == nil || categoryScope == 0 {
		return placement.RootCandidate{}, false
	}
	var total int64
	for _, file := range files {
		total += file.SizeBytes
	}
	return placement.WritableDestination(cfg.LibraryRoots(categoryScope), total, root.ID)
}

// planCopy plans the rename as a copy to the writable root under the new names: the read-only original stays where it
// is. The plan's moves carry each file's size, so a preview shows what the copy will take before anything starts.
func planCopy(
	ctx context.Context, cfg Config, rootFolderID, categoryScope int64, files []mover.FileToMove,
	source, destination placement.RootCandidate, warnings map[int64][]string, preview bool,
) (mover.MovePlan, int64, map[int64][]string, error) {
	for index := range files {
		files[index].DestRootFolderID = destination.RootFolderID
	}
	plan, err := mover.Plan(mover.Request{
		Reason: mover.ReasonRename, Files: files,
		Roots: map[int64]placement.RootCandidate{rootFolderID: source, destination.RootFolderID: destination},
	})
	if err != nil {
		return mover.MovePlan{}, 0, nil, fmt.Errorf("renamejob: plan the copy of root %d: %w", rootFolderID, err)
	}
	if preview || len(plan.Moves) == 0 {
		return plan, 0, warnings, nil
	}
	jobID, err := commit(ctx, cfg, plan, &categoryScope, true, "")
	if err != nil {
		return mover.MovePlan{}, 0, nil, fmt.Errorf("renamejob: copy root %d: %w", rootFolderID, err)
	}
	return plan, jobID, warnings, nil
}
