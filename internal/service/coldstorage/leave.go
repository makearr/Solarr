package coldstorage

import (
	"context"
	"errors"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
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
	Online func() bool
	Use    func(context.Context) (ColdUse, error)
	Copy   func(context.Context) (PeerCopy, bool, error)
	// Apart proves now that the copy is another file, or says why it stays.
	Apart func(context.Context, PeerCopy) (ColdBusy, error)
	// Ours and Theirs read both copies in full.
	Ours   func(context.Context) (Digest, error)
	Theirs func(context.Context, int64) (Digest, error)
	// Record marks the parts as staying with the peer, so nothing fetches them; Undo takes that back.
	Record, Recycle, Undo func(context.Context) error
}

// Provable is the test the preview and the removal both make: the peer, asked now, holds these bytes in another file.
// It needs Online, Copy and Apart of the steps.
func Provable(ctx context.Context, file library.ColdFile, steps Steps) (PeerCopy, ColdBusy, error) {
	if !steps.Online() {
		return PeerCopy{}, KeptOffline, nil
	}
	theirs, found, err := steps.Copy(ctx)
	if err != nil {
		return theirs, "", err
	}
	if !found || theirs.Size != file.Size || theirs.QuickHash != file.QuickHash {
		return theirs, KeptNoCopy, nil
	}
	// In a folder both see, the peer's "copy" is this very file.
	kept, err := steps.Apart(ctx, theirs)
	return theirs, kept, err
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
	theirs, kept, err := Provable(ctx, file, steps)
	if kept != "" || err != nil {
		return kept, err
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
