package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// PathStamp is a file as a scan listed it: where, how big and when it was last modified.
type PathStamp struct {
	RelPath   string
	SizeBytes int64
	MtimeNs   int64
}

// UnchangedAttached answers which of files a library already holds measured and attached with the same size and modification time; a rescan leaves those alone.
func (p Physical) UnchangedAttached(ctx context.Context, rootFolderID int64, files []PathStamp) (map[string]bool, error) {
	if len(files) == 0 {
		return nil, nil
	}
	type wanted struct {
		Path  string `json:"p"`
		Size  int64  `json:"s"`
		Mtime int64  `json:"m"`
	}
	list := make([]wanted, len(files))
	for index, file := range files {
		list[index] = wanted{file.RelPath, file.SizeBytes, file.MtimeNs}
	}
	encoded, err := json.Marshal(list)
	if err != nil {
		return nil, fmt.Errorf("library: encode scanned files: %w", err)
	}
	rows, err := librarydb.New(p.store.Read()).ListUnchangedAttachedPaths(ctx, librarydb.ListUnchangedAttachedPathsParams{FilesJson: string(encoded), RootFolderID: rootFolderID})
	if err != nil {
		return nil, fmt.Errorf("library: unchanged paths: %w", err)
	}
	unchanged := make(map[string]bool, len(rows))
	for _, relPath := range rows {
		unchanged[relPath] = true
	}
	return unchanged, nil
}

// NoteSeen records that a scan found these paths still there without reading them again.
func (p Physical) NoteSeen(ctx context.Context, rootFolderID int64, relPaths []string, seenAt int64) error {
	if len(relPaths) == 0 {
		return nil
	}
	encoded, err := json.Marshal(relPaths)
	if err != nil {
		return fmt.Errorf("library: encode seen paths: %w", err)
	}
	err = p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).TouchPathsSeen(ctx, librarydb.TouchPathsSeenParams{SeenAt: seenAt, RootFolderID: rootFolderID, RelPathsJson: string(encoded)})
	})
	if err != nil {
		return fmt.Errorf("library: note seen paths: %w", err)
	}
	return nil
}

// RecordMtimes keeps the modification times a scan read, for the next rescan to compare.
func (p Physical) RecordMtimes(ctx context.Context, rootFolderID int64, files []PathStamp) error {
	if len(files) == 0 {
		return nil
	}
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		for _, file := range files {
			// Before the new time is kept, or there is nothing left to compare with.
			if err := queries.DeleteTagFactsOfRewrittenPath(ctx, librarydb.DeleteTagFactsOfRewrittenPathParams{
				RootFolderID: rootFolderID, RelPath: file.RelPath, MtimeNs: file.MtimeNs,
			}); err != nil {
				return err
			}
			if err := queries.SetLibraryPathMtime(ctx, librarydb.SetLibraryPathMtimeParams{MtimeNs: file.MtimeNs, RootFolderID: rootFolderID, RelPath: file.RelPath}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("library: record mtimes: %w", err)
	}
	return nil
}

// HeldPaths answers which of relPaths are files a person took the match back of: no scan hands them to a consumer.
func (p Physical) HeldPaths(ctx context.Context, rootFolderID int64, relPaths []string) (map[string]bool, error) {
	if len(relPaths) == 0 {
		return nil, nil
	}
	encoded, err := json.Marshal(relPaths)
	if err != nil {
		return nil, fmt.Errorf("library: encode held paths: %w", err)
	}
	rows, err := librarydb.New(p.store.Read()).ListHeldPaths(ctx, librarydb.ListHeldPathsParams{RootFolderID: rootFolderID, RelPathsJson: string(encoded)})
	if err != nil {
		return nil, fmt.Errorf("library: held paths: %w", err)
	}
	held := make(map[string]bool, len(rows))
	for _, relPath := range rows {
		held[relPath] = true
	}
	return held, nil
}
