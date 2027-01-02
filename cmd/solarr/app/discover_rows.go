package app

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/service/discover"
)

// rowChoices bounds the choices offered before anything is typed.
const rowChoices = 40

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
