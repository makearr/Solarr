package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// ErrSameWork is files re-pointed at the work that already holds them.
var ErrSameWork = errors.New("library: these files are that work already")

// RepointFiles moves files a person says were matched wrong from one work to the work the links name. Each batch is one
// transaction that links and releases, so an interrupted run leaves every file on exactly one of the two, and running it
// again on what is left finishes it. Every link names the same work.
func (i Identity) RepointFiles(ctx context.Context, at time.Time, fromWorkID int64, links []WorkLink) (target int64, err error) {
	for chunk := range slices.Chunk(links, leaveUnverifiedChunk) {
		err = i.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			queries := librarydb.New(tx)
			ids, _, err := findOrCreateWorks(ctx, tx, queries, at, chunk)
			if err != nil {
				return err
			}
			target = ids[0]
			if target == fromWorkID {
				return ErrSameWork
			}
			pairs := make([][2]int64, len(chunk))
			for index, link := range chunk {
				if err := queries.LinkWorkRootFolder(ctx, librarydb.LinkWorkRootFolderParams{
					WorkID: target, RootFolderID: link.RootFolderID, FirstSeenAt: at.Unix(),
				}); err != nil {
					return err
				}
				if err := linkWorkFile(ctx, queries, at, target, link); err != nil {
					return err
				}
				// The person's word: no scan matches the file elsewhere again.
				if err := queries.RecordManualIdentification(ctx, librarydb.RecordManualIdentificationParams{
					MediaObjectID: link.MediaObjectID, WorkID: target, DecidedAt: at.Unix(),
				}); err != nil {
					return err
				}
				pairs[index] = [2]int64{fromWorkID, link.MediaObjectID}
			}
			if _, err := releasePairs(ctx, queries, pairs); err != nil {
				return err
			}
			for _, workID := range []int64{fromWorkID, target} {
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
			return 0, fmt.Errorf("library: repoint files of work %d: %w", fromWorkID, err)
		}
	}
	return target, nil
}
