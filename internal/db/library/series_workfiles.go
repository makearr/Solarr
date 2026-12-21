package library

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// NewItem is the wanted item an attach creates for a work that has none: the library's, never monitored by it. The zero
// value creates nothing.
type NewItem struct {
	CategoryID, ProfileID int64
}

// Attached is what AttachWholeFiles did.
type Attached struct {
	Files int
	// ItemID is the wanted item the attach created, 0 when the work already had one.
	ItemID int64
}

// AttachWholeFiles records scanned files against a work with no parts: each belongs to the work and its root and
// covers the work's one item, whose monitoring is left as it is (a person's choice is never undone by a scan). Several
// files cover it as versions of one work. A work without an item gets the one missing describes.
func (s Series) AttachWholeFiles(ctx context.Context, at time.Time, workID, rootFolderID int64, mediaObjectIDs []int64, missing NewItem) (Attached, error) {
	var attached Attached
	err := s.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		var err error
		attached, err = attachWholeFilesTx(ctx, tx, s.store.Now(), at, workID, rootFolderID, mediaObjectIDs, missing)
		return err
	})
	if err != nil {
		return Attached{}, fmt.Errorf("library: attach whole files: %w", err)
	}
	return attached, nil
}

func attachWholeFilesTx(
	ctx context.Context, tx *sql.Tx, now, at time.Time, workID, rootFolderID int64, mediaObjectIDs []int64, missing NewItem,
) (Attached, error) {
	var attached Attached
	queries := librarydb.New(tx)
	if rootFolderID != 0 {
		if err := queries.LinkWorkRootFolder(ctx, librarydb.LinkWorkRootFolderParams{WorkID: workID, RootFolderID: rootFolderID, FirstSeenAt: at.Unix()}); err != nil {
			return attached, fmt.Errorf("root folder: %w", err)
		}
	}
	items, err := queries.ListDesiredItemsForWork(ctx, workID)
	if err != nil {
		return attached, fmt.Errorf("list items: %w", err)
	}
	var item *librarydb.DesiredItem
	for i := range items {
		if items[i].SatisfactionKind == "SET" && items[i].MediaRef == "" && !items[i].EditionID.Valid {
			item = &items[i]
			break
		}
	}
	if item == nil {
		if missing.CategoryID == 0 || missing.ProfileID == 0 {
			return attached, fmt.Errorf("work %d has no wanted item to attach a file to", workID)
		}
		created, err := createDesiredItem(ctx, queries, librarydb.CreateDesiredItemParams{
			WorkID: workID, CategoryID: missing.CategoryID, ProfileID: missing.ProfileID,
			SatisfactionKind: "SET", RequiredCount: sql.NullInt64{Int64: 1, Valid: true}, State: "MISSING", Dirty: 1,
		})
		if err != nil {
			return attached, fmt.Errorf("create item: %w", err)
		}
		item, attached.ItemID = &created, created.ID
	}
	for _, mediaObjectID := range mediaObjectIDs {
		if err := queries.LinkWorkFile(ctx, librarydb.LinkWorkFileParams{WorkID: workID, MediaObjectID: mediaObjectID, FirstSeenAt: at.Unix()}); err != nil {
			return attached, fmt.Errorf("link file: %w", err)
		}
		if err := queries.AttachFile(ctx, librarydb.AttachFileParams{
			DesiredItemID: item.ID, MediaObjectID: mediaObjectID, Role: "primary", MediaRef: "", AddedAt: at.Unix(),
		}); err != nil {
			return attached, fmt.Errorf("attach file: %w", err)
		}
		attached.Files++
	}
	return attached, recomputeAlbumTx(ctx, queries, item.ID, workID, now)
}
