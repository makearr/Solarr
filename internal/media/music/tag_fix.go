package music

import (
	"context"
	"slices"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// FillResult says what filling one file came to.
type FillResult string

// The results; FillDone is the only one that wrote.
const (
	FillDone       FillResult = ""
	FillNothing    FillResult = "nothing"
	FillLinked     FillResult = "linked"
	FillRecent     FillResult = "recent"
	FillReadOnly   FillResult = "read_only"
	FillUnreadable FillResult = "unreadable"
)

func (j *TagWritebackJob) writableRoot(ctx context.Context, rootFolderID int64) (TagRoot, bool, error) {
	roots, err := j.config.Roots(ctx)
	if err != nil {
		return TagRoot{}, false, err
	}
	at := slices.IndexFunc(roots, func(root TagRoot) bool { return root.ID == rootFolderID })
	if at < 0 {
		return TagRoot{}, false, nil
	}
	return roots[at], true, nil
}

// FillFile writes what is known into the empty fields of one file, logged as runID, for a fix a person asked for.
func (j *TagWritebackJob) FillFile(ctx context.Context, runID string, rootFolderID, mediaObjectID int64) (FillResult, error) {
	root, writable, err := j.writableRoot(ctx, rootFolderID)
	if err != nil || !writable {
		return FillReadOnly, err
	}
	candidates, err := j.config.Files.Candidates(ctx, tagProviders, []int64{rootFolderID}, mediaObjectID-1, 1)
	if err != nil {
		return FillUnreadable, err
	}
	// An album no provider knows has only its own tags and folder names to offer.
	if len(candidates) == 0 || candidates[0].MediaObjectID != mediaObjectID || candidates[0].Released == 0 {
		return FillNothing, nil
	}
	candidate := candidates[0]
	filePath, info, err := j.locate(root.Path, candidate.RelPath)
	switch {
	case err != nil:
		return FillUnreadable, nil //nolint:nilerr // a file that cannot be read is kept
	case j.config.Clock.Now().Sub(info.ModTime) < recentChange:
		return FillRecent, nil
	}
	edit := mediatool.TagEdit{Fill: mediatool.Tags{}}
	putMetadata(edit.Fill, candidate)
	run := &tagRun{id: runID}
	file := library.TaggedFile{MediaObjectID: mediaObjectID, RootFolderID: rootFolderID, RelPath: candidate.RelPath}
	planned, ready := j.prepare(ctx, run, file, filePath, root.Options, edit, info, nil)
	if !ready {
		if run.waiting > 0 {
			return FillLinked, nil
		}
		return FillUnreadable, nil
	}
	result := FillNothing
	err = j.commit(ctx, run, library.TagRunFix, []plannedWrite{planned}, func(_ int, written mediatool.TagResult, _ bool) error {
		switch {
		case written.Err != nil:
			result = FillUnreadable
		case len(written.Changed) > 0:
			result = FillDone
		}
		return nil
	})
	return result, err
}

// RestoreFill puts back what runID wrote into one file; false when nothing was.
func (j *TagWritebackJob) RestoreFill(ctx context.Context, runID string, rootFolderID, mediaObjectID int64) (bool, error) {
	root, writable, err := j.writableRoot(ctx, rootFolderID)
	if err != nil || !writable {
		return false, err
	}
	var writes []library.TagWrite
	var afterID int64
	for {
		page, err := j.config.Log.OfRun(ctx, runID, rootFolderID, afterID, restoreChunk)
		if err != nil {
			return false, err
		}
		for _, one := range page {
			if one.MediaObjectID == mediaObjectID && one.UndoneAt == 0 {
				writes = append(writes, one)
			}
		}
		if len(page) < restoreChunk {
			break
		}
		afterID = page[len(page)-1].ID
	}
	if len(writes) == 0 {
		return false, nil
	}
	run := &tagRun{id: runID}
	payload := TagRestorePayload{RunID: runID, RootFolderID: rootFolderID}
	if err := (TagRestoreJob{Writer: j}).restoreFile(ctx, run, payload, root, writes); err != nil {
		return false, err
	}
	return run.written > 0, nil
}
