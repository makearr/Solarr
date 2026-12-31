package workcatalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/plan"
	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/priority"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/listfilter"
)

// Works satisfies apiserver.WorksReader over library.Works. Clock resolves
// Fresh's cutoff date -- library.WorkFilter never calls time.Now() itself
// (forbidigo), so this is the one place that boundary is crossed.
type Works struct {
	Works library.Works
	Clock clock.Clock
	Fresh FreshWindow
	// Facets answers a media type's facets as the list reads them; nil lists no facets.
	Facets func(mediaType string) []library.WorkFacet
	// MediaTypeOf answers a library's media type.
	MediaTypeOf func(categoryID int64) (string, bool)
	// RatingLimit answers a library's maximum rating, false when it has none; nil filters nothing by rating.
	RatingLimit func(categoryID int64) (library.RatingLimit, bool)
	// WantedVideos answers the video works the Wanted list includes; nil includes none.
	WantedVideos func() library.WantedVideos
	// RootPaths answers the root folders' paths by id, for a filter on a file's path; nil matches none.
	RootPaths func() map[int64]string
}

func rootPaths(read func() map[int64]string) map[int64]string {
	if read == nil {
		return nil
	}
	return read()
}

func (a Works) wantedVideos() library.WantedVideos {
	if a.WantedVideos == nil {
		return library.WantedVideos{}
	}
	return a.WantedVideos()
}

// aboveRating is the list's Above rating filter for the one library it shows; a library without a limit holds
// nothing above it.
func aboveRating(on bool, categoryIDs []int64, limitOf func(int64) (library.RatingLimit, bool)) *library.RatingLimit {
	if !on {
		return nil
	}
	if len(categoryIDs) > 0 && limitOf != nil {
		if limit, found := limitOf(categoryIDs[0]); found {
			return &limit
		}
	}
	return &library.RatingLimit{MaxAge: math.MaxInt32, AllowUnrated: true}
}

// facetsFor are the facets a filter may name: the one library's type's, else every type's.
func (a Works) facetsFor(categoryIDs []int64) []library.WorkFacet {
	if a.Facets == nil {
		return nil
	}
	if len(categoryIDs) == 1 && a.MediaTypeOf != nil {
		if mediaType, ok := a.MediaTypeOf(categoryIDs[0]); ok {
			return a.Facets(mediaType)
		}
	}
	return a.Facets("")
}

// filterOf is the one reading of a list filter, shared by the list and by a selection made in it so they cannot differ.
func (a Works) filterOf(filter apiserver.WorksFilter) (library.WorkFilter, error) {
	var freshSince string
	var freshRSSSince int64
	if filter.Fresh {
		freshSince, freshRSSSince = a.Fresh.Cutoffs(a.Clock)
	}
	facets := a.facetsFor(filter.CategoryIDs)
	where, err := listfilter.Parse(filter.Where, library.FacetFields(library.WorkFields, facets))
	if err != nil {
		return library.WorkFilter{}, fmt.Errorf("%w: %w", apiserver.ErrInvalidChoice, err)
	}
	sort, sortFacet := library.WorkSort(filter.Sort), library.WorkFacet{}
	if key := filter.Sort.Facet(); key != "" {
		index := slices.IndexFunc(facets, func(facet library.WorkFacet) bool { return facet.Key == key && facet.Sortable })
		if index < 0 {
			return library.WorkFilter{}, fmt.Errorf("%w: %s cannot order this list", apiserver.ErrInvalidChoice, key)
		}
		sort, sortFacet = library.WorkSortFacet, facets[index]
	}
	return library.WorkFilter{
		Where:           where,
		RootPaths:       rootPaths(a.RootPaths),
		Facets:          facets,
		SortFacet:       sortFacet,
		RootFolderIDs:   filter.RootFolderIDs,
		CategoryIDs:     filter.CategoryIDs,
		Sort:            sort,
		Direction:       library.SortDirection(filter.Direction),
		FreshSince:      freshSince,
		FreshRSSSince:   freshRSSSince,
		WantedOnly:      filter.Wanted,
		WantedVideos:    a.wantedVideos(),
		Cause:           library.Cause(filter.Cause),
		CauseClock:      a.causeClock(),
		CutoffUnmetOnly: filter.CutoffUnmet,
		Status:          filter.Status,
		Now:             a.Clock.Now().Unix(),
		TagIDs:          filter.TagIDs,
		ExcludedTagIDs:  filter.ExcludedTagIDs,
		AboveRating:     aboveRating(filter.AboveRating, filter.CategoryIDs, a.RatingLimit),
		HeldFromViewer:  viewerAge(filter.ViewerAge),
		OwnProfileOnly:  filter.OwnProfile,
		MediaType:       filter.MediaType,
		MediaTypes:      filter.MediaTypes,
		Subtypes:        filter.Subtypes,
		ExceptSubtypes:  filter.ExceptSubtypes,
		PersonID:        filter.PersonID,
		Linked:          linkedIDs(filter.Linked),
		FavoriteUserID:  filter.FavoriteUserID,
		Watched:         filter.Watched,
		WatchPairs:      libraryPairs(filter.WatchPairs),
	}, nil
}

