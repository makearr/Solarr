package music

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"

	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// SearchCategoryJobType is the registered type of a per-category candidate
// search run (the "search now" action on a category, todo 5.2's own trigger
// scope).
const SearchCategoryJobType = jobs.Type("music.search_category")

// SearchCategoryDefinition is background, mutating, retried once, since a whole category re-search is too costly to retry aggressively.
var SearchCategoryDefinition = jobs.Definition{
	Name: "Searching wanted albums",
	Type: SearchCategoryJobType, Pool: jobs.PoolMetadata, Mutating: true, MaxAttempts: 2,
}

// SearchCategoryActionKey deduplicates concurrent runs per category, so a second "search now" click enqueues nothing.
func SearchCategoryActionKey(categoryID int64) string {
	return fmt.Sprintf("%s:%d", SearchCategoryJobType, categoryID)
}

// SearchCategoryPayload is what one run carries: which category to search, and optionally which
// artist in it (the artist page's "search all missing").
type SearchCategoryPayload struct {
	CategoryID int64 `json:"category_id"`
	PersonID   int64 `json:"person_id,omitempty"`
	// ItemIDs searches exactly these albums: the Wanted page's "search this page".
	ItemIDs []int64 `json:"item_ids,omitempty"`
	// CutoffUnmet searches the albums below their library's cutoff instead of the missing ones.
	CutoffUnmet bool `json:"cutoff_unmet,omitempty"`
}

// EnqueueSearchCategory submits one category's own search run.
func EnqueueSearchCategory(ctx context.Context, queue *jobs.Queue, priority jobs.Priority, categoryID int64) (jobs.EnqueueResult, error) {
	return enqueueSearch(ctx, queue, priority, SearchCategoryPayload{CategoryID: categoryID}, SearchCategoryActionKey(categoryID))
}

// EnqueueSearchCutoffUnmet searches every monitored album of one library that falls short of its cutoff.
func EnqueueSearchCutoffUnmet(ctx context.Context, queue *jobs.Queue, priority jobs.Priority, categoryID int64) (jobs.EnqueueResult, error) {
	return enqueueSearch(ctx, queue, priority, SearchCategoryPayload{CategoryID: categoryID, CutoffUnmet: true},
		fmt.Sprintf("%s:%d:cutoff", SearchCategoryJobType, categoryID))
}

// EnqueueSearchItems searches exactly these albums of one library, one after another.
func EnqueueSearchItems(ctx context.Context, queue *jobs.Queue, priority jobs.Priority, categoryID int64, itemIDs []int64) (jobs.EnqueueResult, error) {
	return enqueueSearch(ctx, queue, priority, SearchCategoryPayload{CategoryID: categoryID, ItemIDs: itemIDs},
		fmt.Sprintf("%s:%d:items:%s", SearchCategoryJobType, categoryID, itemsKey(itemIDs)))
}

// EnqueueSearchArtist searches one artist's missing albums; zero categoryID means every library.
func EnqueueSearchArtist(ctx context.Context, queue *jobs.Queue, priority jobs.Priority, categoryID, personID int64) (jobs.EnqueueResult, error) {
	return enqueueSearch(ctx, queue, priority, SearchCategoryPayload{CategoryID: categoryID, PersonID: personID},
		fmt.Sprintf("%s:%d:person:%d", SearchCategoryJobType, categoryID, personID))
}

// itemsKey names a set of items for an action key: a bulk search over thousands of albums must not make a key of its own size.
func itemsKey(itemIDs []int64) string {
	sorted := slices.Clone(itemIDs)
	slices.Sort(sorted)
	sum := sha256.New()
	for _, id := range sorted {
		sum.Write(strconv.AppendInt(nil, id, 10))
		sum.Write([]byte{','})
	}
	return hex.EncodeToString(sum.Sum(nil)[:12])
}

func enqueueSearch(ctx context.Context, queue *jobs.Queue, priority jobs.Priority, payload SearchCategoryPayload, actionKey string) (jobs.EnqueueResult, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return jobs.EnqueueResult{}, fmt.Errorf("music: encode search category payload: %w", err)
	}
	return queue.Enqueue(ctx, jobs.Request{
		Type: SearchCategoryJobType, ActionKey: actionKey,
		Priority: priority, Payload: data, CategoryID: payload.CategoryID,
	})
}

// searchCategoryPageSize bounds one page of IncompleteItems so a large category is walked in bounded batches.
const searchCategoryPageSize = 50

// IndexerSource resolves enabled indexers fresh each run, since settings can change between runs.
type IndexerSource func(ctx context.Context) ([]IndexerConn, error)

// SearchCategoryJob runs SearchItem over every monitored incomplete album item; track-level items are skipped, not failed, and one item failing does not stop the rest.
type SearchCategoryJob struct {
	grab     Grab
	indexers IndexerSource
	clock    clock.Clock
	logger   *slog.Logger
}

