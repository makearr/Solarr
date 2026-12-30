package settings

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/db/store/gen/settingsdb"
	"github.com/makearr/Solarr/internal/platform/config"
)

// DownloadFolder is one upstream-download destination (todo 4.18), watched for imports.
type DownloadFolder struct {
	ID         int64
	Path       string
	Label      string
	CategoryID *int64
	// Readable is probed once at creation by the caller (apiserver owns the filesystem check) and nothing refreshes it afterwards.
	Readable       bool
	ReadableReason string
	// Watch imports each settled entry once (2026-09-19 review).
	Watch bool
	// TransferLadder is the folder's own order; nil means the Import screen's.
	TransferLadder []string
	// BestMatch routes each item to the library it fits instead of CategoryID.
	BestMatch bool
	// AddUnknown overrides the Add unknown items setting; nil follows it.
	AddUnknown *bool
	// Monitor is what an item this folder adds is monitored for: none, all, future or library (the library's choice).
	Monitor string
}

// DownloadFolderRequest is what CreateDownloadFolder accepts.
type DownloadFolderRequest struct {
	Path           string
	Label          string
	CategoryID     *int64
	Readable       bool
	ReadableReason string
	Watch          bool
	TransferLadder []string
	BestMatch      bool
	AddUnknown     *bool
	Monitor        string
}

// DownloadFolderUpdate is what UpdateDownloadFolder changes; path and readability are fixed.
type DownloadFolderUpdate struct {
	Label          string
	CategoryID     *int64
	Watch          bool
	TransferLadder []string
	BestMatch      bool
	AddUnknown     *bool
	Monitor        string
}

// The monitoring an import folder can give the items it adds.
var downloadFolderMonitors = []string{"none", "all", "future", "library"}

func validateMonitor(monitor string) config.Problems {
	if monitor == "" || slices.Contains(downloadFolderMonitors, monitor) {
		return nil
	}
	return config.Problems{{Path: "monitor", Expectation: "one of " + strings.Join(downloadFolderMonitors, ", ")}}
}

func validateDownloadFolder(request DownloadFolderRequest) config.Problems {
	var problems config.Problems
	if strings.TrimSpace(request.Path) == "" {
		problems = append(problems, config.Problem{Path: "path", Expectation: "not empty"})
	}
	if request.TransferLadder != nil {
		problems = append(problems, validateImportTransferLadder(request.TransferLadder)...)
	}
	problems = append(problems, validateMonitor(request.Monitor)...)
	return append(problems, validateWatchedFolder(request.Watch, request.BestMatch, request.CategoryID)...)
}

// validateWatchedFolder refuses watching a folder that neither names a library nor asks for Best match.
func validateWatchedFolder(watch, bestMatch bool, categoryID *int64) config.Problems {
	if !watch || bestMatch || categoryID != nil {
		return nil
	}
	return config.Problems{{Path: "category_id", Expectation: "a library, or Best match: a watched folder imports into one of the two"}}
}

// encodeLadder stores nil as NULL, meaning the Import screen's order.
func encodeLadder(ladder []string) (sql.NullString, error) {
	if ladder == nil {
		return sql.NullString{}, nil
	}
	encoded, err := json.Marshal(ladder)
	if err != nil {
		return sql.NullString{}, err
	}
	return sql.NullString{String: string(encoded), Valid: true}, nil
}

// DownloadFolders reads every configured download folder. Deliberately
// bypasses the snapshot, the same as ImportLists -- nothing else in this
// process reads one yet, so there is no reader to keep consistent.
func (c *Cache) DownloadFolders(ctx context.Context) ([]DownloadFolder, error) {
	rows, err := c.queries.ListDownloadFolders(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: list download folders: %w", err)
	}
	folders := make([]DownloadFolder, len(rows))
	for index, row := range rows {
		folders[index] = convertDownloadFolder(row)
	}
	return folders, nil
}

// GetDownloadFolder answers one download folder by id. A missing id surfaces
// sql.ErrNoRows, wrapped.
func (c *Cache) GetDownloadFolder(ctx context.Context, id int64) (DownloadFolder, error) {
	row, err := c.queries.GetDownloadFolder(ctx, id)
	if err != nil {
		return DownloadFolder{}, fmt.Errorf("settings: get download folder %d: %w", id, err)
	}
	return convertDownloadFolder(row), nil
}

