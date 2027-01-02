package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/identify/samework"
)

// duplicateRows is how many works one transaction of the duplicate pass writes.
const duplicateRows = 200

// DoubledWork is a pair found to be one work or perhaps one: WorkID would be folded into IntoWorkID.
type DoubledWork struct {
	WorkID, IntoWorkID int64
	// Version says they are two packagings of one work.
	Version bool
	Reasons []samework.Reason
}

// ComparedMerge is a suggested merge as it is listed for a person.
type ComparedMerge struct {
	DoubledWork
	Title, IntoTitle       string
	LeadName, IntoLeadName string
	Year, IntoYear         int64
	Files, IntoFiles       int64
	Score                  int64
}

// SuggestionFilter narrows the suggested merges to one media type and, when set, one library and one reason.
type SuggestionFilter struct {
	MediaType  string
	CategoryID int64
	Reason     string
}

// SuggestionCursor is the last suggestion of a page; the zero value starts at the strongest.
type SuggestionCursor struct{ Score, WorkID int64 }

// WorksToIndex lists works of the media types whose names are missing or old.
func (i Identity) WorksToIndex(ctx context.Context, mediaTypes []string, limit int) ([]int64, error) {
	list, err := json.Marshal(mediaTypes)
	if err != nil {
		return nil, fmt.Errorf("library: media types: %w", err)
	}
	now := i.store.Now().Unix()
	ids, err := librarydb.New(i.store.Read()).ListWorksToIndexForDuplicates(ctx, librarydb.ListWorksToIndexForDuplicatesParams{
		MediaTypes: string(list), WeekAgo: now - 7*24*3600, DayAgo: now - 24*3600, HourAgo: now - 3600, PageSize: int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("library: works to compare: %w", err)
	}
	return ids, nil
}

// IndexWorks writes the names each of ids is looked up by.
func (i Identity) IndexWorks(ctx context.Context, ids []int64) error {
	for chunk := range slices.Chunk(ids, duplicateRows) {
		works, err := i.DuplicateWorks(ctx, chunk)
		if err != nil {
			return err
		}
		now := i.store.Now().Unix()
		err = i.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			queries := librarydb.New(tx)
			for _, work := range works {
				if err := queries.DeleteWorkTitleKeys(ctx, work.ID); err != nil {
					return err
				}
				strong, weak, base := samework.Keys(work.Title, work.MakerNames)
				for index, key := range []string{strong, weak, base} {
					if key == "" {
						continue
					}
					row := librarydb.AddWorkTitleKeyParams{MediaType: work.MediaType, Key: key, WorkID: work.ID}
					if index == 0 {
						row.Strong = 1
					}
					if err := queries.AddWorkTitleKey(ctx, row); err != nil {
						return err
					}
				}
				if err := queries.SetWorkDuplicateIndexed(ctx, librarydb.SetWorkDuplicateIndexedParams{WorkID: work.ID, IndexedAt: now}); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return fmt.Errorf("library: index work names: %w", err)
		}
	}
	return nil
}

// WorksToJudge lists indexed works not yet compared.
func (i Identity) WorksToJudge(ctx context.Context, limit int) ([]int64, error) {
	ids, err := librarydb.New(i.store.Read()).ListWorksToJudgeForDuplicates(ctx, int64(limit))
	if err != nil {
		return nil, fmt.Errorf("library: works to judge: %w", err)
	}
	return ids, nil
}

// manyOfOneTitle is where a title is too common to compare its works at all.
const manyOfOneTitle = 50

// SameTitled lists the other works sharing a name with workID and how many works carry its own title.
func (i Identity) SameTitled(ctx context.Context, workID int64, mediaType string) (others []int64, group int, err error) {
	queries := librarydb.New(i.store.Read())
	keys, err := queries.ListWorkTitleKeys(ctx, workID)
	if err != nil {
		return nil, 0, fmt.Errorf("library: names of work %d: %w", workID, err)
	}
	for _, key := range keys {
		count, err := queries.CountWorksWithTitleKey(ctx, librarydb.CountWorksWithTitleKeyParams{MediaType: mediaType, Key: key.Key})
		if err != nil {
			return nil, 0, fmt.Errorf("library: count a title: %w", err)
		}
		if key.Strong == 1 {
			group = int(count)
		}
		if count > manyOfOneTitle {
			continue
		}
		ids, err := queries.ListWorksWithTitleKey(ctx, librarydb.ListWorksWithTitleKeyParams{MediaType: mediaType, Key: key.Key, Limit: manyOfOneTitle})
		if err != nil {
			return nil, 0, fmt.Errorf("library: works of a title: %w", err)
		}
		for _, id := range ids {
			if id != workID && !slices.Contains(others, id) {
				others = append(others, id)
			}
		}
	}
	return others, group, nil
}

// SetJudged records a work compared, replacing what comparing it had suggested before.
func (i Identity) SetJudged(ctx context.Context, workID int64, suggested []DoubledWork) error {
	now := i.store.Now().Unix()
	err := i.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if err := queries.DeleteComparedMergeSuggestion(ctx, workID); err != nil {
			return err
		}
		for _, candidate := range suggested {
			kind := "weak"
			if candidate.Version {
				kind = "version"
			}
			reasons := make([]string, len(candidate.Reasons))
			for index, reason := range candidate.Reasons {
				reasons[index] = string(reason)
			}
			if err := queries.SetComparedMergeSuggestion(ctx, librarydb.SetComparedMergeSuggestionParams{
				WorkID: candidate.WorkID, IntoWorkID: candidate.IntoWorkID, FoundAt: now, Kind: kind, Reason: strings.Join(reasons, ","),
				Score: int64(samework.Strength(candidate.Reasons)),
			}); err != nil {
				return err
			}
		}
		return queries.SetWorkDuplicateJudged(ctx, librarydb.SetWorkDuplicateJudgedParams{JudgedAt: now, WorkID: workID})
	})
	if err != nil {
		return fmt.Errorf("library: record work %d compared: %w", workID, err)
	}
	return nil
}

