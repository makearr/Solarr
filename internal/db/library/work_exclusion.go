package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/platform/paginate"
)

// Exclusions are the works the user removed and asked not to see again, of any media type.
type Exclusions struct{ store *store.Store }

// NewExclusions wraps an opened library database.
func NewExclusions(opened *store.Store) Exclusions { return Exclusions{store: opened} }

// WorkExclusion is one excluded work, by one of its ids.
type WorkExclusion struct {
	MediaType, Provider, ExternalID, Title string
	CreatedAt                              int64
}

// Exclude remembers the work by every id it carries, so a scan, a follow or a list finding it by any of them leaves
// it out.
func (e Exclusions) Exclude(ctx context.Context, at time.Time, mediaType, title string, ids []ExternalIDWrite) error {
	err := e.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		for _, id := range ids {
			if err := queries.AddWorkExclusion(ctx, librarydb.AddWorkExclusionParams{
				MediaType: mediaType, Provider: id.Provider, ExternalID: id.ExternalID, Title: title, CreatedAt: at.Unix(),
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("library: exclude %q: %w", title, err)
	}
	return nil
}

// Excluded reports whether any of the ids belongs to an excluded work.
func (e Exclusions) Excluded(ctx context.Context, ids []ExternalIDWrite) (bool, error) {
	queries := librarydb.New(e.store.Read())
	for _, id := range ids {
		count, err := queries.CountWorkExclusion(ctx, librarydb.CountWorkExclusionParams{Provider: id.Provider, ExternalID: id.ExternalID})
		if err != nil {
			return false, fmt.Errorf("library: excluded work: %w", err)
		}
		if count > 0 {
			return true, nil
		}
	}
	return false, nil
}

// ExcludedAmong answers which of the ids carry an exclusion, one read per chunk of ids.
func (e Exclusions) ExcludedAmong(ctx context.Context, ids []ExternalIDWrite) (map[ExternalIDWrite]bool, error) {
	excluded := map[ExternalIDWrite]bool{}
	wanted := make(map[ExternalIDWrite]bool, len(ids))
	externals := make([]string, 0, len(ids))
	for _, id := range ids {
		if !wanted[id] {
			wanted[id] = true
			externals = append(externals, id.ExternalID)
		}
	}
	queries := librarydb.New(e.store.Read())
	for chunk := range slices.Chunk(externals, pendingChunk) {
		raw, err := json.Marshal(chunk)
		if err != nil {
			return nil, fmt.Errorf("library: exclusion ids: %w", err)
		}
		rows, err := queries.ListWorkExclusionsOfIDs(ctx, string(raw))
		if err != nil {
			return nil, fmt.Errorf("library: excluded works: %w", err)
		}
		for _, row := range rows {
			if key := (ExternalIDWrite{Provider: row.Provider, ExternalID: row.ExternalID}); wanted[key] {
				excluded[key] = true
			}
		}
	}
	return excluded, nil
}

// Unexclude forgets the exclusion carried by any of the ids; the work may be added again.
func (e Exclusions) Unexclude(ctx context.Context, ids []ExternalIDWrite) error {
	err := e.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		for _, id := range ids {
			if err := queries.DeleteWorkExclusion(ctx, librarydb.DeleteWorkExclusionParams{Provider: id.Provider, ExternalID: id.ExternalID}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("library: unexclude: %w", err)
	}
	return nil
}

// List answers the excluded works of one media type, by title; one work appears once per id it was excluded by.
func (e Exclusions) List(ctx context.Context, mediaType string) ([]WorkExclusion, error) {
	rows, err := librarydb.New(e.store.Read()).ListWorkExclusions(ctx, mediaType)
	if err != nil {
		return nil, fmt.Errorf("library: list exclusions: %w", err)
	}
	out := make([]WorkExclusion, len(rows))
	for i, row := range rows {
		out[i] = WorkExclusion{MediaType: row.MediaType, Provider: row.Provider, ExternalID: row.ExternalID, Title: row.Title, CreatedAt: row.CreatedAt}
	}
	return out, nil
}

// Removals answers one entry per removed work of a media type, by title, after the cursor (its title and moment).
func (e Exclusions) Removals(ctx context.Context, mediaType string, after paginate.TextCursor, limit int) ([]WorkExclusion, error) {
	rows, err := librarydb.New(e.store.Read()).ListWorkExclusionRemovals(ctx, librarydb.ListWorkExclusionRemovalsParams{
		MediaType: mediaType, AfterTitle: after.Sort, AfterAt: after.ID, RowLimit: int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("library: list removals: %w", err)
	}
	out := make([]WorkExclusion, len(rows))
	for i, row := range rows {
		provider, externalID, _ := strings.Cut(row.FirstID, "\x1f")
		out[i] = WorkExclusion{MediaType: mediaType, Provider: provider, ExternalID: externalID, Title: row.Title, CreatedAt: row.CreatedAt}
	}
	return out, nil
}

// CountRemovals counts a media type's removed works, up to 10000.
func (e Exclusions) CountRemovals(ctx context.Context, mediaType string) (int64, error) {
	count, err := librarydb.New(e.store.Read()).CountWorkExclusionRemovals(ctx, mediaType)
	if err != nil {
		return 0, fmt.Errorf("library: count removals: %w", err)
	}
	return count, nil
}
