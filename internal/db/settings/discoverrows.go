package settings

import (
	"context"
	"fmt"
	"strings"

	"github.com/makearr/Solarr/internal/db/store/gen/settingsdb"
	"github.com/makearr/Solarr/internal/platform/config"
)

// maxDiscoverAutoRows bounds the rows of one library that add by themselves; each is read at every refresh.
const maxDiscoverAutoRows = 20

// DiscoverAutoRow is an own Discover row that adds its new matches to its library.
type DiscoverAutoRow struct {
	ID, CategoryID int64
	Name           string
	// RowKey is the own row of the Discover page it was made from.
	RowKey string
	// FilterJSON is the row's filter as the media package reads it.
	FilterJSON string
	PerDay     int64
	MinRating  float64
	Search     bool
}

// DiscoverAutoRows answers every row that adds by itself.
func (c *Cache) DiscoverAutoRows(ctx context.Context) ([]DiscoverAutoRow, error) {
	rows, err := c.queries.ListDiscoverAutoRows(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: discover rows: %w", err)
	}
	out := make([]DiscoverAutoRow, len(rows))
	for index, row := range rows {
		out[index] = DiscoverAutoRow{ID: row.ID, CategoryID: row.CategoryID, Name: row.Name, RowKey: row.RowKey, FilterJSON: row.FilterJson, PerDay: row.PerDay, MinRating: row.MinRating, Search: row.Search == 1}
	}
	return out, nil
}

// ValidateDiscoverAutoRow is what a save checks, for a caller that judges a row it does not save.
func ValidateDiscoverAutoRow(row DiscoverAutoRow) config.Problems {
	var problems config.Problems
	problem := func(path string, value any, expectation string) {
		problems = append(problems, config.Problem{Path: path, Value: fmt.Sprint(value), Expectation: expectation})
	}
	if name := strings.TrimSpace(row.Name); name == "" || len(name) > 80 {
		problem("name", row.Name, "1 to 80 characters")
	}
	if len(row.RowKey) > 80 {
		problem("row_key", row.RowKey, "at most 80 characters")
	}
	if row.PerDay < 1 || row.PerDay > 100 {
		problem("per_day", row.PerDay, "1 to 100")
	}
	if row.MinRating < 0 || row.MinRating > 10 {
		problem("min_rating", row.MinRating, "0 to 10")
	}
	return problems
}

// SaveDiscoverAutoRow adds a row (ID 0) or changes one, and answers its id.
func (c *Cache) SaveDiscoverAutoRow(ctx context.Context, row DiscoverAutoRow) (int64, error) {
	if _, found := c.Snapshot().Category(row.CategoryID); !found {
		return 0, fmt.Errorf("%w: category %d", ErrNotFound, row.CategoryID)
	}
	if problems := ValidateDiscoverAutoRow(row); len(problems) > 0 {
		return 0, problems
	}
	id := row.ID
	err := c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		if id != 0 {
			changed, err := queries.UpdateDiscoverAutoRow(ctx, settingsdb.UpdateDiscoverAutoRowParams{
				CategoryID: row.CategoryID, Name: strings.TrimSpace(row.Name), RowKey: row.RowKey, FilterJson: row.FilterJSON, PerDay: row.PerDay,
				MinRating: row.MinRating, Search: boolToInt(row.Search), ID: id,
			})
			if err == nil && changed == 0 {
				return fmt.Errorf("%w: discover row %d", ErrNotFound, id)
			}
			return err
		}
		held, err := queries.CountDiscoverAutoRowsOfCategory(ctx, row.CategoryID)
		if err != nil {
			return err
		}
		if held >= maxDiscoverAutoRows {
			return config.Problems{{Path: "category_id", Value: fmt.Sprint(held), Expectation: fmt.Sprintf("at most %d rows of one library add by themselves", maxDiscoverAutoRows)}}
		}
		id, err = queries.InsertDiscoverAutoRow(ctx, settingsdb.InsertDiscoverAutoRowParams{
			CategoryID: row.CategoryID, Name: strings.TrimSpace(row.Name), RowKey: row.RowKey, FilterJson: row.FilterJSON, PerDay: row.PerDay, MinRating: row.MinRating, Search: boolToInt(row.Search),
		})
		return err
	})
	return id, err
}

// DeleteDiscoverAutoRow stops a row from adding; what it added stays.
func (c *Cache) DeleteDiscoverAutoRow(ctx context.Context, id int64) error {
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.DeleteDiscoverAutoRow(ctx, id)
	})
}