// Recheck has a work compared again on the next pass, as after a refresh brought new facts.
func (i Identity) Recheck(ctx context.Context, workID int64) error {
	err := i.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).ForgetWorkDuplicateCheck(ctx, workID)
	})
	if err != nil {
		return fmt.Errorf("library: recheck work %d: %w", workID, err)
	}
	return nil
}

// MergeRefused says a person said the two works are two.
func (i Identity) MergeRefused(ctx context.Context, first, second int64) (bool, error) {
	refused, err := librarydb.New(i.store.Read()).IsWorkMergeRefused(ctx, librarydb.IsWorkMergeRefusedParams{
		LowID: min(first, second), HighID: max(first, second),
	})
	if err != nil {
		return false, fmt.Errorf("library: refused merge of %d and %d: %w", first, second, err)
	}
	return refused == 1, nil
}

// RefuseMerge remembers the two works are two and withdraws any suggestion between them.
func (i Identity) RefuseMerge(ctx context.Context, first, second int64) error {
	err := i.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		return refuseMerge(ctx, librarydb.New(tx), first, second, i.store.Now().Unix())
	})
	if err != nil {
		return fmt.Errorf("library: refuse merging %d and %d: %w", first, second, err)
	}
	return nil
}

func carryRefusals(ctx context.Context, queries *librarydb.Queries, dropID, keepID, now int64) error {
	others, err := queries.ListWorkMergeRefusals(ctx, dropID)
	if err != nil {
		return err
	}
	for _, other := range others {
		if other == keepID {
			continue
		}
		if err := refuseMerge(ctx, queries, keepID, other, now); err != nil {
			return err
		}
	}
	return nil
}

func refuseMerge(ctx context.Context, queries *librarydb.Queries, first, second, now int64) error {
	if err := queries.RefuseWorkMerge(ctx, librarydb.RefuseWorkMergeParams{
		LowID: min(first, second), HighID: max(first, second), RefusedAt: now,
	}); err != nil {
		return err
	}
	return queries.DeleteMergeSuggestionBetween(ctx, librarydb.DeleteMergeSuggestionBetweenParams{FirstID: first, SecondID: second})
}

// MergeSuggestions pages the suggested merges the filter admits, strongest first, and counts them all.
func (i Identity) MergeSuggestions(ctx context.Context, filter SuggestionFilter, after SuggestionCursor, limit int) ([]ComparedMerge, int64, error) {
	queries := librarydb.New(i.store.Read())
	if after == (SuggestionCursor{}) {
		after.Score = math.MaxInt32
	}
	rows, err := queries.ListMergeSuggestions(ctx, librarydb.ListMergeSuggestionsParams{
		MediaType: filter.MediaType, CategoryID: filter.CategoryID, Reason: filter.Reason,
		AfterScore: after.Score, AfterID: after.WorkID, PageSize: int64(limit),
	})
	if err != nil {
		return nil, 0, fmt.Errorf("library: merge suggestions: %w", err)
	}
	total, err := queries.CountMergeSuggestions(ctx, librarydb.CountMergeSuggestionsParams{
		MediaType: filter.MediaType, CategoryID: filter.CategoryID, Reason: filter.Reason,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("library: count merge suggestions: %w", err)
	}
	out := make([]ComparedMerge, len(rows))
	for index, row := range rows {
		out[index] = ComparedMerge{
			DoubledWork: DoubledWork{WorkID: row.WorkID, IntoWorkID: row.IntoWorkID, Version: row.Kind == "version"},
			Title:       row.Title, IntoTitle: row.IntoTitle, LeadName: row.LeadName, IntoLeadName: row.IntoLeadName,
			Year: row.Year, IntoYear: row.IntoYear, Files: row.Files, IntoFiles: row.IntoFiles, Score: row.Score,
		}
		for _, reason := range strings.Split(row.Reason, ",") {
			if reason != "" {
				out[index].Reasons = append(out[index].Reasons, samework.Reason(reason))
			}
		}
	}
	return out, total, nil
}
