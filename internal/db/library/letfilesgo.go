package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// GiveUpFiles takes these files off one work, the coverage of its wanted items with them; the work itself stays.
func (i Identity) GiveUpFiles(ctx context.Context, workID int64, mediaObjectIDs []int64) error {
	for chunk := range slices.Chunk(mediaObjectIDs, leaveUnverifiedChunk) {
		pairs := make([][2]int64, len(chunk))
		for index, id := range chunk {
			pairs[index] = [2]int64{workID, id}
		}
		pairsJSON, err := json.Marshal(pairs)
		if err != nil {
			return err
		}
		err = i.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			queries := librarydb.New(tx)
			if err := queries.DetachDesiredFilePairs(ctx, string(pairsJSON)); err != nil {
				return err
			}
			return queries.UnlinkWorkFilePairs(ctx, string(pairsJSON))
		})
		if err != nil {
			return fmt.Errorf("library: give up files of work %d: %w", workID, err)
		}
	}
	return nil
}

// LetFilesGo takes these files off every work holding them: a work left with no file nobody asked for is deleted, the
// others count again what they hold. Answers the works deleted, by title.
func (i Identity) LetFilesGo(ctx context.Context, mediaObjectIDs []int64) (deleted []string, err error) {
	for chunk := range slices.Chunk(mediaObjectIDs, leaveUnverifiedChunk) {
		filesJSON, err := json.Marshal(chunk)
		if err != nil {
			return nil, err
		}
		err = i.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			queries := librarydb.New(tx)
			rows, err := queries.ListWorkFilePairs(ctx, string(filesJSON))
			if err != nil {
				return err
			}
			pairs := make([][2]int64, len(rows))
			for index, row := range rows {
				pairs[index] = [2]int64{row.WorkID, row.MediaObjectID}
			}
			titles, err := releasePairs(ctx, queries, pairs)
			deleted = append(deleted, titles...)
			if err != nil {
				return err
			}
			kept := map[int64]bool{}
			for _, pair := range pairs {
				kept[pair[0]] = true
			}
			for workID := range kept {
				if _, err := queries.GetWork(ctx, workID); errors.Is(err, sql.ErrNoRows) {
					continue
				} else if err != nil {
					return err
				}
				if err := recomputeWorkItemsTx(ctx, queries, workID, i.store.Now()); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("library: let files go: %w", err)
		}
	}
	return deleted, nil
}

// FileLocation is where a file is: its root folder and its path below it.
type FileLocation struct {
	RootFolderID int64
	RelPath      string
}

// LiveLocation is where a file is now: its primary path, present, outside the recycle bin and quarantine.
func (p Physical) LiveLocation(ctx context.Context, mediaObjectID int64) (FileLocation, bool, error) {
	paths, err := p.PathsForObject(ctx, mediaObjectID)
	if err != nil {
		return FileLocation{}, false, err
	}
	for _, candidate := range paths {
		if candidate.IsPrimary == 1 && !candidate.MissingSince.Valid &&
			!strings.HasPrefix(candidate.RelPath, "recycle-bin/") && !strings.HasPrefix(candidate.RelPath, "quarantine/") {
			return FileLocation{RootFolderID: candidate.RootFolderID, RelPath: candidate.RelPath}, true, nil
		}
	}
	return FileLocation{}, false, nil
}