// causeClock is now, and the latest release date that counts as out.
func (a Works) causeClock() library.CauseClock {
	now := a.Clock.Now()
	return library.CauseClock{Now: now.Unix(), ReleasedBefore: now.Add(-plan.ReleaseGrace).Unix()}
}

// WantedCauses counts the wanted works of a list filter by why they are missing.
func (a Works) WantedCauses(ctx context.Context, filter apiserver.WorksFilter) ([]apiserver.WantedCauseRow, error) {
	query, err := a.filterOf(filter)
	if err != nil {
		return nil, err
	}
	counts, err := a.Works.WantedCauses(ctx, query)
	if err != nil {
		return nil, err
	}
	rows := make([]apiserver.WantedCauseRow, len(counts))
	for i, count := range counts {
		rows[i] = apiserver.WantedCauseRow{Cause: string(count.Cause), Refusal: count.Refusal, Works: count.Works}
	}
	return rows, nil
}

func (a Works) ListWorks(
	ctx context.Context, filter apiserver.WorksFilter, cursor apiserver.WorksCursor, pageSize int,
) ([]apiserver.WorkRow, error) {
	query, err := a.filterOf(filter)
	if err != nil {
		return nil, err
	}
	rows, err := a.Works.List(ctx, query,
		library.WorkCursor{
			SortTitle: cursor.SortTitle, SortYear: cursor.SortYear, SortAdded: cursor.SortAdded,
			SortArtist: cursor.SortArtist, SortSearched: cursor.SortSearched, SortImported: cursor.SortImported,
			SortNumber: cursor.SortNumber, SortText: cursor.SortText, ID: cursor.ID,
		},
		pageSize)
	if err != nil {
		return nil, err
	}

	views := make([]apiserver.WorkRow, len(rows))
	for index, row := range rows {
		view := apiserver.WorkRow{
			ID: row.ID, MediaType: row.MediaType, Title: row.CanonicalTitle, SortTitle: row.SortTitle,
			ArtistSortName: row.ArtistSortName, Narrators: row.Narrators,
			AddedAt: time.Unix(row.AddedAt, 0), UpdatedAt: time.Unix(row.UpdatedAt, 0),
		}
		if row.Year.Valid {
			view.Year = &row.Year.Int64
		}
		if row.Artist.Valid {
			view.Artist = &row.Artist.String
		}
		if row.WantedState.Valid {
			view.WantedState = &row.WantedState.String
		}
		if row.PresentCount.Valid {
			view.PresentCount = &row.PresentCount.Int64
		}
		if row.RequiredCount.Valid {
			view.RequiredCount = &row.RequiredCount.Int64
		}
		if row.AvailableFrom.Valid {
			at := time.Unix(row.AvailableFrom.Int64, 0).UTC()
			view.AvailableFrom = &at
		}
		view.Downloading = row.Downloading
		view.OnDisk = row.OnDisk
		view.Elsewhere = row.Elsewhere
		view.Unverified = row.Unverified
		view.CatalogueOnly = row.CatalogueOnly
		view.ArrivedAt = row.ArrivedAt
		view.SortNumber, view.SortText = row.SortNumber, row.SortText
		view.ArtistCover = row.ArtistCover
		view.NoArtwork = row.NoArtwork
		view.Monitored, view.Description, view.SizeBytes = row.Monitored, row.Description, row.SizeBytes
		if row.LastSearchedAt != 0 {
			at := time.Unix(row.LastSearchedAt, 0).UTC()
			view.LastSearchedAt = &at
		}
		view.PresentTotal, view.RequiredTotal, view.Upgradable = row.PresentTotal, row.RequiredTotal, row.Upgradable
		if row.LeadPersonID.Valid {
			view.LeadID = row.LeadPersonID.Int64
		}
		views[index] = view
	}
	return views, a.fillTypeFields(ctx, views)
}

