package app

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/service/discover"
)

// rowChoices bounds the choices offered before anything is typed, heldNetworks the networks that are searched.
const (
	rowChoices   = 40
	heldNetworks = 1000
)

// discoverRows answers Discover's own rows over the discover service.
type discoverRows struct{ process *process }

// rowError says a library or filter that can have no row as the API does.
func rowError(err error) error {
	if errors.Is(err, discover.ErrRowNotOffered) || errors.Is(err, discover.ErrRowLibrary) {
		return apiserver.ErrRowNotOffered
	}
	return err
}

func (r discoverRows) Fields(ctx context.Context, categoryID int64) ([]string, []apiserver.DiscoverOption, error) {
	service := r.process.discoverService()
	fields, err := service.RowFields(ctx, categoryID)
	if err != nil {
		return nil, nil, rowError(err)
	}
	if _, ok := r.seasonal(categoryID); ok {
		fields |= media.RowNewSeason
	}
	var names []string
	for _, one := range media.RowFieldNames {
		if fields&one.Field != 0 {
			names = append(names, one.Name)
		}
	}
	// A source's own genres, and those the pool carries, so a row can ask for either.
	options, err := service.RowOptions(ctx, categoryID, media.RowGenre, "", "")
	if err != nil {
		return nil, nil, rowError(err)
	}
	pooled, err := library.NewRecommendations(r.process.library).Genres(ctx, categoryID, "")
	if err != nil {
		return nil, nil, err
	}
	genres := make([]apiserver.DiscoverOption, 0, len(options)+len(pooled))
	for _, one := range options {
		genres = append(genres, apiserver.DiscoverOption{ID: one.ID, Name: one.Name})
	}
	for _, one := range pooled {
		genres = append(genres, apiserver.DiscoverOption{ID: one.Genre, Name: one.Genre})
	}
	slices.SortStableFunc(genres, func(a, b apiserver.DiscoverOption) int { return compareFold(a.Name, b.Name) })
	return names, slices.CompactFunc(genres, func(a, b apiserver.DiscoverOption) bool { return compareFold(a.Name, b.Name) == 0 }), nil
}

func (r discoverRows) Options(ctx context.Context, userID, categoryID int64, field, query, region string) ([]apiserver.DiscoverOption, error) {
	var asked media.RowField
	for _, one := range media.RowFieldNames {
		if one.Name == field {
			asked = one.Field
		}
	}
	if asked == media.RowNetwork {
		return r.networks(ctx, categoryID, query)
	}
	if query == "" && (asked == media.RowPerson || asked == media.RowSimilar) {
		return r.known(ctx, userID, categoryID, asked)
	}
	options, err := r.process.discoverService().RowOptions(ctx, categoryID, asked, query, region)
	if err != nil {
		return nil, rowError(err)
	}
	out := make([]apiserver.DiscoverOption, len(options))
	for index, one := range options {
		out[index] = apiserver.DiscoverOption{ID: one.ID, Name: one.Name, Detail: one.Detail}
	}
	return out, nil
}

// known is what can be offered before anything is typed: followed and favourite people, and titles held, by the ids
// the library's sources take.
func (r discoverRows) known(ctx context.Context, userID, categoryID int64, field media.RowField) ([]apiserver.DiscoverOption, error) {
	provider, err := r.process.discoverService().RowIDs(ctx, categoryID, field)
	if err != nil {
		return nil, rowError(err)
	}
	if provider == "" {
		return nil, nil
	}
	pool := library.NewRecommendations(r.process.library)
	if field == media.RowPerson {
		people, err := pool.FavouredPeople(ctx, userID, provider, rowChoices)
		if err != nil {
			return nil, err
		}
		out := make([]apiserver.DiscoverOption, len(people))
		for index, one := range people {
			out[index] = apiserver.DiscoverOption{ID: one.ExternalID, Name: one.Name}
		}
		return out, nil
	}
	held, err := pool.HeldTitles(ctx, categoryID, provider, rowChoices)
	if err != nil {
		return nil, err
	}
	out := make([]apiserver.DiscoverOption, len(held))
	for index, one := range held {
		out[index] = apiserver.DiscoverOption{ID: one.ExternalID, Name: one.Name}
		if one.Year > 0 {
			out[index].Detail = strconv.FormatInt(one.Year, 10)
		}
	}
	return out, nil
}

func (r discoverRows) Read(ctx context.Context, categoryID int64, filter apiserver.DiscoverRowFilter) (apiserver.DiscoverPoolRow, error) {
	row := media.RowFilter(filter)
	read, err := r.process.discoverService().ReadRow(ctx, categoryID, row)
	if err != nil {
		return apiserver.DiscoverPoolRow{}, rowError(err)
	}
	return apiserver.DiscoverPoolRow(discover.PoolRowOf(read, row)), nil
}

