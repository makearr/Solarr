package library

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// AttachWholeFiles records scanned files against a work with no parts: each belongs to the work and its root and
// covers the work's one item, whose monitoring is left as it is (a person's choice is never undone by a scan). Several
// files cover it as versions of one work. It answers how many files are now attached.
func (s Series) AttachWholeFiles(ctx context.Context, at time.Time, workID, rootFolderID int64, mediaObjectIDs []int64) (int, error) {
	attached := 0
	err := s.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		var err error
		attached, err = attachWholeFilesTx(ctx, tx, s.store.Now(), at, workID, rootFolderID, mediaObjectIDs)
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("library: attach whole files: %w", err)
	}
	return attached, nil
}

// MoveWholeFiles attaches files that belong to this work alone, taking them off other episode works of the library
// (episodeProvider is their id kind); works of another library or kind are never touched.
func (s Series) MoveWholeFiles(ctx context.Context, at time.Time, categoryID int64, episodeProvider string, workID, rootFolderID int64, mediaObjectIDs []int64) (int, error) {
	attached := 0
	err := s.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		left := map[int64]bool{}
		for _, id := range mediaObjectIDs {
			others, err := queries.ListOtherEpisodeWorksOfFile(ctx, librarydb.ListOtherEpisodeWorksOfFileParams{
				EpisodeProvider: episodeProvider, MediaObjectID: id, WorkID: workID, CategoryID: categoryID,
			})
			if err != nil {
				return fmt.Errorf("other works: %w", err)
			}
			for _, other := range others {
				if err := queries.DetachWorkFileFromItems(ctx, librarydb.DetachWorkFileFromItemsParams{MediaObjectID: id, WorkID: other}); err != nil {
					return fmt.Errorf("detach: %w", err)
				}
				if err := queries.UnlinkWorkFile(ctx, librarydb.UnlinkWorkFileParams{WorkID: other, MediaObjectID: id}); err != nil {
					return fmt.Errorf("unlink: %w", err)
				}
				left[other] = true
			}
		}
		var err error
		if attached, err = attachWholeFilesTx(ctx, tx, s.store.Now(), at, workID, rootFolderID, mediaObjectIDs); err != nil {
			return err
		}
		for other := range left {
			if err := settleLeftWork(ctx, queries, other, s.store.Now()); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("library: move whole files: %w", err)
	}
	return attached, nil
}

// settleLeftWork deletes a work a move emptied, unless something points at it; a work that kept files is recounted.
func settleLeftWork(ctx context.Context, queries *librarydb.Queries, workID int64, now time.Time) error {
	files, err := queries.CountWorkFiles(ctx, workID)
	if err != nil {
		return fmt.Errorf("count files: %w", err)
	}
	if files == 0 {
		held, err := queries.WorkHoldsUserData(ctx, workID)
		if err != nil {
			return fmt.Errorf("user data: %w", err)
		}
		if held == 0 {
			members, err := membersOfWork(ctx, queries, workID)
			if err != nil {
				return err
			}
			if err := deleteWorkRow(ctx, queries, workID); err != nil {
				return err
			}
			return members.refresh(ctx, queries)
		}
	}
	items, err := queries.ListDesiredItemsForWork(ctx, workID)
	if err != nil {
		return fmt.Errorf("list items: %w", err)
	}
	for _, item := range items {
		if item.SatisfactionKind == "SET" && item.MediaRef == "" && !item.EditionID.Valid {
			return recomputeAlbumTx(ctx, queries, item.ID, workID, now)
		}
	}
	return nil
}

func attachWholeFilesTx(ctx context.Context, tx *sql.Tx, now, at time.Time, workID, rootFolderID int64, mediaObjectIDs []int64) (int, error) {
	attached := 0
	queries := librarydb.New(tx)
	if rootFolderID != 0 {
		if err := queries.LinkWorkRootFolder(ctx, librarydb.LinkWorkRootFolderParams{WorkID: workID, RootFolderID: rootFolderID, FirstSeenAt: at.Unix()}); err != nil {
			return 0, fmt.Errorf("root folder: %w", err)
		}
	}
	items, err := queries.ListDesiredItemsForWork(ctx, workID)
	if err != nil {
		return 0, fmt.Errorf("list items: %w", err)
	}
	var item *librarydb.DesiredItem
	for i := range items {
		if items[i].SatisfactionKind == "SET" && items[i].MediaRef == "" && !items[i].EditionID.Valid {
			item = &items[i]
			break
		}
	}
	if item == nil {
		return 0, fmt.Errorf("work %d has no wanted item to attach a file to", workID)
	}
	for _, mediaObjectID := range mediaObjectIDs {
		if err := queries.LinkWorkFile(ctx, librarydb.LinkWorkFileParams{WorkID: workID, MediaObjectID: mediaObjectID, FirstSeenAt: at.Unix()}); err != nil {
			return 0, fmt.Errorf("link file: %w", err)
		}
		if err := queries.AttachFile(ctx, librarydb.AttachFileParams{
			DesiredItemID: item.ID, MediaObjectID: mediaObjectID, Role: "primary", MediaRef: "", AddedAt: at.Unix(),
		}); err != nil {
			return 0, fmt.Errorf("attach file: %w", err)
		}
		attached++
	}
	return attached, recomputeAlbumTx(ctx, queries, item.ID, workID, now)
}
