package transcoder

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"path"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// Reconcile settles every conversion a restart left half done: a replace is finished or undone so the library holds
// exactly one of the original and the result, a running item goes back to waiting, and work files nobody names are removed.
func (s *Service) Reconcile(ctx context.Context) error {
	s.journalMu.Lock()
	defer s.journalMu.Unlock()
	journalled, err := s.Items.Journalled(ctx)
	if err != nil {
		return err
	}
	keep := map[int64]bool{}
	for _, item := range journalled {
		if s.isActive(item.MediaObjectID) || !s.trySettle(ctx, item) {
			keep[item.MediaObjectID] = true
		}
	}
	running, err := s.Items.Running(ctx)
	if err != nil {
		return err
	}
	for _, item := range running {
		id := item.MediaObjectID
		if keep[id] {
			continue
		}
		kept, err := s.settleRunning(ctx, id)
		if err != nil {
			return err
		}
		keep[id] = kept
	}
	s.cleanWorkFolders(keep)
	s.mu.Lock()
	s.reconciled = true
	s.mu.Unlock()
	return nil
}

// settleRunning sends a running item without a job back to waiting; one a person started stays running with its job queued again,
// because the dispatcher may never pick it. It says whether the item is still running.
func (s *Service) settleRunning(ctx context.Context, id int64) (bool, error) {
	item, found, err := s.Items.Get(ctx, id)
	if err != nil {
		return false, err
	}
	if !found || item.State != library.TranscodeRunning {
		return false, nil
	}
	if s.isActive(id) {
		return true, nil
	}
	var override Override
	if item.OverrideJSON != "" && json.Unmarshal([]byte(item.OverrideJSON), &override) == nil && override.Force {
		_, err := EnqueueFile(ctx, s.Queue, id, item.CategoryID, jobs.PriorityInteractive)
		return true, err
	}
	return false, s.interrupted(ctx, item)
}

// trySettle settles one journal and remembers the item for the next dispatch when that did not work; the caller holds journalMu.
func (s *Service) trySettle(ctx context.Context, item library.TranscodeItem) bool {
	settled, err := s.settleJournal(context.WithoutCancel(ctx), item)
	if err != nil {
		s.Logger.Warn("transcode: a half-done replace could not be settled and is tried again", "id", item.MediaObjectID, "stage", item.ReplaceStage, "error", err)
		settled = false
	}
	s.setUnsettled(item.MediaObjectID, !settled)
	return settled
}

func (s *Service) isActive(id int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active[id]
}

func (s *Service) setActive(id int64, active bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	mark(&s.active, id, active)
}

func (s *Service) setUnsettled(id int64, unsettled bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	mark(&s.unsettled, id, unsettled)
}

func mark(set *map[int64]bool, id int64, in bool) {
	if !in {
		delete(*set, id)
		return
	}
	if *set == nil {
		*set = map[int64]bool{}
	}
	(*set)[id] = true
}

