package transcoder

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"path"
	"strings"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
)

// The refusals of a restore, each a problem the person can read.
var (
	ErrOriginalGone    = errors.New("transcoder: the original is no longer kept")
	ErrNotRestorable   = errors.New("transcoder: only a converted file can be restored")
	ErrOriginalBlocked = errors.New("transcoder: something else sits where the original was")
	ErrRootUnavailable = errors.New("transcoder: the library's folder is not reachable")
)

// Restore puts a converted file's original back: the converted file goes to the bin, the original comes out of it, the library
// takes the original's bytes, and the file rests as not needed until a person retries it.
func (s *Service) Restore(ctx context.Context, mediaObjectID int64) error {
	item, found, err := s.Items.Get(ctx, mediaObjectID)
	if err != nil {
		return err
	}
	if !found {
		return library.ErrNoTranscodeItem
	}
	if item.State != library.TranscodeDone {
		return ErrNotRestorable
	}
	if item.OriginalRecycleID == 0 {
		return s.restoreCopy(ctx, item)
	}
	entry, err := s.keptOriginal(ctx, item)
	if err != nil {
		return err
	}
	root, resultRel, err := s.locate(ctx, mediaObjectID)
	if err != nil {
		return err
	}
	resultAbs := path.Join(root.Path, resultRel)
	if entry.OriginalPath != resultAbs {
		_, taken := s.FS.Lstat(entry.OriginalPath)
		if taken != nil && !errors.Is(taken, fs.ErrNotExist) {
			return describe("look for the original's place", taken)
		}
		if taken == nil {
			return ErrOriginalBlocked
		}
	}
	if err := s.Items.SetJournal(ctx, mediaObjectID, stageRestoring, "", entry.ID); err != nil {
		return err
	}
	return s.undoConversion(ctx, item, root, resultRel, entry)
}

// keptOriginal is the bin entry that still holds the item's original with its bytes.
func (s *Service) keptOriginal(ctx context.Context, item library.TranscodeItem) (library.Entry, error) {
	entry, err := s.Bin.Get(ctx, item.OriginalRecycleID)
	if err != nil || entry.RestoredAt != nil {
		return library.Entry{}, ErrOriginalGone
	}
	if _, err := s.FS.Lstat(entry.RecycledPath); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return library.Entry{}, ErrOriginalGone
		}
		return library.Entry{}, err
	}
	return entry, nil
}

// locate is the root and relative path the library holds the file at now.
func (s *Service) locate(ctx context.Context, mediaObjectID int64) (settings.RootFolder, string, error) {
	paths, err := s.Items.Paths(ctx, mediaObjectID)
	if err != nil {
		return settings.RootFolder{}, "", err
	}
	if len(paths) != 1 || paths[0].Missing {
		return settings.RootFolder{}, "", ErrRootUnavailable
	}
	root, known := s.Settings.RootFolder(paths[0].RootFolderID)
	if !known || !root.Online || !root.Writable || root.ReadOnly {
		return settings.RootFolder{}, "", ErrRootUnavailable
	}
	return root, paths[0].RelPath, nil
}

