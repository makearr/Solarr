package settings

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/db/store/gen/settingsdb"
	"github.com/makearr/Solarr/internal/platform/config"
)

// What a list is for.
const (
	PurposeAlias = "alias"
	PurposeBlock = "block"
)

// The kinds of list: the user's URL or file, a published dump the instance fetches itself, and the two that always exist.
const (
	NameListURL   = "url"
	NameListFile  = "file"
	NameListAniDB = "anidb"
	NameListIMDb  = "imdb"
	// NameListDefault is the list shipped with Solarr, NameListOwn the entries typed here; both can only be turned on and off.
	NameListDefault = "default"
	NameListOwn     = "own"
)

// ShippedGroups is the location of the built-in block list that holds the shipped release groups alone.
const ShippedGroups = "groups"

// ErrBuiltinList refuses removing a list that always exists; turning it off is what takes its entries away.
var ErrBuiltinList = errors.New("settings: this list can only be turned on or off")

// minDumpRefreshHours is what the dumps' publishers allow: one download a day.
const minDumpRefreshHours = 24

// NameList is one source of names, with what its last read did.
type NameList struct {
	ID           int64
	Name         string
	Purpose      string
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

// NameListRequest is what a person sets of a list.
type NameListRequest struct {
	Name         string
	Purpose      string
	Kind         string
	Location     string
	Format       string
	CategoryID   int64
	Enabled      bool
	RefreshHours int64
}

// ValidateNameList says what is wrong with a list a person adds.
func ValidateNameList(request NameListRequest) config.Problems {
	var problems config.Problems
	bad := func(path, value, expectation string) {
		problems = append(problems, config.Problem{Path: path, Value: value, Expectation: expectation})
	}
	if strings.TrimSpace(request.Name) == "" {
		bad("name", "", "not empty")
	}
	switch request.Kind {
	case NameListURL:
		if parsed, err := url.Parse(request.Location); err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			bad("location", request.Location, "an http or https address")
		}
	case NameListFile:
		if !strings.HasPrefix(request.Location, "/") {
			bad("location", request.Location, "an absolute path")
		}
	case NameListAniDB, NameListIMDb:
		if request.Purpose == PurposeBlock {
			bad("kind", request.Kind, "url or file for a block list")
		}
		if request.RefreshHours < minDumpRefreshHours {
			bad("refresh_hours", fmt.Sprint(request.RefreshHours), "at least 24 hours")
		}
	default:
		bad("kind", request.Kind, "url, file, anidb or imdb")
	}
	if request.Purpose != PurposeAlias && request.Purpose != PurposeBlock {
		bad("purpose", request.Purpose, "alias or block")
	}
	if request.Format != "json" && request.Format != "csv" {
		bad("format", request.Format, "json or csv")
	}
	if request.RefreshHours <= 0 {
		bad("refresh_hours", fmt.Sprint(request.RefreshHours), "a positive number of hours")
	}
	return problems
}

// NameListEntry is one alias or block list in the configuration document.
type NameListEntry struct {
	Name     string `yaml:"name"`
	Purpose  string `yaml:"purpose"`
	Kind     string `yaml:"kind"`
	Location string `yaml:"location,omitempty"`
	Format   string `yaml:"format,omitempty"`
	// Library is the media_type/name the list is limited to.
	Library      string `yaml:"library,omitempty"`
	Enabled      bool   `yaml:"enabled"`
	RefreshHours int64  `yaml:"refresh_hours,omitempty"`
}

// PortableLocation is a list's address without what could be a credential: user info and secret-looking parameters.
func PortableLocation(location string) string {
	parsed, err := url.Parse(location)
	if err != nil || parsed.Host == "" {
		return location
	}
	query, dropped := parsed.Query(), false
	for name := range query {
		lower := strings.ToLower(name)
		if slices.ContainsFunc([]string{"key", "token", "secret", "pass", "auth", "sig"}, func(word string) bool { return strings.Contains(lower, word) }) {
			query.Del(name)
			dropped = true
		}
	}
	if !dropped && parsed.User == nil {
		return location
	}
	parsed.User = nil
	if dropped {
		parsed.RawQuery = query.Encode()
	}
	return parsed.String()
}

// NameLists reads every list, past the snapshot: only the page and the refresh read them.
func (c *Cache) NameLists(ctx context.Context) ([]NameList, error) {
	rows, err := c.queries.ListNameLists(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: name lists: %w", err)
	}
	lists := make([]NameList, len(rows))
	for index, row := range rows {
		lists[index] = convertNameList(row)
	}
	return lists, nil
}