// networks are the TV networks the library holds, by the ids its sources take.
func (r discoverRows) networks(ctx context.Context, categoryID int64, query string) ([]apiserver.DiscoverOption, error) {
	provider, err := r.process.discoverService().RowIDs(ctx, categoryID, media.RowNetwork)
	if err != nil || provider == "" {
		return nil, rowError(err)
	}
	held, err := library.NewRecommendations(r.process.library).HeldNetworks(ctx, categoryID, provider, heldNetworks)
	if err != nil {
		return nil, err
	}
	var out []apiserver.DiscoverOption
	for _, one := range held {
		if strings.Contains(strings.ToLower(one.Name), strings.ToLower(strings.TrimSpace(query))) {
			out = append(out, apiserver.DiscoverOption{ID: one.ExternalID, Name: one.Name})
		}
	}
	return out, nil
}

// seasonal is the season capability of a library's type.
func (r discoverRows) seasonal(categoryID int64) (media.Seasonal, bool) {
	category, found := r.process.cache.Snapshot().Category(categoryID)
	if !found {
		return nil, false
	}
	return media.Capability[media.Seasonal](r.process.media, media.Key(category.MediaType))
}

func (r discoverRows) NewSeasons(ctx context.Context, categoryID int64) ([]apiserver.DiscoverItem, error) {
	seasons, ok := r.seasonal(categoryID)
	if !ok {
		return nil, apiserver.ErrRowNotOffered
	}
	return newSeasons(ctx, r.process.library, seasons, categoryID, clock.NewSystem().Now())
}

// A season counts as new for seasonNew after it starts; a work that aired within seasonActive may announce one undated.
const (
	seasonNew    = 90 * 24 * time.Hour
	seasonActive = 2 * 365 * 24 * time.Hour
)

// newSeasons is each held work's latest new or announced season beyond its first.
func newSeasons(ctx context.Context, db *store.Store, seasons media.Seasonal, categoryID int64, now time.Time) ([]apiserver.DiscoverItem, error) {
	openers, err := library.NewRecommendations(db).SeasonOpeners(ctx, categoryID, seasons.SeasonOpeners(),
		now.Add(-seasonNew).Format(time.DateOnly), now.Add(-seasonActive).Format(time.DateOnly))
	if err != nil {
		return nil, err
	}
	var out []apiserver.DiscoverItem
	var ids []int64
	seen := map[int64]bool{}
	for _, one := range openers {
		number := seasons.OpenedSeason(one.Ref)
		if number < 2 || seen[one.WorkID] {
			continue
		}
		seen[one.WorkID] = true
		ids = append(ids, one.WorkID)
		out = append(out, apiserver.DiscoverItem{
			ID: one.WorkID, CategoryID: categoryID, WorkID: one.WorkID, Title: one.Title, Year: one.Year, Season: int64(number), SeasonDate: one.Date,
			Types: []string{"new_season"}, Genres: []string{}, Age: -1,
		})
	}
	works := library.NewWorks(db)
	posters, err := works.Posters(ctx, ids)
	if err != nil {
		return nil, err
	}
	ages, err := works.RatingAges(ctx, ids)
	if err != nil {
		return nil, err
	}
	for index := range out {
		out[index].PosterURL = posters[out[index].ID]
		if age, rated := ages[out[index].ID]; rated {
			out[index].Age = age
		}
	}
	return out, nil
}

func compareFold(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) }

func (r discoverRows) Preview(ctx context.Context, row settings.DiscoverAutoRow) ([]apiserver.DiscoverPreviewItem, error) {
	verdicts, err := r.process.discoverService().AutoRowPreview(ctx, row)
	if err != nil {
		return nil, rowError(err)
	}
	return previewItems(verdicts), nil
}

// rowAdditions bounds the latest additions shown.
const rowAdditions = 200

func (r discoverRows) Added(ctx context.Context) ([]apiserver.DiscoverRowAddition, error) {
	added, err := library.NewRecommendations(r.process.library).RowAdditions(ctx, rowAdditions)
	if err != nil {
		return nil, err
	}
	out := make([]apiserver.DiscoverRowAddition, 0, len(added))
	for _, one := range added {
		id, err := strconv.ParseInt(strings.TrimPrefix(one.Type, "auto:"), 10, 64)
		if err != nil {
			continue
		}
		out = append(out, apiserver.DiscoverRowAddition{RowID: id, CategoryID: one.CategoryID, WorkID: one.WorkID, AddedAt: one.AddedAt, Title: one.Title, Held: one.Held})
	}
	return out, nil
}