// bulkPageSize bounds one read while a selection's ids are gathered (ADR-3).
const bulkPageSize = 200

// MatchingWorkIDs turns a selection into ids: explicit ids filtered to visible (ADR-27), else every work the filter lists,
// paged to bound memory; either without the excluded ones.
func (a Works) MatchingWorkIDs(ctx context.Context, selection apiserver.BulkSelection) ([]int64, error) {
	excluded := make(map[int64]bool, len(selection.ExcludedIDs))
	for _, id := range selection.ExcludedIDs {
		excluded[id] = true
	}
	if len(selection.IDs) > 0 {
		return a.visibleOf(ctx, selection, excluded)
	}
	filter, err := a.filterOf(selection.WorksFilter)
	if err != nil {
		return nil, err
	}
	// The loop below pages by name only; any other order would never advance its cursor.
	filter.Direction = library.SortAscending
	if filter.Sort != library.WorkSortArtist {
		filter.Sort, filter.SortFacet = library.WorkSortTitle, library.WorkFacet{}
	}
	cursor := library.WorkCursor{}
	if selection.From != "" {
		cursor = library.WorkCursor{SortTitle: selection.From, ID: -1}
		if filter.Sort == library.WorkSortArtist {
			cursor = library.WorkCursor{SortArtist: selection.From, ID: -1}
		}
	}
	var matched []int64
	for {
		rows, err := a.Works.List(ctx, filter, cursor, bulkPageSize)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			if !excluded[row.ID] {
				matched = append(matched, row.ID)
			}
		}
		if len(rows) < bulkPageSize {
			return matched, nil
		}
		last := rows[len(rows)-1]
		cursor = library.WorkCursor{SortArtist: last.ArtistSortName, SortTitle: last.SortTitle, ID: last.ID}
	}
}

