package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/platform/pathmatch"
)

// SampleFilesForRoot is up to limit present files of a root, spread over what it holds from the oldest to the newest.
func (p Physical) SampleFilesForRoot(ctx context.Context, rootFolderID int64, limit int) ([]pathmatch.Sample, error) {
	queries := librarydb.New(p.store.Read())
	bounds, err := queries.SamplePathRange(ctx, rootFolderID)
	if err != nil {
		return nil, fmt.Errorf("library: sample root %d: %w", rootFolderID, err)
	}
	var samples []pathmatch.Sample
	next := bounds.First
	for at := range limit {
		from := bounds.First
		if limit > 1 {
			from += (bounds.Last - bounds.First) * int64(at) / int64(limit-1)
		}
		row, err := queries.SamplePathFrom(ctx, librarydb.SamplePathFromParams{RootFolderID: rootFolderID, FromID: max(from, next)})
		if errors.Is(err, sql.ErrNoRows) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("library: sample root %d: %w", rootFolderID, err)
		}
		next = row.ID + 1
		samples = append(samples, pathmatch.Sample{RelPath: row.RelPath, SizeBytes: row.SizeBytes, QuickHash: row.QuickHash})
	}
	return samples, nil
}
