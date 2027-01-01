package library

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// HeldNames reads the studios a media type's works name, for screens that tell a file's type by its name.
type HeldNames struct{ store *store.Store }

// NewHeldNames wraps an opened library database.
func NewHeldNames(opened *store.Store) HeldNames { return HeldNames{store: opened} }

// Of answers the studio names held for works of mediaType.
func (h HeldNames) Of(ctx context.Context, mediaType string) ([]string, error) {
	studios, err := librarydb.New(h.store.Read()).ListHeldStudioNames(ctx, mediaType)
	if err != nil {
		return nil, fmt.Errorf("library: held studio names: %w", err)
	}
	return studios, nil
}

// WorkPathsIn answers one live path per work held in a library, by work id.
func (h HeldNames) WorkPathsIn(ctx context.Context, categoryID int64) (map[int64]string, error) {
	rows, err := librarydb.New(h.store.Read()).ListWorkPathsInCategory(ctx, categoryID)
	if err != nil {
		return nil, fmt.Errorf("library: paths of library %d: %w", categoryID, err)
	}
	paths := make(map[int64]string, len(rows))
	for _, row := range rows {
		paths[row.WorkID] = row.RelPath
	}
	return paths, nil
}

// IdentifiedPaths answers which of the root's paths are files of a work a provider id names.
func (p Physical) IdentifiedPaths(ctx context.Context, rootFolderID int64, relPaths []string) (map[string]bool, error) {
	encoded, err := json.Marshal(relPaths)
	if err != nil {
		return nil, fmt.Errorf("library: identified paths: %w", err)
	}
	rows, err := librarydb.New(p.store.Read()).ListIdentifiedPathsOnRoot(ctx, librarydb.ListIdentifiedPathsOnRootParams{
		RootFolderID: rootFolderID, RelPaths: string(encoded),
	})
	if err != nil {
		return nil, fmt.Errorf("library: identified paths on root %d: %w", rootFolderID, err)
	}
	identified := make(map[string]bool, len(rows))
	for _, relPath := range rows {
		identified[relPath] = true
	}
	return identified, nil
}
