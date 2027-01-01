package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"strconv"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// Hunt is the planner's side of desired_item and hunt_queue (ADR-6, section 9).
type Hunt struct{ store *store.Store }

// NewHunt builds it over an open library store.
func NewHunt(opened *store.Store) Hunt { return Hunt{store: opened} }

// PlanInput is one desired item as the planner reads it.
type PlanInput struct {
	ID, CategoryID int64
	MediaRef       string
	Monitored      bool
	// SatisfactionKind is SET for a whole album or season, SINGLE for one track or episode.
	SatisfactionKind string
	State            string
	Generation       int64
	// ReleaseDate is the work's earliest street date, at whatever precision is stored.
	ReleaseDate                 string
	LastSearchedAt, SearchCount int64
	QueuedSince                 int64
	// AfterFailure is set once a download of the item failed.
	AfterFailure bool
	// ArrivedAt is when the item's oldest file arrived, the first that an upgrade may replace; RecentImports the item's imports since the window began.
	ArrivedAt, RecentImports int64
	// RSSSeenAt is when an RSS feed first showed a release decided for this item; zero when none did.
	RSSSeenAt int64
	// RatingAge is the youngest age the work's certification admits, -1 when it has none understood.
	RatingAge int64
}

// ImportsSince is when imports start counting against an item's upgrade limit: each library has its profile's window.
type ImportsSince struct {
	Default    int64
	ByCategory map[int64]int64
}

// PlanInputs pages through the dirty set, or with dirtyOnly false through every item, by id.
func (h Hunt) PlanInputs(ctx context.Context, dirtyOnly bool, afterID, pageSize int64, since ImportsSince) ([]PlanInput, error) {
	byCategory := make(map[string]int64, len(since.ByCategory))
	for id, at := range since.ByCategory {
		byCategory[strconv.FormatInt(id, 10)] = at
	}
	sinceJSON, err := json.Marshal(byCategory)
	if err != nil {
		return nil, fmt.Errorf("library: encode upgrade windows: %w", err)
	}
	rows, err := librarydb.New(h.store.Read()).ListPlanInputs(ctx, librarydb.ListPlanInputsParams{
		Kind: WorkDateStreet, DirtyOnly: boolToInt(dirtyOnly), AfterID: afterID, PageSize: pageSize,
		ImportsSince: since.Default, ImportsSinceByCategory: string(sinceJSON),
	})
	if err != nil {
		return nil, fmt.Errorf("library: list plan inputs: %w", err)
	}
	inputs := make([]PlanInput, len(rows))
	for index, row := range rows {
		inputs[index] = PlanInput{
			ID: row.ID, CategoryID: row.CategoryID, MediaRef: row.MediaRef, Monitored: row.Monitored == 1, SatisfactionKind: row.SatisfactionKind,
			State: row.State, Generation: row.Generation, ReleaseDate: row.ReleaseDate,
			LastSearchedAt: row.LastSearchedAt, SearchCount: row.SearchCount, QueuedSince: row.QueuedSince,
			AfterFailure: row.AfterFailure == 1, ArrivedAt: row.ArrivedAt, RecentImports: row.RecentImports, RSSSeenAt: row.RssSeenAt,
			RatingAge: row.RatingAge,
		}
	}
	return inputs, nil
}

// MaxItemID sizes the paced sweep.
func (h Hunt) MaxItemID(ctx context.Context) (int64, error) {
	maxID, err := librarydb.New(h.store.Read()).MaxDesiredItemID(ctx)
	if err != nil {
		return 0, fmt.Errorf("library: max desired item id: %w", err)
	}
	return maxID, nil
}

// PlannedHunt is one item's planned hunt_queue row, with the facts it was planned from.
type PlannedHunt struct {
	Input         PlanInput
	Class         string
	Priority      int64
	ReleaseDate   *int64
	EligibleAfter int64
	QueuedSince   int64
}

