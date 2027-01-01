package settings

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/makearr/Solarr/internal/db/store/gen/settingsdb"
	"github.com/makearr/Solarr/internal/platform/config"
)

// The kinds of alias list: the user's URL or file, or a published dump the instance fetches itself.
const (
	AliasListURL   = "url"
	AliasListFile  = "file"
	AliasListAniDB = "anidb"
	AliasListIMDb  = "imdb"
	// AliasListDefault is the list shipped with Solarr; it can be turned on and off and nothing else.
	AliasListDefault = "default"
)

// ErrBuiltinList refuses removing the list shipped with Solarr; turning it off is what takes its names away.
var ErrBuiltinList = errors.New("settings: the built-in alias list can only be turned on or off")

// minDumpRefreshHours is what the dumps' publishers allow: one download a day.
const minDumpRefreshHours = 24

// AliasList is one source of other names, with what its last read did.
type AliasList struct {
	ID           int64
	Name         string
	Kind         string
	Location     string
	Format       string
	CategoryID   int64
	Enabled      bool
	RefreshHours int64
	ETag         string
	CheckedAt    int64
	LoadedAt     int64
	Entries      int64
	ReportJSON   string
}

// AliasListRequest is what a person sets of a list.
type AliasListRequest struct {
	Name         string
	Kind         string
	Location     string
	Format       string
	CategoryID   int64
	Enabled      bool
	RefreshHours int64
}

func validateAliasList(request AliasListRequest) config.Problems {
	var problems config.Problems
	bad := func(path, value, expectation string) {
		problems = append(problems, config.Problem{Path: path, Value: value, Expectation: expectation})
	}
	if strings.TrimSpace(request.Name) == "" {
		bad("name", "", "not empty")
	}
	switch request.Kind {
	case AliasListURL:
		if parsed, err := url.Parse(request.Location); err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			bad("location", request.Location, "an http or https address")
		}
	case AliasListFile:
		if !strings.HasPrefix(request.Location, "/") {
			bad("location", request.Location, "an absolute path")
		}
	case AliasListAniDB, AliasListIMDb:
		if request.RefreshHours < minDumpRefreshHours {
			bad("refresh_hours", fmt.Sprint(request.RefreshHours), "at least 24 hours")
		}
	default:
		bad("kind", request.Kind, "url, file, anidb or imdb")
	}
	if request.Format != "json" && request.Format != "csv" {
		bad("format", request.Format, "json or csv")
	}
	if request.RefreshHours <= 0 {
		bad("refresh_hours", fmt.Sprint(request.RefreshHours), "a positive number of hours")
	}
	return problems
}

// AliasLists reads every list, past the snapshot: only the page and the refresh read them.
func (c *Cache) AliasLists(ctx context.Context) ([]AliasList, error) {
	rows, err := c.queries.ListAliasLists(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: alias lists: %w", err)
	}
	lists := make([]AliasList, len(rows))
	for index, row := range rows {
		lists[index] = convertAliasList(row)
	}
	return lists, nil
}

// AliasList reads one list; ErrNotFound when there is none.
func (c *Cache) AliasList(ctx context.Context, id int64) (AliasList, error) {
	row, err := c.queries.GetAliasList(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return AliasList{}, fmt.Errorf("%w: alias list %d", ErrNotFound, id)
	}
	if err != nil {
		return AliasList{}, fmt.Errorf("settings: alias list %d: %w", id, err)
	}
	return convertAliasList(row), nil
}

// CreateAliasList adds one list.
func (c *Cache) CreateAliasList(ctx context.Context, request AliasListRequest) (AliasList, error) {
	if problems := validateAliasList(request); len(problems) > 0 {
		return AliasList{}, problems
	}
	var created settingsdb.AliasList
	err := c.writeRows(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		var err error
		created, err = queries.CreateAliasList(ctx, settingsdb.CreateAliasListParams{
			Name: request.Name, Kind: request.Kind, Location: request.Location, Format: request.Format,
			CategoryID: request.CategoryID, Enabled: boolToInt(request.Enabled), RefreshHours: request.RefreshHours,
		})
		return err
	})
	if err != nil {
		return AliasList{}, fmt.Errorf("settings: create alias list: %w", err)
	}
	return convertAliasList(created), nil
}

// UpdateAliasList replaces what a person set of a list; the next refresh reads it anew.
func (c *Cache) UpdateAliasList(ctx context.Context, id int64, request AliasListRequest) (AliasList, error) {
	current, err := c.AliasList(ctx, id)
	if err != nil {
		return AliasList{}, err
	}
	if current.Kind == AliasListDefault {
		request = AliasListRequest{Name: current.Name, Kind: current.Kind, Location: current.Location, Format: current.Format,
			CategoryID: current.CategoryID, Enabled: request.Enabled, RefreshHours: current.RefreshHours}
	} else if problems := validateAliasList(request); len(problems) > 0 {
		return AliasList{}, problems
	}
	var changed int64
	err = c.writeRows(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		var err error
		changed, err = queries.UpdateAliasList(ctx, settingsdb.UpdateAliasListParams{
			Name: request.Name, Kind: request.Kind, Location: request.Location, Format: request.Format,
			CategoryID: request.CategoryID, Enabled: boolToInt(request.Enabled), RefreshHours: request.RefreshHours, ID: id,
		})
		return err
	})
	if err != nil {
		return AliasList{}, fmt.Errorf("settings: update alias list %d: %w", id, err)
	}
	if changed == 0 {
		return AliasList{}, fmt.Errorf("%w: alias list %d", ErrNotFound, id)
	}
	return c.AliasList(ctx, id)
}

// SetAliasListState records what a refresh did.
func (c *Cache) SetAliasListState(ctx context.Context, list AliasList) error {
	err := c.writeRows(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.SetAliasListState(ctx, settingsdb.SetAliasListStateParams{
			Etag: list.ETag, CheckedAt: list.CheckedAt, LoadedAt: list.LoadedAt, Entries: list.Entries, ReportJson: list.ReportJSON, ID: list.ID,
		})
	})
	if err != nil {
		return fmt.Errorf("settings: state of alias list %d: %w", list.ID, err)
	}
	return nil
}

// DeleteAliasList removes the list; its names are removed by the caller, which holds library.db.
func (c *Cache) DeleteAliasList(ctx context.Context, id int64) error {
	current, err := c.AliasList(ctx, id)
	if err != nil {
		return err
	}
	if current.Kind == AliasListDefault {
		return ErrBuiltinList
	}
	var changed int64
	err = c.writeRows(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		var err error
		changed, err = queries.DeleteAliasList(ctx, id)
		return err
	})
	if err != nil {
		return fmt.Errorf("settings: delete alias list %d: %w", id, err)
	}
	if changed == 0 {
		return fmt.Errorf("%w: alias list %d", ErrNotFound, id)
	}
	return nil
}

func convertAliasList(row settingsdb.AliasList) AliasList {
	return AliasList{ID: row.ID, Name: row.Name, Kind: row.Kind, Location: row.Location, Format: row.Format, CategoryID: row.CategoryID,
		Enabled: row.Enabled == 1, RefreshHours: row.RefreshHours, ETag: row.Etag, CheckedAt: row.CheckedAt, LoadedAt: row.LoadedAt,
		Entries: row.Entries, ReportJSON: row.ReportJson}
}
