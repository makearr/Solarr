package library

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// Unmatched is what taking a folder's match back did.
type Unmatched struct {
	Files int
	// WorksRemoved are the works left with no file nobody asked for, by title.
	WorksRemoved []string
}

// TakeBackMatch detaches the files of a folder from every work holding them and queues them as unidentified, held out of the scans' identification until a person places them: a wrong match found later is undone for the folder, and a rescan does not make it again.
func (i Identity) TakeBackMatch(ctx context.Context, rootFolderID int64, directory string, recursive bool, at int64) (Unmatched, error) {
	var result Unmatched
	var after int64
	recursiveFlag := boolToInt(recursive)
	for {
		rows, err := librarydb.New(i.store.Read()).ListObjectsUnderDirectory(ctx, librarydb.ListObjectsUnderDirectoryParams{
			RootFolderID: rootFolderID, AfterID: after, Directory: directory, Recursive: recursiveFlag, PageSize: leaveUnverifiedChunk,
		})
		if err != nil {
			return result, fmt.Errorf("library: list files of %q: %w", directory, err)
		}
		if len(rows) == 0 {
			return result, nil
		}
		ids := make([]int64, len(rows))
		for index, row := range rows {
			ids[index] = row.MediaObjectID
		}
		deleted, err := i.LetFilesGo(ctx, ids)
		if err != nil {
			return result, err
		}
		result.WorksRemoved = append(result.WorksRemoved, deleted...)
		err = i.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			queries := librarydb.New(tx)
			for _, row := range rows {
				if err := queries.HoldIdentification(ctx, librarydb.HoldIdentificationParams{MediaObjectID: row.MediaObjectID, HeldAt: at}); err != nil {
					return err
				}
				if err := queries.UpsertUnidentified(ctx, librarydb.UpsertUnidentifiedParams{
					MediaObjectID: row.MediaObjectID, RootFolderID: rootFolderID, RelPath: row.RelPath, CandidatesJson: "[]", FirstSeenAt: at, LastSeenAt: at,
				}); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return result, fmt.Errorf("library: hold files of %q: %w", directory, err)
		}
		result.Files += len(rows)
		after = rows[len(rows)-1].MediaObjectID
	}
}

// TakeBackFile detaches one file from its works and holds it in the queue, as TakeBackMatch does a folder's.
func (i Identity) TakeBackFile(ctx context.Context, rootFolderID, mediaObjectID int64, relPath string, at int64) error {
	if _, err := i.LetFilesGo(ctx, []int64{mediaObjectID}); err != nil {
		return err
	}
	err := i.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if err := queries.HoldIdentification(ctx, librarydb.HoldIdentificationParams{MediaObjectID: mediaObjectID, HeldAt: at}); err != nil {
			return err
		}
		return queries.UpsertUnidentified(ctx, librarydb.UpsertUnidentifiedParams{
			MediaObjectID: mediaObjectID, RootFolderID: rootFolderID, RelPath: relPath, CandidatesJson: "[]", FirstSeenAt: at, LastSeenAt: at,
		})
	})
	if err != nil {
		return fmt.Errorf("library: hold file %d: %w", mediaObjectID, err)
	}
	return nil
}