// undoConversion carries a restore from wherever it stopped to its end: it is safe to run again after any step.
func (s *Service) undoConversion(ctx context.Context, item library.TranscodeItem, root settings.RootFolder, resultRel string, entry library.Entry) error {
	ctx = context.WithoutCancel(ctx)
	id := item.MediaObjectID
	resultAbs := path.Join(root.Path, resultRel)
	if entry.RestoredAt == nil {
		if _, err := s.FS.Lstat(resultAbs); err == nil {
			rootID := root.ID
			if _, err := s.Bin.Put(ctx, library.PutRequest{
				RootPath: root.Path, OriginalPath: resultAbs, RootFolderID: &rootID, MediaObjectID: &id, Reason: library.ReasonTranscodeReverted,
				Retain: s.Settings.Retention(item.CategoryID),
			}); err != nil {
				_ = s.Items.SetJournal(ctx, id, "", "", item.OriginalRecycleID)
				return describe("recycle the converted file", err)
			}
		}
		if _, err := s.Bin.Restore(ctx, entry.ID); err != nil {
			return describe("bring the original back", err)
		}
	}
	info, err := s.FS.Stat(entry.OriginalPath)
	if err != nil {
		return describe("read the restored original", err)
	}
	quick, err := library.QuickHash(s.FS, entry.OriginalPath, info.Size)
	if err != nil {
		return describe("hash the restored original", err)
	}
	reasons, _ := json.Marshal([]Reason{{Code: ReasonRestoredByUser, Stream: -1}})
	err = s.Items.RestoreBytes(ctx, library.RestoredFile{
		MediaObjectID: id, RootFolderID: root.ID, ResultRelPath: resultRel, OriginalRel: strings.TrimPrefix(entry.OriginalPath, root.Path+"/"),
		SizeBytes: info.Size, QuickHash: quick, ReasonsJSON: string(reasons),
	})
	if err != nil {
		return err
	}
	if s.Reporter != nil {
		s.Reporter.Reverted(ctx, Converted{
			MediaObjectID: id, CategoryID: item.CategoryID, Kind: item.Kind, Engine: item.Engine, Path: resultRel, OriginalBytes: item.OriginalSizeBytes,
			ResultBytes: item.ResultSizeBytes, EncodeSeconds: item.EncodeSeconds, At: s.Clock.Now(),
		})
	}
	return nil
}

// restoreCopy undoes a conversion that was written beside a read-only original: the original, which was never touched,
// is the item's file again, and the converted copy goes to the recycle bin by the same path every removal takes.
func (s *Service) restoreCopy(ctx context.Context, item library.TranscodeItem) error {
	ctx = context.WithoutCancel(ctx)
	id := item.MediaObjectID
	copyRoot, copyRel, found, err := s.Items.ConvertedCopyPath(ctx, id)
	if err != nil {
		return err
	}
	if !found {
		return ErrOriginalGone
	}
	paths, err := s.Items.Paths(ctx, id)
	if err != nil {
		return err
	}
	if len(paths) != 1 || paths[0].Missing {
		return ErrOriginalGone
	}
	originalRoot, known := s.Settings.RootFolder(paths[0].RootFolderID)
	if !known || !originalRoot.Online {
		return ErrRootUnavailable
	}
	if _, err := s.FS.Lstat(path.Join(originalRoot.Path, paths[0].RelPath)); err != nil {
		return ErrOriginalGone
	}
	root, known := s.Settings.RootFolder(copyRoot)
	if !known || !root.Online || !root.Writable || root.ReadOnly {
		return ErrRootUnavailable
	}
	copyAbs := path.Join(root.Path, copyRel)
	_, statErr := s.FS.Lstat(copyAbs)
	if statErr != nil && !errors.Is(statErr, fs.ErrNotExist) {
		// Only a confirmed absence skips recycling; anything else keeps the copy and its record for a retry.
		return describe("look for the converted copy", statErr)
	}
	if statErr == nil {
		rootID := root.ID
		if _, err := s.Bin.Put(ctx, library.PutRequest{
			RootPath: root.Path, OriginalPath: copyAbs, RootFolderID: &rootID, Reason: library.ReasonTranscodeReverted,
			Retain: s.Settings.Retention(item.CategoryID),
		}); err != nil {
			return describe("recycle the converted copy", err)
		}
	}
	reasons, _ := json.Marshal([]Reason{{Code: ReasonRestoredByUser, Stream: -1}})
	if err := s.Items.RestoreFromCopy(ctx, id, string(reasons)); err != nil {
		return err
	}
	if s.Reporter != nil {
		s.Reporter.Reverted(ctx, Converted{
			MediaObjectID: id, CategoryID: item.CategoryID, Kind: item.Kind, Engine: item.Engine, Path: copyRel, OriginalBytes: item.OriginalSizeBytes,
			ResultBytes: item.ResultSizeBytes, EncodeSeconds: item.EncodeSeconds, At: s.Clock.Now(),
		})
	}
	return nil
}
