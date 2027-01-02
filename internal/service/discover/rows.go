package discover

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/media"
)

// RowPrefix marks the lists of own rows in the pool.
const RowPrefix = "row:"

const (
	// rowAmount is how many items one source keeps for an own row, and rowFresh how long they are shown before it is asked again.
	rowAmount = 60
	rowFresh  = 12 * time.Hour
	rowRetry  = 5 * time.Minute
	// rowKept is how long a row nobody opens stays in the pool.
	rowKept = 14 * 24 * time.Hour
)

var (
	// ErrRowNotOffered is a filter no source of the library's type can answer.
	ErrRowNotOffered = errors.New("discover: no source of this library can answer that row")
	// ErrRowLibrary is a library that has recommendations off or no feeds.
	ErrRowLibrary = errors.New("discover: the library has no recommendations")
)

// RowRead says how to list an own row from the pool once its sources were read.
type RowRead struct {
	// List is the row's feed in the pool.
	List string
	// MatchPool says that whatever the pool already holds and matches belongs to the row as well.
	MatchPool bool
}

// PoolRowOf is how the pool lists a filter once its sources were read.
func PoolRowOf(read RowRead, filter media.RowFilter) library.PoolRow {
	return library.PoolRow{
		List: read.List, MatchPool: read.MatchPool, Genre: filter.Genre, Language: filter.Language, Order: filter.Sort,
		YearFrom: int64(filter.YearFrom), YearTo: int64(filter.YearTo), MinRating: filter.MinRating, MinVotes: filter.MinVotes, MaxVotes: filter.MaxVotes,
	}
}

// RowKey is the pool's name for a filter: the same filter is the same list, for every person asking.
func RowKey(filter media.RowFilter) string {
	raw, _ := json.Marshal(filter)
	sum := sha256.Sum256(raw)
	return RowPrefix + hex.EncodeToString(sum[:8])
}

// rowLibrary is a library that has recommendations on, its module and the feeds usable now.
func (s Service) rowLibrary(ctx context.Context, categoryID int64) (settings.LibraryDiscover, settings.Category, media.Recommending, []media.RecommendationFeed, error) {
	libraries, err := s.Config.Libraries(ctx)
	if err != nil {
		return settings.LibraryDiscover{}, settings.Category{}, nil, nil, fmt.Errorf("discover: read the library settings: %w", err)
	}
	category, found := s.Config.Category(categoryID)
	index := slices.IndexFunc(libraries, func(one settings.LibraryDiscover) bool { return one.CategoryID == categoryID && one.Enabled })
	if !found || index < 0 {
		return settings.LibraryDiscover{}, settings.Category{}, nil, nil, ErrRowLibrary
	}
	module, ok := s.Sources.Feeds(category.MediaType)
	if !ok {
		return libraries[index], category, nil, nil, nil
	}
	return libraries[index], category, module, s.usableFeeds(ctx, module, category.ID), nil
}

// RowFields are the fields an own row of the library can use: what the pool narrows by, and what its sources answer.
func (s Service) RowFields(ctx context.Context, categoryID int64) (media.RowField, error) {
	_, _, _, usable, err := s.rowLibrary(ctx, categoryID)
	if err != nil {
		return 0, err
	}
	fields := media.PoolRowFields
	for _, feed := range usable {
		if feed.Type == media.RecommendFiltered {
			fields |= feed.Fields
		}
	}
	return fields, nil
}

// RowIDs is the provider whose ids the library's sources take for a person or a similar title; "" when none does.
func (s Service) RowIDs(ctx context.Context, categoryID int64, field media.RowField) (string, error) {
	_, _, _, usable, err := s.rowLibrary(ctx, categoryID)
	if err != nil {
		return "", err
	}
	for _, feed := range usable {
		if feed.Type == media.RecommendFiltered && feed.Fields&field != 0 {
			if field == media.RowPerson {
				return feed.PersonIDs, nil
			}
			if field == media.RowNetwork {
				return feed.NetworkIDs, nil
			}
			return feed.TitleIDs, nil
		}
	}
	return "", nil
}

// RowOptions names the choices of a field only a source knows.
func (s Service) RowOptions(ctx context.Context, categoryID int64, field media.RowField, query, region string) ([]media.RowOption, error) {
	_, _, module, _, err := s.rowLibrary(ctx, categoryID)
	if err != nil {
		return nil, err
	}
	options, ok := module.(media.RowOptioning)
	if !ok {
		return nil, nil
	}
	return options.RowOptions(ctx, categoryID, field, query, region)
}

// ReadRow brings the pool up to date for one own row of a library: every source that can answer the whole filter is read,
// unless it was within rowFresh.
func (s Service) ReadRow(ctx context.Context, categoryID int64, filter media.RowFilter) (RowRead, error) {
	lib, category, module, usable, err := s.rowLibrary(ctx, categoryID)
	if err != nil {
		return RowRead{}, err
	}
	fields := filter.Fields()
	// What TMDB recommends beside a title takes no other filter.
	if filter.Similar != "" && fields != media.RowSimilar {
		return RowRead{}, ErrRowNotOffered
	}
	var feeds []media.RecommendationFeed
	for _, feed := range usable {
		if feed.Type == media.RecommendFiltered && fields&^feed.Fields == 0 && (feed.Kind == "" || !slices.Contains(lib.DisabledKinds, feed.Kind)) {
			feeds = append(feeds, feed)
		}
	}
	out := RowRead{List: RowKey(filter), MatchPool: fields&^media.PoolRowFields == 0}
	if len(feeds) == 0 && !out.MatchPool {
		return RowRead{}, ErrRowNotOffered
	}
	rules := s.rulesOf(s.Config.Global(), lib, category)
	if filter.Language != "" {
		rules.OriginalLanguages = []string{filter.Language}
	}
	scales, err := s.Pool.FeedScales(ctx, categoryID)
	if err != nil {
		return RowRead{}, err
	}
	for _, feed := range feeds {
		state, err := s.Pool.FeedState(ctx, library.FeedRef{CategoryID: categoryID, Kind: feed.Kind, Type: out.List, Source: feed.SourceKey})
		if err != nil {
			return RowRead{}, err
		}
		// A read that failed is tried again soon; one that worked is kept for rowFresh.
		fresh := rowFresh
		if state.LastError != "" {
			fresh = rowRetry
		}
		if state.RefreshedAt > 0 && s.Clock.Now().Sub(time.Unix(state.RefreshedAt, 0)) < fresh {
			continue
		}
		// Scaled like the library's lists from the same source, so an item both name keeps its place in them.
		read := feedRead{list: out.List, feed: feed, filter: filter, amount: shareOf(rowAmount, feeds, feed), scale: scales[feed.SourceKey]}
		s.refreshFeed(ctx, category, lib, read, module, rules)
	}
	return out, nil
}

// pruneRows drops the own rows of a library nobody has asked for in rowKept.
func (s Service) pruneRows(ctx context.Context, categoryID int64) {
	if err := s.Pool.PruneFeeds(ctx, categoryID, RowPrefix, s.Clock.Now().Add(-rowKept).Unix()); err != nil {
		s.logger().WarnContext(ctx, "recommendation rows", slog.Int64("category_id", categoryID), slog.Any("error", err))
	}
}
