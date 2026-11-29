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

// MoveWholeFiles is AttachWholeFiles for files that belong to this work alone: they leave any other work they were
// attached to, and a work left without a file is deleted (a rescan that keys a show's episodes differently).
func (s Series) MoveWholeFiles(ctx context.Context, at time.Time, workID, rootFolderID int64, mediaObjectIDs []int64) (int, error) {
	attached := 0
	err := s.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		left := map[int64]bool{}
		for _, id := range mediaObjectIDs {
			others, err := otherWorksOf(ctx, tx, id, workID)
			if err != nil {
				return err
			}
			for _, other := range others {
				if _, err := tx.ExecContext(ctx, `DELETE FROM desired_item_file WHERE media_object_id = ? AND desired_item_id IN (SELECT id FROM desired_item WHERE work_id = ?)`, id, other); err != nil {
					return fmt.Errorf("detach: %w", err)
				}
				if _, err := tx.ExecContext(ctx, `DELETE FROM work_file WHERE media_object_id = ? AND work_id = ?`, id, other); err != nil {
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
			files, err := queries.CountWorkFiles(ctx, other)
			if err != nil {
				return fmt.Errorf("count files: %w", err)
			}
			if files == 0 {
				members, err := membersOfWork(ctx, queries, other)
				if err != nil {
					return err
				}
				if err := deleteWorkRow(ctx, queries, other); err != nil {
					return err
				}
				if err := members.refresh(ctx, queries); err != nil {
					return err
				}
				continue
			}
			items, err := queries.ListDesiredItemsForWork(ctx, other)
			if err != nil {
				return fmt.Errorf("list items: %w", err)
			}
			for _, item := range items {
				if item.SatisfactionKind == "SET" && item.MediaRef == "" && !item.EditionID.Valid {
					if err := recomputeAlbumTx(ctx, queries, item.ID, other, s.store.Now()); err != nil {
						return err
					}
					break
				}
			}
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("library: move whole files: %w", err)
	}
	return attached, nil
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

// otherWorksOf lists the works besides workID that hold the file.
func otherWorksOf(ctx context.Context, tx *sql.Tx, mediaObjectID, workID int64) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT work_id FROM work_file WHERE media_object_id = ? AND work_id <> ?`, mediaObjectID, workID)
	if err != nil {
		return nil, fmt.Errorf("other works: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var others []int64
	for rows.Next() {
		var other int64
		if err := rows.Scan(&other); err != nil {
			return nil, fmt.Errorf("other works: %w", err)
		}
		others = append(others, other)
	}
	return others, rows.Err()
}