// isThere says a path exists; only a confirmed absence answers false, any other failed look is an error.
func (s *Service) isThere(absolute string) (bool, error) {
	_, err := s.FS.Lstat(absolute)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// settleJournal finishes or undoes the replace one item was in the middle of; false when its root is not reachable, so the work file must stay.
func (s *Service) settleJournal(ctx context.Context, item library.TranscodeItem) (bool, error) {
	id := item.MediaObjectID
	if item.ReplaceStage == stageRestoring {
		return s.settleRestore(ctx, item)
	}
	if item.State != library.TranscodeRunning {
		return true, s.Items.SetJournal(ctx, id, "", "", item.OriginalRecycleID)
	}
	paths, err := s.Items.Paths(ctx, id)
	if err != nil || len(paths) == 0 {
		return false, err
	}
	root, known := s.Settings.RootFolder(paths[0].RootFolderID)
	if !known || !root.Online {
		return false, nil
	}
	oldAbs := path.Join(root.Path, paths[0].RelPath)
	stage := item.ReplaceStage
	if stage == stageRecycling {
		originalThere, err := s.isThere(oldAbs)
		if err != nil {
			return false, err
		}
		if originalThere {
			if err := s.Items.SetJournal(ctx, id, "", "", 0); err != nil {
				return false, err
			}
			return true, s.release(ctx, id)
		}
		found, taken, err := s.Bin.Find(ctx, oldAbs)
		if err != nil {
			return false, err
		}
		if !taken {
			if err := s.Items.SetJournal(ctx, id, "", "", 0); err != nil {
				return false, err
			}
			return true, s.blocked(ctx, id, FailureSourceMissing)
		}
		item.OriginalRecycleID, stage = found.ID, stagePlacing
	}
	finalRel := withExtension(paths[0].RelPath, strings.TrimPrefix(path.Ext(item.WorkPath), "."))
	outputThere, err := s.isThere(item.WorkPath)
	if err != nil {
		return false, err
	}
	finalThere, err := s.isThere(path.Join(root.Path, finalRel))
	if err != nil {
		return false, err
	}
	if outputThere || finalThere {
		return true, s.finishPlacing(ctx, item, root.Path, root.ID, paths[0].RelPath, finalRel)
	}
	return true, s.undoReplace(ctx, item)
}

// finishPlacing continues a replace at step 4 or 5 from what the journal and the bin remember.
func (s *Service) finishPlacing(ctx context.Context, item library.TranscodeItem, rootPath string, rootID int64, oldRel, finalRel string) error {
	entry, err := s.Bin.Get(ctx, item.OriginalRecycleID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	// The original's mode and owner are carried over when it is still in the bin; one already purged stops nothing.
	var original *fsx.FileInfo
	if info, err := s.FS.Stat(entry.RecycledPath); err == nil {
		original = &info
	}
	return s.place(ctx, placement{
		itemID: item.MediaObjectID, rootFolderID: rootID, rootPath: rootPath, oldRel: oldRel, newRel: finalRel, output: item.WorkPath, entryID: entry.ID,
		original: original, result: library.TranscodeResult{
			OriginalRecycleID: entry.ID, OriginalSizeBytes: entry.SizeBytes, FinishedAt: s.Clock.Now().Unix(),
		},
	})
}

// undoReplace brings the original back from the bin when the result is gone, and sends the item back to waiting.
func (s *Service) undoReplace(ctx context.Context, item library.TranscodeItem) error {
	if item.OriginalRecycleID != 0 {
		_, err := s.Bin.Restore(ctx, item.OriginalRecycleID)
		if errors.Is(err, sql.ErrNoRows) {
			if err := s.Items.SetJournal(ctx, item.MediaObjectID, "", "", 0); err != nil {
				return err
			}
			return s.blocked(ctx, item.MediaObjectID, FailureSourceMissing)
		}
		if err != nil && !errors.Is(err, library.ErrAlreadyRestored) {
			return describe("restore the original", err)
		}
	}
	if err := s.Items.SetJournal(ctx, item.MediaObjectID, "", "", 0); err != nil {
		return err
	}
	return s.interrupted(ctx, item)
}

// cleanWorkFolders removes the files in every root's work folder that belong to none of the items to keep.
func (s *Service) cleanWorkFolders(keep map[int64]bool) {
	seen := map[string]bool{}
	for _, one := range s.Settings.Roots() {
		if seen[one.Path] {
			continue
		}
		seen[one.Path] = true
		folder := path.Join(one.Path, library.RecycleBinDirectory, WorkDirectory)
		entries, err := s.FS.ReadDir(folder)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			// outputPath names a work file after its item: "<id>.<pass>.<extension>".
			owner, _, _ := strings.Cut(entry.Name, ".")
			id, _ := strconv.ParseInt(owner, 10, 64)
			if !entry.IsDir && !keep[id] {
				_ = s.FS.Remove(path.Join(folder, entry.Name))
			}
		}
	}
}

// settleRestore finishes a restore a restart interrupted, or clears its journal when nothing had happened yet: the converted file
// still at its path and the original still in the bin.
func (s *Service) settleRestore(ctx context.Context, journalled library.TranscodeItem) (bool, error) {
	id := journalled.MediaObjectID
	item, found, err := s.Items.Get(ctx, id)
	if err != nil {
		return false, err
	}
	if !found || item.State != library.TranscodeDone || item.OriginalRecycleID == 0 {
		return true, s.Items.SetJournal(ctx, id, "", "", item.OriginalRecycleID)
	}
	root, resultRel, err := s.locate(ctx, id)
	if errors.Is(err, ErrRootUnavailable) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	entry, err := s.Bin.Get(ctx, item.OriginalRecycleID)
	if errors.Is(err, sql.ErrNoRows) {
		return true, s.Items.SetJournal(ctx, id, "", "", 0)
	}
	if err != nil {
		// A failed read says nothing about the entry: keep the journal and the original's id for the next pass.
		return false, err
	}
	resultThere, err := s.isThere(path.Join(root.Path, resultRel))
	if err != nil {
		return false, err
	}
	if resultThere && entry.RestoredAt == nil {
		return true, s.Items.SetJournal(ctx, id, "", "", item.OriginalRecycleID)
	}
	return true, s.undoConversion(ctx, item, root, resultRel, entry)
}