// ApplyPlan writes planned rows in bounded batches; an item changed since it was read keeps its
// dirty flag and hunt row for the next pass. Answers how many were applied.
func (h Hunt) ApplyPlan(ctx context.Context, planned []PlannedHunt, at int64) (int, error) {
	applied := 0
	err := store.WriteBatched(ctx, h.store, store.PrioBulk, insertChunk, planned,
		func(ctx context.Context, tx *sql.Tx, chunk []PlannedHunt) error {
			queries := librarydb.New(tx)
			for _, entry := range chunk {
				changed, err := queries.MarkDesiredItemPlannedIfUnchanged(ctx, librarydb.MarkDesiredItemPlannedIfUnchangedParams{
					LastPlannedAt: sql.NullInt64{Int64: at, Valid: true}, ID: entry.Input.ID,
					Generation: entry.Input.Generation, State: entry.Input.State, Monitored: boolToInt(entry.Input.Monitored),
				})
				if err != nil {
					return err
				}
				if changed == 0 {
					continue
				}
				if err := queries.UpsertPlannedHunt(ctx, librarydb.UpsertPlannedHuntParams{
					DesiredItemID: entry.Input.ID, Class: entry.Class, Priority: entry.Priority,
					ReleaseDate: nullInt64(entry.ReleaseDate), EligibleAfter: entry.EligibleAfter,
					QueuedSince: entry.QueuedSince,
				}); err != nil {
					return err
				}
				applied++
			}
			return nil
		})
	if err != nil {
		return applied, fmt.Errorf("library: apply plan: %w", err)
	}
	return applied, nil
}

// HuntMode is which order the hunt takes eligible items in (section 9.3).
type HuntMode string

// The hunt's modes; oldest_searched is the default.
const (
	HuntOldestSearched       HuntMode = "oldest_searched"
	HuntNewestSearched       HuntMode = "newest_searched"
	HuntOldestRelease        HuntMode = "oldest_release"
	HuntNewestRelease        HuntMode = "newest_release"
	HuntRandomOldestSearched HuntMode = "random_oldest_searched"
)

// HuntSelection is one draw from the hunt queue: a class, how it is ordered, and optionally a release-date range
// (Unix seconds, zero for no bound; an unknown date counts below ReleaseBefore).
type HuntSelection struct {
	Class                      string
	Mode                       HuntMode
	Now, Limit                 int64
	ReleaseFrom, ReleaseBefore int64
	// CategoryID narrows to one library; 0 is every library.
	CategoryID int64
}

// randomPool is how many times the limit random_oldest_searched draws from the oldest before choosing at random.
const randomPool = 10

// NextToHunt answers up to Limit eligible items of a class, most urgent first, in the mode's order.
// random_oldest_searched chooses at random among the oldest searched, never ORDER BY RANDOM() over the table.
func (h Hunt) NextToHunt(ctx context.Context, selection HuntSelection) ([]int64, error) {
	queries := librarydb.New(h.store.Read())
	limit := selection.Limit
	if selection.Mode == HuntRandomOldestSearched {
		limit *= randomPool
	}
	var ids []int64
	var err error
	switch selection.Mode {
	case HuntNewestSearched:
		var rows []librarydb.HuntQueue
		rows, err = queries.NextHuntByNewestSearched(ctx, librarydb.NextHuntByNewestSearchedParams{
			Class: selection.Class, Now: selection.Now, ReleaseFrom: selection.ReleaseFrom, ReleaseBefore: selection.ReleaseBefore, CategoryID: selection.CategoryID, PageSize: limit,
		})
		ids = huntIDs(rows)
	case HuntOldestRelease:
		var rows []librarydb.HuntQueue
		rows, err = queries.NextHuntByOldestRelease(ctx, librarydb.NextHuntByOldestReleaseParams{
			Class: selection.Class, Now: selection.Now, ReleaseFrom: selection.ReleaseFrom, ReleaseBefore: selection.ReleaseBefore, CategoryID: selection.CategoryID, PageSize: limit,
		})
		ids = huntIDs(rows)
	case HuntNewestRelease:
		var rows []librarydb.HuntQueue
		rows, err = queries.NextHuntByNewestRelease(ctx, librarydb.NextHuntByNewestReleaseParams{
			Class: selection.Class, Now: selection.Now, ReleaseFrom: selection.ReleaseFrom, ReleaseBefore: selection.ReleaseBefore, CategoryID: selection.CategoryID, PageSize: limit,
		})
		ids = huntIDs(rows)
	default:
		var rows []librarydb.HuntQueue
		rows, err = queries.NextHuntByOldestSearched(ctx, librarydb.NextHuntByOldestSearchedParams{
			Class: selection.Class, Now: selection.Now, ReleaseFrom: selection.ReleaseFrom, ReleaseBefore: selection.ReleaseBefore, CategoryID: selection.CategoryID, PageSize: limit,
		})
		ids = huntIDs(rows)
	}
	if err != nil {
		return nil, fmt.Errorf("library: next to hunt: %w", err)
	}
	if selection.Mode == HuntRandomOldestSearched {
		rand.Shuffle(len(ids), func(i, j int) { ids[i], ids[j] = ids[j], ids[i] })
		ids = ids[:min(len(ids), int(selection.Limit))]
	}
	return ids, nil
}