// CreateDownloadFolder adds one download folder. A given category_id must
// already exist, the same check CreateImportList makes.
func (c *Cache) CreateDownloadFolder(ctx context.Context, request DownloadFolderRequest) (DownloadFolder, error) {
	if request.CategoryID != nil {
		if _, found := c.Snapshot().Category(*request.CategoryID); !found {
			return DownloadFolder{}, fmt.Errorf("%w: category %d", ErrNotFound, *request.CategoryID)
		}
	}
	if problems := validateDownloadFolder(request); len(problems) > 0 {
		return DownloadFolder{}, problems
	}

	ladder, err := encodeLadder(request.TransferLadder)
	if err != nil {
		return DownloadFolder{}, err
	}
	var created settingsdb.DownloadFolder
	err = c.writeRows(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		var err error
		created, err = queries.CreateDownloadFolder(ctx, settingsdb.CreateDownloadFolderParams{
			Path: request.Path, Label: sql.NullString{String: request.Label, Valid: request.Label != ""},
			CategoryID: nullInt64(request.CategoryID), Readable: boolToInt(request.Readable),
			ReadableReason: sql.NullString{String: request.ReadableReason, Valid: request.ReadableReason != ""},
			Watch:          boolToInt(request.Watch), TransferLadder: ladder,
			BestMatch: boolToInt(request.BestMatch), AddUnknown: optionalBool(request.AddUnknown), Monitor: cmp.Or(request.Monitor, "none"),
		})
		return err
	})
	if err != nil {
		return DownloadFolder{}, fmt.Errorf("settings: create download folder: %w", err)
	}
	return convertDownloadFolder(created), nil
}

// UpdateDownloadFolder changes a folder's label, library hint, watching and transfer order.
func (c *Cache) UpdateDownloadFolder(ctx context.Context, id int64, update DownloadFolderUpdate) (DownloadFolder, error) {
	if update.CategoryID != nil {
		if _, found := c.Snapshot().Category(*update.CategoryID); !found {
			return DownloadFolder{}, fmt.Errorf("%w: category %d", ErrNotFound, *update.CategoryID)
		}
	}
	if update.TransferLadder != nil {
		if problems := validateImportTransferLadder(update.TransferLadder); len(problems) > 0 {
			return DownloadFolder{}, problems
		}
	}
	problems := append(validateMonitor(update.Monitor), validateWatchedFolder(update.Watch, update.BestMatch, update.CategoryID)...)
	if len(problems) > 0 {
		return DownloadFolder{}, problems
	}
	if _, err := c.GetDownloadFolder(ctx, id); err != nil {
		return DownloadFolder{}, err
	}
	ladder, err := encodeLadder(update.TransferLadder)
	if err != nil {
		return DownloadFolder{}, err
	}
	err = c.writeRows(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.UpdateDownloadFolder(ctx, settingsdb.UpdateDownloadFolderParams{
			Label: sql.NullString{String: update.Label, Valid: update.Label != ""}, CategoryID: nullInt64(update.CategoryID),
			Watch: boolToInt(update.Watch), TransferLadder: ladder, ID: id,
			BestMatch: boolToInt(update.BestMatch), AddUnknown: optionalBool(update.AddUnknown), Monitor: cmp.Or(update.Monitor, "none"),
		})
	})
	if err != nil {
		return DownloadFolder{}, fmt.Errorf("settings: update download folder %d: %w", id, err)
	}
	return c.GetDownloadFolder(ctx, id)
}

// DeleteDownloadFolder removes one download folder. Deleting one that does
// not exist is not an error -- DELETE already answers "gone" either way.
func (c *Cache) DeleteDownloadFolder(ctx context.Context, id int64) error {
	err := c.writeRows(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.DeleteDownloadFolder(ctx, id)
	})
	if err != nil {
		return fmt.Errorf("settings: delete download folder %d: %w", id, err)
	}
	return nil
}

// optionalBool stores nil as NULL, which follows the setting.
func optionalBool(value *bool) sql.NullInt64 {
	if value == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: boolToInt(*value), Valid: true}
}

func convertDownloadFolder(row settingsdb.DownloadFolder) DownloadFolder {
	folder := DownloadFolder{
		ID: row.ID, Path: row.Path, Label: row.Label.String, CategoryID: nullInt64Ptr(row.CategoryID),
		Readable: row.Readable != 0, ReadableReason: row.ReadableReason.String, Watch: row.Watch != 0,
		BestMatch: row.BestMatch != 0, Monitor: row.Monitor, AddUnknown: nullBool(row.AddUnknown),
	}
	// A stored order that no longer decodes falls back to the Import screen's, never to nothing.
	if row.TransferLadder.Valid {
		var ladder []string
		if json.Unmarshal([]byte(row.TransferLadder.String), &ladder) == nil {
			folder.TransferLadder = ladder
		}
	}
	return folder
}
