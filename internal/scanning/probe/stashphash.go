package probe

import (
	"context"
	"errors"
	"fmt"
	"path"
	"sync/atomic"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/platform/iogate"
)

// StashPhasher is the tool's Stash-compatible phash; a Tool without it leaves unplaced files to the name and oshash.
type StashPhasher interface {
	StashPhash(ctx context.Context, path string) (uint64, error)
}

// stashPhashPass hashes each unplaced video of the roots that recognise by it once per size, failures included, and
// tells the libraries when any was hashed so the hashes are asked about.
func (j *Job) stashPhashPass(ctx context.Context, started time.Time, progress *jobs.Progress) error {
	hasher, canHash := j.tool.(StashPhasher)
	if !canHash || j.stashRoots == nil {
		return nil
	}
	roots := j.stashRoots()
	if len(roots) == 0 {
		return nil
	}
	var hashed atomic.Int64
	list := func(ctx context.Context, afterID, pageSize int64) ([]library.UnmeasuredFile, error) {
		return j.physical.ListUnplacedVideoWithoutStashPhash(ctx, roots, afterID, pageSize)
	}
	err := j.backfill(ctx, started, stashPhashPass, "stash phash", nodes.GroupPictures, false, 1, list, func(ctx context.Context, file library.UnmeasuredFile) error {
		took, err := j.stashPhash(ctx, hasher, file)
		if took {
			hashed.Add(1)
		}
		return err
	}, progress)
	if taken := j.stashTaken.Swap(false); (hashed.Load() > 0 || taken) && j.stashDone != nil {
		j.stashDone(ctx)
	}
	return err
}

// stashPhash takes and records one file's phash; took says a hash was recorded. A failure is recorded too, so the file
// is not read again until its size changes, unless the run was cancelled; a file out of reach is neither.
func (j *Job) stashPhash(ctx context.Context, hasher StashPhasher, file library.UnmeasuredFile) (took bool, err error) {
	root, found := j.roots.RootFolder(file.RootFolderID)
	if !found {
		return false, fmt.Errorf("root folder %d is not configured", file.RootFolderID)
	}
	absolute := path.Join(root.Path, file.RelPath)
	// A file out of reach (its root offline, or the file gone) is no attempt and no failure: it is hashed when it is back.
	if _, err := j.fs.Stat(absolute); !root.Online || err != nil {
		return false, nil //nolint:nilerr // out of reach is not an error of this file
	}
	var phash uint64
	hashErr := iogate.OnDisk(ctx, "", []string{absolute}, func() error {
		var err error
		phash, err = hasher.StashPhash(ctx, absolute)
		return err
	})
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	// Nobody to hash it is no attempt.
	if errors.Is(hashErr, nodes.ErrNoRunner) {
		return false, hashErr
	}
	if err := j.physical.RecordStashPhash(ctx, file, phash, hashErr == nil, j.clock.Now()); err != nil {
		return false, err
	}
	return hashErr == nil, hashErr
}
