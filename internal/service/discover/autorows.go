package discover

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/media"
)

// AutoRowType is what an addition of one row is recorded as.
func AutoRowType(id int64) string { return "auto:" + strconv.FormatInt(id, 10) }

// AutoRowPreview answers what a row, saved or not, would add now, and why the rest is held back; nothing is added.
func (s Service) AutoRowPreview(ctx context.Context, row settings.DiscoverAutoRow) ([]PreviewItem, error) {
	if s.AutoAdd == nil {
		return nil, nil
	}
	lib, category, _, _, err := s.rowLibrary(ctx, row.CategoryID)
	if err != nil {
		return nil, err
	}
	items, _, err := s.autoRowVerdicts(ctx, s.Config.Global(), lib, category, row, true)
	return items, err
}

// runAutoRows adds what each of the library's rows matches anew, within the row's own ceiling.
func (s Service) runAutoRows(ctx context.Context, global settings.DiscoverGlobal, lib settings.LibraryDiscover, category settings.Category) {
	if s.AutoAdd == nil {
		return
	}
	rows, err := s.Config.AutoRows(ctx)
	if err != nil {
		s.logger().WarnContext(ctx, "automatic rows", slog.Any("error", err))
		return
	}
	adder, ok := s.AutoAdd.Adders(category.MediaType)
	if !ok {
		return
	}
	lock := s.AutoAdd.lockOf(category.ID)
	lock.Lock()
	defer lock.Unlock()
	for _, row := range rows {
		if row.CategoryID != category.ID {
			continue
		}
		verdicts, addedToday, err := s.autoRowVerdicts(ctx, global, lib, category, row, false)
		if err != nil {
			s.logger().WarnContext(ctx, "automatic row", slog.Int64("row_id", row.ID), slog.Any("error", err))
			continue
		}
		s.addAdmitted(ctx, adder, category, verdicts, addedToday, row.PerDay, row.Search)
	}
}

// autoRowVerdicts reads the row and judges what it lists, in its own order, by the library's rules and the row's gates.
// A preview (capped) counts what it would add toward the ceiling; it also answers how many the row added in the last day.
func (s Service) autoRowVerdicts(ctx context.Context, global settings.DiscoverGlobal, lib settings.LibraryDiscover, category settings.Category,
	row settings.DiscoverAutoRow, capped bool) ([]PreviewItem, int64, error) {
	var filter media.RowFilter
	if err := json.Unmarshal([]byte(row.FilterJSON), &filter); err != nil {
		return nil, 0, fmt.Errorf("discover: row filter: %w", err)
	}
	read, err := s.ReadRow(ctx, category.ID, filter)
	if errors.Is(err, ErrRowNotOffered) {
		return nil, 0, err
	}
	if err != nil {
		return nil, 0, fmt.Errorf("discover: read the row: %w", err)
	}
	rules := s.rulesOf(global, lib, category)
	if filter.Language != "" {
		rules.OriginalLanguages = []string{filter.Language}
	}
	everAdded, err := s.AutoAdd.Pool.AutoAddedKeys(ctx, category.ID)
	if err != nil {
		return nil, 0, err
	}
	spent, err := s.AutoAdd.Pool.AutoAddedOfTypeSince(ctx, category.ID, AutoRowType(row.ID), s.Clock.Now().Add(-24*time.Hour).Unix())
	if err != nil {
		return nil, 0, err
	}
	gates := AutoAddGates{MinRating: row.MinRating, PerDay: row.PerDay}
	if !capped {
		gates.PerDay = 0
	}
	poolRow := PoolRowOf(read, filter)
	query := library.RecommendationQuery{CategoryIDs: []int64{category.ID}, MediaTypes: map[int64]string{category.ID: category.MediaType}, Row: &poolRow, Limit: autoAddCandidates}
	var out []PreviewItem
	addedToday := spent
	for page := 0; page < autoAddPages; page++ {
		items, err := s.AutoAdd.Pool.List(ctx, query)
		if err != nil {
			return nil, 0, err
		}
		for _, pooled := range items {
			item := media.Recommendation{
				Kind: pooled.Kind, Provider: pooled.Provider, ExternalID: pooled.ExternalID, Title: pooled.Title, Rating: pooled.Rating, Votes: pooled.Votes,
				Networks: pooled.Networks, Traits: media.Traits{Genres: pooled.Genres, OriginalLanguage: pooled.OriginalLanguage, Rating: pooled.Certification},
			}
			facts, _, err := s.Judge.FactsOf(ctx, category, item)
			if err != nil {
				return nil, 0, err
			}
			decision := Admit(item, rules, facts)
			// A minimum rating asks for one: an item without is held back by it.
			auto := AutoAdmit(item, gates, AutoAddFacts{
				HasRating: row.MinRating > 0, VotesUnknown: true,
				AddedBefore: everAdded[library.AutoAddKey(pooled.Kind, pooled.Provider, pooled.ExternalID)], AddedToday: addedToday,
			})
			decision.Rejections = append(decision.Rejections, auto.Rejections...)
			decision.Admitted = len(decision.Rejections) == 0
			if decision.Admitted {
				addedToday++
			}
			out = append(out, PreviewItem{Item: pooled, Type: AutoRowType(row.ID), Decision: decision})
		}
		if len(items) < autoAddCandidates {
			break
		}
		last := items[len(items)-1]
		query.After = &library.RecommendationCursor{Rank: last.Rank, ID: last.ID}
	}
	return out, spent, nil
}