// NameList reads one list; ErrNotFound when there is none.
func (c *Cache) NameList(ctx context.Context, id int64) (NameList, error) {
	row, err := c.queries.GetNameList(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return NameList{}, fmt.Errorf("%w: name list %d", ErrNotFound, id)
	}
	if err != nil {
		return NameList{}, fmt.Errorf("settings: name list %d: %w", id, err)
	}
	return convertNameList(row), nil
}

// CreateNameList adds one list.
func (c *Cache) CreateNameList(ctx context.Context, request NameListRequest) (NameList, error) {
	if problems := ValidateNameList(request); len(problems) > 0 {
		return NameList{}, problems
	}
	var created settingsdb.NameList
	err := c.writeRows(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		var err error
		created, err = queries.CreateNameList(ctx, settingsdb.CreateNameListParams{
			Name: request.Name, Purpose: request.Purpose, Kind: request.Kind, Location: request.Location, Format: request.Format,
			CategoryID: request.CategoryID, Enabled: boolToInt(request.Enabled), RefreshHours: request.RefreshHours,
		})
		return err
	})
	if err != nil {
		return NameList{}, fmt.Errorf("settings: create name list: %w", err)
	}
	return convertNameList(created), nil
}

// UpdateNameList replaces what a person set of a list; the next refresh reads it anew.
func (c *Cache) UpdateNameList(ctx context.Context, id int64, request NameListRequest) (NameList, error) {
	current, err := c.NameList(ctx, id)
	if err != nil {
		return NameList{}, err
	}
	request.Purpose = current.Purpose
	if current.Kind == NameListDefault || current.Kind == NameListOwn {
		request = NameListRequest{Name: current.Name, Purpose: current.Purpose, Kind: current.Kind, Location: current.Location, Format: current.Format,
			CategoryID: current.CategoryID, Enabled: request.Enabled, RefreshHours: current.RefreshHours}
	} else if problems := ValidateNameList(request); len(problems) > 0 {
		return NameList{}, problems
	}
	var changed int64
	err = c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		var err error
		changed, err = queries.UpdateNameList(ctx, settingsdb.UpdateNameListParams{
			Name: request.Name, Kind: request.Kind, Location: request.Location, Format: request.Format,
			CategoryID: request.CategoryID, Enabled: boolToInt(request.Enabled), RefreshHours: request.RefreshHours, ID: id,
		})
		return err
	})
	if err != nil {
		return NameList{}, fmt.Errorf("settings: update name list %d: %w", id, err)
	}
	if changed == 0 {
		return NameList{}, fmt.Errorf("%w: name list %d", ErrNotFound, id)
	}
	return c.NameList(ctx, id)
}

// SetNameListState records what a refresh did.
func (c *Cache) SetNameListState(ctx context.Context, list NameList) error {
	err := c.writeRows(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.SetNameListState(ctx, settingsdb.SetNameListStateParams{
			Etag: list.ETag, CheckedAt: list.CheckedAt, LoadedAt: list.LoadedAt, Entries: list.Entries, ReportJson: list.ReportJSON, ID: list.ID,
		})
	})
	if err != nil {
		return fmt.Errorf("settings: state of name list %d: %w", list.ID, err)
	}
	return nil
}

// DeleteNameList removes the list; its names are removed by the caller, which holds library.db.
func (c *Cache) DeleteNameList(ctx context.Context, id int64) error {
	current, err := c.NameList(ctx, id)
	if err != nil {
		return err
	}
	if current.Kind == NameListDefault || current.Kind == NameListOwn {
		return ErrBuiltinList
	}
	var changed int64
	// Its block entries go with it (ON DELETE CASCADE), so the snapshot is rebuilt.
	err = c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		var err error
		changed, err = queries.DeleteNameList(ctx, id)
		return err
	})
	if err != nil {
		return fmt.Errorf("settings: delete name list %d: %w", id, err)
	}
	if changed == 0 {
		return fmt.Errorf("%w: name list %d", ErrNotFound, id)
	}
	return nil
}

func convertNameList(row settingsdb.NameList) NameList {
	return NameList{ID: row.ID, Name: row.Name, Purpose: row.Purpose, Kind: row.Kind, Location: row.Location, Format: row.Format, CategoryID: row.CategoryID,
		Enabled: row.Enabled == 1, RefreshHours: row.RefreshHours, ETag: row.Etag, CheckedAt: row.CheckedAt, LoadedAt: row.LoadedAt,
		Entries: row.Entries, ReportJSON: row.ReportJson}
}