func huntIDs(rows []librarydb.HuntQueue) []int64 {
	ids := make([]int64, len(rows))
	for index, row := range rows {
		ids[index] = row.DesiredItemID
	}
	return ids
}

// Postpone keeps the hunt away from itemID until at.
func (h Hunt) Postpone(ctx context.Context, itemID, at int64) error {
	err := h.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		// "Never" is the planner's to lift when the item is wanted again, so it is not remembered as a postponement.
		if at == math.MaxInt64 {
			return queries.SetHuntEligibleAfter(ctx, librarydb.SetHuntEligibleAfterParams{EligibleAfter: at, DesiredItemID: itemID})
		}
		return queries.SetHuntPostponed(ctx, librarydb.SetHuntPostponedParams{PostponedUntil: at, DesiredItemID: itemID})
	})
	if err != nil {
		return fmt.Errorf("library: postpone hunt for item %d: %w", itemID, err)
	}
	return nil
}

// WantedAlbum is an album an RSS release could satisfy or better, with every name of the artists credited for it.
type WantedAlbum struct {
	ItemID  int64
	Artists []string
}

// WantedAlbums answers the monitored albums that are missing, incomplete or below their cutoff, in id order.
func (h Hunt) WantedAlbums(ctx context.Context) ([]WantedAlbum, error) {
	queries := librarydb.New(h.store.Read())
	rows, err := queries.ListWantedAlbumArtists(ctx)
	if err != nil {
		return nil, fmt.Errorf("library: wanted albums: %w", err)
	}
	aliasRows, err := queries.ListAliasesOfWantedAlbumArtists(ctx)
	if err != nil {
		return nil, fmt.Errorf("library: names of wanted albums' artists: %w", err)
	}
	aliases := map[int64][]string{}
	for _, row := range aliasRows {
		aliases[row.PersonID] = append(aliases[row.PersonID], row.Alias)
	}
	var albums []WantedAlbum
	for _, row := range rows {
		if len(albums) == 0 || albums[len(albums)-1].ItemID != row.ItemID {
			albums = append(albums, WantedAlbum{ItemID: row.ItemID})
		}
		album := &albums[len(albums)-1]
		album.Artists = append(append(album.Artists, row.Name), aliases[row.PersonID]...)
	}
	return albums, nil
}

// HuntEntry is one item's hunt_queue row, as its album page explains it (F2).
type HuntEntry struct {
	LastSearchedAt, EligibleAfter, SearchCount int64
	// ReleaseDate is the street date in Unix seconds, 0 when unknown.
	ReleaseDate  int64
	AfterFailure bool
}

// Entry answers itemID's hunt_queue row; found is false until the planner has seen the item.
func (h Hunt) Entry(ctx context.Context, itemID int64) (entry HuntEntry, found bool, err error) {
	row, err := librarydb.New(h.store.Read()).GetHuntEntry(ctx, itemID)
	if errors.Is(err, sql.ErrNoRows) {
		return HuntEntry{}, false, nil
	}
	if err != nil {
		return HuntEntry{}, false, fmt.Errorf("library: hunt entry %d: %w", itemID, err)
	}
	return HuntEntry{
		LastSearchedAt: row.LastSearchedAt, EligibleAfter: row.EligibleAfter, SearchCount: row.SearchCount,
		ReleaseDate: row.ReleaseDate.Int64, AfterFailure: row.AfterFailure == 1,
	}, true, nil
}

// Held reports whether a release for itemID waits for room in a download client (ADR-57).
func (h Hunt) Held(ctx context.Context, itemID int64) (bool, error) {
	count, err := librarydb.New(h.store.Read()).CountHeldForItem(ctx, itemID)
	if err != nil {
		return false, fmt.Errorf("library: held for item %d: %w", itemID, err)
	}
	return count > 0, nil
}
