package mover

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/iogate"
)

// Journal keeps what is about to be placed, so a process that stops half-way can be cleaned up after.
type Journal interface {
	// Intend is told of a file before it is placed at a destination nothing holds; an error keeps it from being placed.
	Intend(ctx context.Context, sourceAbs, destAbs string, sizeBytes int64) error
	// Withdraw is told that the file intended for the destination was not placed.
	Withdraw(ctx context.Context, destAbs string) error
}

type journalKey struct{}

// WithJournal makes PlaceOneOnDisk under ctx tell journal of each file first.
func WithJournal(ctx context.Context, journal Journal) context.Context {
	return context.WithValue(ctx, journalKey{}, journal)
}

// PlaceOneOnDisk is PlaceOne taken as a turn on the disks of both paths, when ctx belongs to a job that takes turns, and
// journalled first when ctx carries a journal.
func PlaceOneOnDisk(ctx context.Context, fsys fsx.FS, sourceAbs, destAbs string, sizeBytes int64, ladder []PlaceMethod) (PlaceMethod, error) {
	var method PlaceMethod
	err := iogate.OnDisk(ctx, "", []string{sourceAbs, destAbs}, func() (placeErr error) {
		journal, journalled := ctx.Value(journalKey{}).(Journal)
		if !journalled {
			method, placeErr = PlaceOne(ctx, fsys, sourceAbs, destAbs, sizeBytes, ladder)
			return placeErr
		}
		// Only a free destination is journalled: a file that was there before is never the import's to take back.
		if err := destinationFree(fsys, destAbs); err != nil {
			return err
		}
		if err := journal.Intend(ctx, sourceAbs, destAbs, sizeBytes); err != nil {
			return err
		}
		if method, placeErr = PlaceOne(ctx, fsys, sourceAbs, destAbs, sizeBytes, ladder); placeErr != nil {
			return errors.Join(placeErr, journal.Withdraw(context.WithoutCancel(ctx), destAbs))
		}
		return nil
	})
	return method, err
}

// DestinationTaken refuses to place a file where one already is; nothing is overwritten.
type DestinationTaken struct{ Path string }

func (e *DestinationTaken) Error() string {
	return fmt.Sprintf("mover: destination %q already exists", e.Path)
}

func destinationFree(fsys fsx.FS, destAbs string) error {
	if _, err := fsys.Lstat(destAbs); err == nil {
		return &DestinationTaken{Path: destAbs}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("mover: check destination %q: %w", destAbs, err)
	}
	return nil
}
