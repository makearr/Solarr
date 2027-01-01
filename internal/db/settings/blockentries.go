package settings

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store/gen/settingsdb"
	"github.com/makearr/Solarr/internal/identify/blockrules"
	"github.com/makearr/Solarr/internal/identify/listfile"
	"github.com/makearr/Solarr/internal/platform/config"
)

// BlockEntry is one stored entry of a block list.
type BlockEntry struct {
	ID, ListID int64
	// ListName and ListKind say which list brought it.
	ListName, ListKind string
	listfile.Block
}

// BlockEntries reads the entries of every list that is on, in precedence: own, added, shipped.
func (c *Cache) BlockEntries(ctx context.Context) ([]BlockEntry, error) {
	rows, err := c.queries.ListBlockEntries(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: block entries: %w", err)
	}
	out := make([]BlockEntry, len(rows))
	for i, row := range rows {
		out[i] = BlockEntry{ID: row.ID, ListID: row.ListID, ListName: row.ListName, ListKind: row.ListKind, Block: listfile.Block{
			Type: row.MediaType, Match: row.MatchKind, Value: row.Value, Name: row.Name, Category: row.Category, Note: row.Note,
			Source: row.Origin, Licence: row.Licence, Allow: row.Allow == 1,
		}}
	}
	return out, nil
}

// ReplaceBlockEntries stores what a read of a list brought, in place of what it held.
func (c *Cache) ReplaceBlockEntries(ctx context.Context, listID int64, entries []listfile.Block) error {
	err := c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		if err := queries.DeleteBlockEntries(ctx, listID); err != nil {
			return err
		}
		for _, entry := range entries {
			if _, err := queries.CreateBlockEntry(ctx, blockParams(listID, entry)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("settings: entries of block list %d: %w", listID, err)
	}
	return nil
}

// SaveBlockEntry adds (id 0) or changes an entry of the own list; adding one that is there already changes it.
func (c *Cache) SaveBlockEntry(ctx context.Context, listID, id int64, entry listfile.Block) (int64, error) {
	if code := listfile.CheckBlock(&entry); code != "" {
		return 0, config.Problems{{Path: "value", Value: entry.Value, Expectation: code}}
	}
	params := blockParams(listID, entry)
	err := c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		if id == 0 {
			found, err := queries.FindBlockEntry(ctx, settingsdb.FindBlockEntryParams{
				ListID: listID, ValueKey: params.ValueKey, MatchKind: params.MatchKind, MediaType: params.MediaType,
			})
			switch {
			case errors.Is(err, sql.ErrNoRows):
				count, err := queries.CountBlockEntries(ctx, listID)
				if err != nil {
					return err
				}
				if count >= listfile.MaxBlocks {
					return listfile.ErrTooMany
				}
				id, err = queries.CreateBlockEntry(ctx, params)
				return err
			case err != nil:
				return err
			}
			id = found
		}
		changed, err := queries.UpdateBlockEntry(ctx, settingsdb.UpdateBlockEntryParams{
			MediaType: params.MediaType, MatchKind: params.MatchKind, Value: params.Value, ValueKey: params.ValueKey, Name: params.Name,
			Category: params.Category, Note: params.Note, Allow: params.Allow, ID: id, ListID: listID,
		})
		if err == nil && changed == 0 {
			return ErrNotFound
		}
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("settings: save block entry: %w", err)
	}
	return id, nil
}

// AddBlockEntries adds entries to the own list in one write, changing the ones that are there already.
func (c *Cache) AddBlockEntries(ctx context.Context, listID int64, entries []listfile.Block) error {
	err := c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		for _, entry := range entries {
			params := blockParams(listID, entry)
			found, err := queries.FindBlockEntry(ctx, settingsdb.FindBlockEntryParams{
				ListID: listID, ValueKey: params.ValueKey, MatchKind: params.MatchKind, MediaType: params.MediaType,
			})
			switch {
			case errors.Is(err, sql.ErrNoRows):
				if _, err := queries.CreateBlockEntry(ctx, params); err != nil {
					return err
				}
			case err != nil:
				return err
			default:
				if _, err := queries.UpdateBlockEntry(ctx, settingsdb.UpdateBlockEntryParams{
					MediaType: params.MediaType, MatchKind: params.MatchKind, Value: params.Value, ValueKey: params.ValueKey, Name: params.Name,
					Category: params.Category, Note: params.Note, Allow: params.Allow, ID: found, ListID: listID,
				}); err != nil {
					return err
				}
			}
		}
		count, err := queries.CountBlockEntries(ctx, listID)
		if err == nil && count > listfile.MaxBlocks {
			return listfile.ErrTooMany
		}
		return err
	})
	if err != nil {
		return fmt.Errorf("settings: add block entries: %w", err)
	}
	return nil
}

// DeleteBlockEntry removes one entry of the own list.
func (c *Cache) DeleteBlockEntry(ctx context.Context, listID, id int64) error {
	err := c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		changed, err := queries.DeleteBlockEntry(ctx, settingsdb.DeleteBlockEntryParams{ID: id, ListID: listID})
		if err == nil && changed == 0 {
			return ErrNotFound
		}
		return err
	})
	if err != nil {
		return fmt.Errorf("settings: delete block entry %d: %w", id, err)
	}
	return nil
}

func blockParams(listID int64, entry listfile.Block) settingsdb.CreateBlockEntryParams {
	return settingsdb.CreateBlockEntryParams{
		ListID: listID, MediaType: entry.Type, MatchKind: entry.Match, Value: entry.Value, ValueKey: blockrules.Key(entry.Match, entry.Value),
		Name: entry.Name, Category: entry.Category, Note: entry.Note, Origin: entry.Source, Licence: entry.Licence, Allow: boolToInt(entry.Allow),
	}
}