// visibleOf keeps the selection's explicit ids that exist, are not excluded and lie where the caller may act.
func (a Works) visibleOf(ctx context.Context, selection apiserver.BulkSelection, excluded map[int64]bool) ([]int64, error) {
	matched := make([]int64, 0, len(selection.IDs))
	for _, id := range selection.IDs {
		if excluded[id] {
			continue
		}
		roots, categories, err := a.Works.Places(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if idVisible(selection.RootFolderIDs, roots) || idVisible(selection.CategoryIDs, categories) {
			matched = append(matched, id)
		}
	}
	return matched, nil
}

// fillTypeFields reads each row's poster and its facets, by the facets of its own media type.
func (a Works) fillTypeFields(ctx context.Context, views []apiserver.WorkRow) error {
	byType := map[string][]int64{}
	ids := make([]int64, len(views))
	for i, view := range views {
		byType[view.MediaType] = append(byType[view.MediaType], view.ID)
		ids[i] = view.ID
	}
	posters, err := a.Works.Posters(ctx, ids)
	if err != nil {
		return err
	}
	ages, err := a.Works.RatingAges(ctx, ids)
	if err != nil {
		return err
	}
	for i := range views {
		views[i].PosterURL = posters[views[i].ID]
		if age, rated := ages[views[i].ID]; rated {
			views[i].AgeRating = &age
		}
	}
	if a.Facets == nil {
		return nil
	}
	for mediaType, ids := range byType {
		values, err := a.Works.FacetValues(ctx, a.Facets(mediaType), ids)
		if err != nil {
			return err
		}
		badges, err := a.Works.Badges(ctx, a.Facets(mediaType), ids)
		if err != nil {
			return err
		}
		for i := range views {
			if views[i].MediaType == mediaType {
				badge := badges[views[i].ID]
				views[i].Facets, views[i].BadgeURL, views[i].BadgeName = values[views[i].ID], badge.Logo, badge.Name
			}
		}
	}
	return nil
}

// FreshRSSCutoff is ADR-55's availability window as a Unix time: what an RSS feed first showed since then is fresh.
func FreshRSSCutoff(cl clock.Clock, hours int64) int64 {
	return cl.Now().Add(-time.Duration(hours) * time.Hour).Unix()
}

// FreshWindow answers the configured freshness windows: days after release, and hours after an RSS sighting.
type FreshWindow func() (days, rssHours int64)

// values is the configured window, or ADR-55's defaults without one.
func (f FreshWindow) values() (days, rssHours int64) {
	if f == nil {
		return priority.DefaultNewReleaseDays, priority.RSSFreshHours
	}
	return f()
}

// Cutoffs resolves both windows against the clock: the release-date cutoff and the RSS one.
func (f FreshWindow) Cutoffs(cl clock.Clock) (since string, rssSince int64) {
	days, hours := f.values()
	return FreshSinceCutoff(cl, days), FreshRSSCutoff(cl, hours)
}

// FreshSinceCutoff resolves ADR-55's freshness window to a cutoff date string, shared by the Library list and the dashboard fresh counter so they cannot disagree.
func FreshSinceCutoff(cl clock.Clock, days int64) string {
	return cl.Now().AddDate(0, 0, -int(days)).Format(time.DateOnly)
}

func libraryPairs(pairs []apiserver.WatchPair) []library.PlaybackPair {
	out := make([]library.PlaybackPair, len(pairs))
	for i, pair := range pairs {
		out[i] = library.PlaybackPair(pair)
	}
	return out
}

func viewerAge(limit *apiserver.ViewerAge) *library.ViewerAge {
	if limit == nil {
		return nil
	}
	return &library.ViewerAge{MaxAge: limit.MaxAge, KidsCategoryIDs: limit.KidsCategoryIDs}
}

func linkedIDs(linked []apiserver.LinkedID) []library.LinkedID {
	var converted []library.LinkedID
	for _, id := range linked {
		converted = append(converted, library.LinkedID{Provider: id.Provider, Prefix: id.Prefix})
	}
	return converted
}

// NearMisses pages the wanted items of a list filter whose releases were all refused.
func (a Works) NearMisses(ctx context.Context, filter apiserver.WorksFilter, before apiserver.NearMissCursor, limit int) ([]apiserver.NearMissRow, error) {
	query, err := a.filterOf(filter)
	if err != nil {
		return nil, err
	}
	misses, err := a.Works.NearMisses(ctx, query, library.NearMissCursor(before), limit)
	if err != nil {
		return nil, err
	}
	rows := make([]apiserver.NearMissRow, len(misses))
	for i, miss := range misses {
		rows[i] = apiserver.NearMissRow{
			ItemID: miss.ItemID, WorkID: miss.WorkID, CategoryID: miss.CategoryID, Group: miss.Group, Title: miss.Title, Artist: miss.Artist,
			SearchedAt: time.Unix(miss.SearchedAt, 0).UTC(),
		}
	}
	return rows, nil
}
