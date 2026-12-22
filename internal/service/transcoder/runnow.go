package transcoder

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
)

// The refusals of RunNow.
var (
	ErrRunNoTarget       = errors.New("transcoder: the file's library has no conversion target")
	ErrRunAlreadyRunning = errors.New("transcoder: the file is being converted")
	ErrRunSafeMode       = errors.New("transcoder: safe mode is on")
	ErrRunHeld           = errors.New("transcoder: conversions are held")
	ErrRunMissing        = errors.New("transcoder: the file is not on disk")
	ErrRunLinkedCopies   = errors.New("transcoder: the file is on several writable folders")
	ErrRunReadOnly       = errors.New("transcoder: the library folder is read-only")
)

// RunNow converts one file at a person's word, ahead of the queue and with its library's target setup, whether or not the
// master switch or the library's own switch is on, and whatever its state: a file already at the target is encoded again.
func (s *Service) RunNow(ctx context.Context, mediaObjectID int64) error {
	if s.SafeMode {
		return ErrRunSafeMode
	}
	if reason := s.Held(); reason != "" {
		return fmt.Errorf("%w: %s", ErrRunHeld, reason)
	}
	paths, err := s.Items.Paths(ctx, mediaObjectID)
	if err != nil {
		return err
	}
	var present []library.ObjectPath
	for _, one := range paths {
		if !one.Missing {
			present = append(present, one)
		}
	}
	chosen, choice := s.convertiblePath(present)
	switch choice {
	case copyMissing:
		return ErrRunMissing
	case copyLinked:
		return ErrRunLinkedCopies
	case copyReadOnly:
		return ErrRunReadOnly
	}
	existing, judged, err := s.Items.Get(ctx, mediaObjectID)
	if err != nil {
		return err
	}
	one, found, err := s.libraryOfRoot(ctx, chosen.RootFolderID, existing.CategoryID)
	if err != nil {
		return err
	}
	if !found {
		return s.noTargetBecause(ctx, chosen.RootFolderID)
	}
	if !s.canConvertOn(one.CategoryID, chosen.RootFolderID) {
		return ErrRunReadOnly
	}
	if judged && existing.State == library.TranscodeRunning {
		return ErrRunAlreadyRunning
	}
	from := existing.State
	if !judged {
		stored, err := s.Settings.Setup(ctx, one.Target.ID)
		if err != nil {
			return err
		}
		item := library.JudgedTranscodeItem{
			MediaObjectID: mediaObjectID, CategoryID: one.CategoryID, TargetID: one.Target.ID, SetupRevision: stored.Revision, Kind: one.Kind(),
			State: library.TranscodeNeeded,
		}
		if err := s.Items.Judge(ctx, []library.JudgedTranscodeItem{item}); err != nil {
			return err
		}
		from = library.TranscodeNeeded
	}
	override := Override{}
	if judged && existing.OverrideJSON != "" {
		if err := json.Unmarshal([]byte(existing.OverrideJSON), &override); err != nil {
			return describe("read the retry settings", err)
		}
	}
	override.Force = true
	encoded, err := json.Marshal(override)
	if err != nil {
		return err
	}
	pick := Pick{LibraryID: one.CategoryID, Kind: one.Kind(), Candidate: Candidate{MediaObjectID: mediaObjectID}}
	return s.begin(ctx, pick, from, jobs.PriorityInteractive, func(item *library.TranscodeItem) {
		item.Attempts, item.Pass, item.Interrupted, item.OverrideJSON = 0, 0, false, string(encoded)
	})
}

// noTargetBecause says what the library holding the root lacks, so a book library without an ebook container is not told
// it has "no target" at all.
func (s *Service) noTargetBecause(ctx context.Context, rootID int64) error {
	libraries, err := s.Settings.Libraries(ctx)
	if err != nil {
		return err
	}
	for _, one := range libraries {
		if !slices.ContainsFunc(s.Settings.RootFolders(one.CategoryID), func(root settings.RootFolder) bool { return root.ID == rootID }) {
			continue
		}
		switch {
		case one.Target == nil:
			return fmt.Errorf("%w: the library %q has no quality target", ErrRunNoTarget, one.Name)
		case settings.TargetFamily(one.MediaType) == "book" && !settings.PageArchives(one.MediaType):
			return fmt.Errorf("%w: the quality target of the library %q names no ebook format; set its container to epub", ErrRunNoTarget, one.Name)
		}
		return fmt.Errorf("%w: the library %q has a target conversion does not cover", ErrRunNoTarget, one.Name)
	}
	return ErrRunNoTarget
}

// libraryOfRoot is the library with an audio or video target that holds the root folder; of several types sharing it, the
// one the file was judged for.
func (s *Service) libraryOfRoot(ctx context.Context, rootID, preferCategoryID int64) (settings.TranscodeLibrary, bool, error) {
	libraries, err := s.Settings.Libraries(ctx)
	if err != nil {
		return settings.TranscodeLibrary{}, false, err
	}
	var first settings.TranscodeLibrary
	found := false
	for _, one := range libraries {
		if !one.Supported() {
			continue
		}
		roots := s.Settings.RootFolders(one.CategoryID)
		if slices.ContainsFunc(roots, func(root settings.RootFolder) bool { return root.ID == rootID }) {
			if one.CategoryID == preferCategoryID {
				return one, true, nil
			}
			if !found {
				first, found = one, true
			}
		}
	}
	return first, found, nil
}

// ConversionBlock says why a file cannot be converted at all, empty when it can: today only a library folder nothing can be written to.
func (s *Service) ConversionBlock(ctx context.Context, mediaObjectID int64) (string, error) {
	paths, err := s.Items.Paths(ctx, mediaObjectID)
	if err != nil || len(paths) == 0 {
		return "", err
	}
	one, found, err := s.libraryOfRoot(ctx, paths[0].RootFolderID, 0)
	if err != nil || !found {
		return "", err
	}
	if !s.canConvertOn(one.CategoryID, paths[0].RootFolderID) {
		return WaitReadOnly, nil
	}
	return "", nil
}

// ConversionBlockOn is ConversionBlock for a file whose library and root are already known.
func (s *Service) ConversionBlockOn(categoryID, rootID int64) string {
	if s.canConvertOn(categoryID, rootID) {
		return ""
	}
	return WaitReadOnly
}

// ConversionTarget is the library and kind a file would be converted under and why it cannot be, for a file nothing has judged; found is false when no library with an audio or video target holds it.
func (s *Service) ConversionTarget(ctx context.Context, mediaObjectID int64) (categoryID int64, kind, block string, found bool, err error) {
	paths, err := s.Items.Paths(ctx, mediaObjectID)
	if err != nil || len(paths) == 0 {
		return 0, "", "", false, err
	}
	one, found, err := s.libraryOfRoot(ctx, paths[0].RootFolderID, 0)
	if err != nil || !found {
		return 0, "", "", false, err
	}
	return one.CategoryID, one.Kind(), s.ConversionBlockOn(one.CategoryID, paths[0].RootFolderID), true, nil
}
