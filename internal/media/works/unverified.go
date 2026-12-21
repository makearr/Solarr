package works

import (
	"context"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
)

// Unverified is what a library does with a work its type knows only by a local identity (plan/09 section 11.1): the work
// is counted and browsable, never wanted, and its files wait in Review until one is identified.
type Unverified struct {
	Desired library.Desired
	Series  library.Series
	// Profile is the quality profile the work's item takes.
	Profile func(categoryID int64) int64
}

// Hold gives workID an item that is not wanted and attaches the files whole, once however often it is called.
func (u Unverified) Hold(ctx context.Context, now time.Time, rootFolderID, categoryID, workID int64, mediaObjectIDs []int64) error {
	if _, err := u.Desired.EnsureAlbumItem(ctx, library.AlbumRequest{
		WorkID: workID, CategoryID: categoryID, ProfileID: u.Profile(categoryID), RequiredWithoutParts: 1,
	}); err != nil {
		return err
	}
	_, err := u.Series.AttachWholeFiles(ctx, now, workID, rootFolderID, mediaObjectIDs, library.NewItem{})
	return err
}
