package library

import (
	"context"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// TagInEffect is a tag whose policies apply to a work.
type TagInEffect struct {
	ID   int64
	Name string
	// Via names the person or organisation the work has it from, "" for a tag on the work itself.
	Via string
	// Depth is how far up the tag tree it sits from the tag that was assigned.
	Depth int64
}

// TagsInEffect answers a work's tags in the order they decide: its own before inherited, the nearer in the tree
// before the further, then by name.
func TagsInEffect(ctx context.Context, opened *store.Store, workID int64) ([]TagInEffect, error) {
	rows, err := librarydb.New(opened.Read()).ListTagsInEffectOnWork(ctx, workID)
	if err != nil {
		return nil, fmt.Errorf("library: list tags in effect on work %d: %w", workID, err)
	}
	seen := make(map[int64]bool, len(rows))
	tags := make([]TagInEffect, 0, len(rows))
	for _, row := range rows {
		if !seen[row.ID] {
			seen[row.ID] = true
			tags = append(tags, TagInEffect{ID: row.ID, Name: row.Name, Via: row.Via, Depth: row.Depth})
		}
	}
	return tags, nil
}
