package coldstorage

import (
	"context"
	"errors"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
)

// Why a file that would leave stays for now.
const (
	KeptNoCopy  ColdBusy = "no_copy"
	KeptShared  ColdBusy = "shared_folder"
	KeptDiffers ColdBusy = "copy_differs"
)

// PeerCopy is the paired instance's file that is said to be the same.
type PeerCopy struct {
	Root, MediaObject, Size int64
	QuickHash               string
}

// Digest is a file read in full.
type Digest struct {
	Size int64
	Sum  string
}

// Steps are what removing one file asks of the instance, each at the moment it is needed.
type Steps struct {
	Use   func(context.Context) (ColdUse, error)
	Copy  func(context.Context) (PeerCopy, bool, error)
	State func(context.Context, int64) (settings.PeerPathState, error)
	// Ours and Theirs read both copies in full.
	Ours   func(context.Context) (Digest, error)
	Theirs func(context.Context, int64) (Digest, error)
	// Record marks the parts as staying with the peer, so nothing fetches them; Undo takes that back.
	Record, Recycle, Undo func(context.Context) error
}

// Leave removes a file through the recycle bin once the peer's copy is proven to be another file with the same bytes,
// and nothing here is using it. kept says why it stayed.
func Leave(ctx context.Context, file library.ColdFile, steps Steps, now func() time.Time) (kept ColdBusy, err error) {
	busy := func() (ColdBusy, error) {
		use, err := steps.Use(ctx)
		if err != nil {
			return "", err
		}
		return use.Busy(now()), nil
	}
	if kept, err := busy(); kept != "" || err != nil {
		return kept, err
	}
	theirs, found, err := steps.Copy(ctx)
	if err != nil {
		return "", err
	}
	if !found || theirs.Size != file.Size || theirs.QuickHash != file.QuickHash {
		return KeptNoCopy, nil
	}
	// In a folder both see, the peer's "copy" is this very file.
	state, err := steps.State(ctx, theirs.Root)
	if err != nil {
		return "", err
	}
	if state != settings.PeerPathUnique {
		return KeptShared, nil
	}
	mine, err := steps.Ours(ctx)
	if err != nil {
		return "", err
	}
	other, err := steps.Theirs(ctx, theirs.MediaObject)
	if err != nil {
		return "", err
	}
	if mine.Size != file.Size || mine != other || mine.Sum == "" {
		return KeptDiffers, nil
	}
	// Reading both took a while: something may have started using it.
	if kept, err := busy(); kept != "" || err != nil {
		return kept, err
	}
	if err := steps.Record(ctx); err != nil {
		return "", err
	}
	if err := steps.Recycle(ctx); err != nil {
		return "", errors.Join(err, steps.Undo(ctx))
	}
	return "", nil
}

// ArrivesHot says whether a file the peer holds and this instance never had belongs here.
func ArrivesHot(pinned bool, addedAt int64, rules settings.PeerLibrary, now time.Time) bool {
	return pinned || now.Sub(time.Unix(addedAt, 0)) < time.Duration(rules.ColdNewDays)*day
}
