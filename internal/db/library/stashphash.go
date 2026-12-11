package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// stashPhashPathChunk bounds one read of the phashes at a root's paths.
const stashPhashPathChunk = 200

// ListUnplacedVideoWithoutStashPhash pages the videos waiting for review in these roots that have no phash attempt at
// their current size, oldest id first.
func (p Physical) ListUnplacedVideoWithoutStashPhash(ctx context.Context, rootFolderIDs []int64, afterID, pageSize int64) ([]UnmeasuredFile, error) {
	if len(rootFolderIDs) == 0 {
		return nil, nil
	}
	roots, err := json.Marshal(rootFolderIDs)
	if err != nil {
		return nil, fmt.Errorf("library: encode roots: %w", err)
	}
	rows, err := librarydb.New(p.store.Read()).ListUnplacedVideoWithoutStashPhash(ctx, librarydb.ListUnplacedVideoWithoutStashPhashParams{
		AfterID: afterID, RootFolderIds: string(roots), PageSize: pageSize,
	})
	if err != nil {
		return nil, fmt.Errorf("library: list video without stash phash: %w", err)
	}
	files := make([]UnmeasuredFile, len(rows))
	for index, row := range rows {
		files[index] = UnmeasuredFile{MediaObjectID: row.ID, SizeBytes: row.SizeBytes, RootFolderID: row.RootFolderID, RelPath: row.RelPath}
	}
	return files, nil
}

// CountUnplacedVideoWithoutStashPhash is how many files ListUnplacedVideoWithoutStashPhash has left, for a sweep's progress.
func (p Physical) CountUnplacedVideoWithoutStashPhash(ctx context.Context, rootFolderIDs []int64) (int64, error) {
	if len(rootFolderIDs) == 0 {
		return 0, nil
	}
	roots, err := json.Marshal(rootFolderIDs)
	if err != nil {
		return 0, fmt.Errorf("library: encode roots: %w", err)
	}
	total, err := librarydb.New(p.store.Read()).CountUnplacedVideoWithoutStashPhash(ctx, string(roots))
	if err != nil {
		return 0, fmt.Errorf("library: count video without stash phash: %w", err)
	}
	return total, nil
}

// RecordStashPhash remembers the attempt at a file's phash (hashed false: it failed) for the size it was taken at, keeps
// it as the video's hash for the duplicate finder, and makes the file due at its library's next identify retry, so the hash is asked about then.
func (p Physical) RecordStashPhash(ctx context.Context, file UnmeasuredFile, phash uint64, hashed bool, at time.Time) error {
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if err := queries.SetStashPhash(ctx, librarydb.SetStashPhashParams{
			MediaObjectID: file.MediaObjectID, SizeBytes: file.SizeBytes,
			Phash: sql.NullInt64{Int64: int64(phash), Valid: hashed}, AttemptedAt: at.Unix(),
		}); err != nil {
			return err
		}
		if !hashed {
			return nil
		}
		if err := queries.SetPhash(ctx, librarydb.SetPhashParams{Phash: sql.NullInt64{Int64: int64(phash), Valid: true}, ID: file.MediaObjectID}); err != nil {
			return err
		}
		return queries.MarkUnidentifiedDue(ctx, file.MediaObjectID)
	})
	if err != nil {
		return fmt.Errorf("library: record stash phash %d: %w", file.MediaObjectID, err)
	}
	return nil
}

// SetVideoPhash keeps the phash of a file the import hashed, so the probe sweep does not hash it again.
func (p Physical) SetVideoPhash(ctx context.Context, mediaObjectID int64, phash uint64, at time.Time) error {
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if err := queries.SetStashPhashOfCurrentSize(ctx, librarydb.SetStashPhashOfCurrentSizeParams{
			Phash: sql.NullInt64{Int64: int64(phash), Valid: true}, AttemptedAt: at.Unix(), MediaObjectID: mediaObjectID,
		}); err != nil {
			return err
		}
		return queries.SetPhash(ctx, librarydb.SetPhashParams{Phash: sql.NullInt64{Int64: int64(phash), Valid: true}, ID: mediaObjectID})
	})
	if err != nil {
		return fmt.Errorf("library: set video phash %d: %w", mediaObjectID, err)
	}
	return nil
}

// StashPhashesAt are the phashes of a root's files at these paths, by path; a file without one is absent.
func (p Physical) StashPhashesAt(ctx context.Context, rootFolderID int64, relPaths []string) (map[string]uint64, error) {
	found := map[string]uint64{}
	for chunk := range slices.Chunk(relPaths, stashPhashPathChunk) {
		paths, err := json.Marshal(chunk)
		if err != nil {
			return nil, fmt.Errorf("library: encode paths: %w", err)
		}
		rows, err := librarydb.New(p.store.Read()).ListStashPhashesAt(ctx, librarydb.ListStashPhashesAtParams{RootFolderID: rootFolderID, RelPaths: string(paths)})
		if err != nil {
			return nil, fmt.Errorf("library: stash phashes: %w", err)
		}
		for _, row := range rows {
			found[row.RelPath] = uint64(row.Phash.Int64)
		}
	}
	return found, nil
}
