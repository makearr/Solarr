package library

import (
	"context"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// HeldNames reads the studios and people a media type's works name, for screens that tell a file's type by its name.
type HeldNames struct{ store *store.Store }

// NewHeldNames wraps an opened library database.
func NewHeldNames(opened *store.Store) HeldNames { return HeldNames{store: opened} }

// Of answers the studio names and the credited names held for works of mediaType.
func (h HeldNames) Of(ctx context.Context, mediaType string) (studios, people []string, err error) {
	queries := librarydb.New(h.store.Read())
	if studios, err = queries.ListHeldStudioNames(ctx, mediaType); err != nil {
		return nil, nil, fmt.Errorf("library: held studio names: %w", err)
	}
	if people, err = queries.ListHeldCreditedNames(ctx, mediaType); err != nil {
		return nil, nil, fmt.Errorf("library: held credited names: %w", err)
	}
	return studios, people, nil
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