// SearchCategoryConfig is what a SearchCategoryJob needs. Every field is
// required except Logger.
type SearchCategoryConfig struct {
	// Grab sends each album's best release, as Lidarr's "Search all" does (2026-09-25).
	Grab     Grab
	Indexers IndexerSource
	Clock    clock.Clock
	Logger   *slog.Logger
}

// NewSearchCategoryJob builds the handler.
func NewSearchCategoryJob(config SearchCategoryConfig) *SearchCategoryJob {
	logger := config.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &SearchCategoryJob{grab: config.Grab, indexers: config.Indexers, clock: config.Clock, logger: logger}
}

// Run walks each monitored MISSING/PARTIAL item once; results are read through Candidates.ListDecisionsForItem and the log carries only a summary.
func (j *SearchCategoryJob) Run(ctx context.Context, job jobs.Job) error {
	var payload SearchCategoryPayload
	if err := json.Unmarshal(job.Payload, &payload); err != nil {
		return jobs.Terminalf("search_category.payload", string(job.Type), err)
	}

	indexers, err := j.indexers(ctx)
	if err != nil {
		return fmt.Errorf("music: search category %d: indexers: %w", payload.CategoryID, err)
	}
	if len(indexers) == 0 {
		j.logger.Warn("music: search category: no enabled indexers configured, only paired instances are asked", "category_id", payload.CategoryID)
	}

	tally := searchTally{progress: job.Progress}
	if len(payload.ItemIDs) > 0 {
		job.Progress.SetTotal(int64(len(payload.ItemIDs)))
		for _, itemID := range payload.ItemIDs {
			if err := ctx.Err(); err != nil {
				return err
			}
			j.grabOne(ctx, payload.CategoryID, itemID, indexers, &tally)
		}
	} else if err := j.grabIncomplete(ctx, payload, indexers, &tally); err != nil {
		return err
	}

	j.logger.Info("music: search category: done", "category_id", payload.CategoryID,
		"searched", tally.searched, "found", tally.found, "sent", tally.sent, "skipped", tally.skipped,
		"failed", tally.failed)
	return nil
}

// searchTally is what one run did, for its log line.
type searchTally struct {
	searched, found, sent, skipped, failed int
	// progress counts albums searched for the status bar.
	progress *jobs.Progress
}

func (j *SearchCategoryJob) grabIncomplete(
	ctx context.Context, payload SearchCategoryPayload, indexers []IndexerConn, tally *searchTally,
) error {
	afterID := int64(0)
	for {
		var items []library.IncompleteItem
		var err error
		if payload.CutoffUnmet {
			items, err = j.grab.Search.Desired.UpgradableItems(ctx, payload.CategoryID, afterID, searchCategoryPageSize)
		} else {
			items, err = j.grab.Search.Desired.IncompleteItems(ctx, payload.CategoryID, payload.PersonID, afterID, searchCategoryPageSize, j.wantedVideos())
		}
		if err != nil {
			return fmt.Errorf("music: search category %d: list items: %w", payload.CategoryID, err)
		}
		for _, item := range items {
			afterID = item.ID
			if err := ctx.Err(); err != nil {
				return err
			}
			j.grabOne(ctx, payload.CategoryID, item.ID, indexers, tally)
		}
		if len(items) < searchCategoryPageSize {
			return nil
		}
	}
}

// wantedVideos is the video works the walk includes, none while settings are not wired.
func (j *SearchCategoryJob) wantedVideos() library.WantedVideos {
	if j.grab.Search.Settings == nil {
		return library.WantedVideos{}
	}
	return WantedVideosOf(j.grab.Search.Settings.Snapshot())
}

func (j *SearchCategoryJob) grabOne(
	ctx context.Context, categoryID, itemID int64, indexers []IndexerConn, tally *searchTally,
) {
	// Only a person starts this job, so nothing holds its upgrades back.
	result, err := j.grab.SearchAndSend(judge.AskedFor(ctx), itemID, indexers, GrabAutomatic, j.clock.Now())
	tally.progress.Add(1)
	switch {
	case errors.Is(err, ErrTrackSearchNotSupported), result.AlreadyInFlight:
		tally.skipped++
	case err != nil:
		tally.failed++
		j.logger.Warn("music: search category: item failed", "category_id", categoryID, "item_id", itemID, "error", err)
	default:
		tally.searched++
		if result.Search.TierUsed != nil {
			tally.found++
		}
		if result.Sent != nil {
			tally.sent++
		}
		if len(result.Refusals) > 0 {
			j.logger.Info("music: search category: releases refused", "item_id", itemID, "refused", result.Refusals)
		}
	}
}
