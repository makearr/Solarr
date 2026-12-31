package arrlink

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/arrimport"
	"github.com/makearr/Solarr/internal/importing/arrmap"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/listfilter"
)

// savedFilter is one filter as the web interface keeps it per person and list (web/src/list/customFilter.ts).
type savedFilter struct {
	ID         string                 `json:"id"`
	Name       string                 `json:"name"`
	Conditions []listfilter.Condition `json:"conditions"`
	Quick      json.RawMessage        `json:"quick,omitempty"`
}

// arrFilters are an *Arr's saved filters with what their rules name by id.
type arrFilters struct {
	filters  []arrimport.CustomFilter
	tags     map[int64]string
	profiles map[int64]string
}

// names reads the ids in a rule for one media type: a profile is the one of the same name here.
func (f arrFilters) names(profiles []settings.QualityProfile, mediaType string) arrmap.FilterNames {
	return arrmap.FilterNames{Tags: f.tags, Profile: func(id int64) *int64 {
		return arrmap.SameNameProfile(profiles, mediaType, f.profiles[id])
	}}
}

// readFilters reads the *Arr's saved filters; the comic managers have none.
func (a ArrSync) readFilters(ctx context.Context, instance settings.ArrInstance, client arrimport.LidarrClient) (arrFilters, error) {
	if instance.App.ComicManager() {
		return arrFilters{}, nil
	}
	version := "v3"
	if instance.App == settings.ArrAppLidarr || instance.App == settings.ArrAppReadarr || instance.App == settings.ArrAppChaptarr {
		version = "v1"
	}
	common := client.Common(version)
	filters, err := common.CustomFilters(ctx)
	filters = slices.DeleteFunc(filters, func(filter arrimport.CustomFilter) bool { return !arrmap.ListsItems(filter) })
	if err != nil || len(filters) == 0 {
		return arrFilters{}, err
	}
	tags, err := common.TagLabels(ctx)
	if err != nil {
		return arrFilters{}, err
	}
	profiles, err := common.QualityProfiles(ctx)
	if err != nil {
		return arrFilters{}, err
	}
	profileNames := make(map[int64]string, len(profiles))
	for _, profile := range profiles {
		profileNames[profile.ID] = profile.Name
	}
	return arrFilters{filters: filters, tags: tags, profiles: profileNames}, nil
}

// filterList is the list of a library an app's items are shown in: where its filters are kept, and the fields they take.
func (a ArrSync) filterList(category settings.Category) (key string, fields map[string]listfilter.Field, ok bool) {
	if a.Registry == nil || a.WorkFacets == nil {
		return "", nil, false
	}
	module, found := a.Registry.Module(media.Key(category.MediaType))
	if !found {
		return "", nil, false
	}
	levels := module.Descriptor().Levels
	// The *Arr lists what the type lists first: an artist, a series, a movie.
	if len(levels) == 0 {
		return "", nil, false
	}
	switch levels[0].Entity {
	case model.LevelEntityPerson:
		return fmt.Sprintf("filters.people.%d", category.ID), library.PersonFields(nil), true
	case model.LevelEntityWork:
		return fmt.Sprintf("filters.%d.%s", category.ID, levels[0].Key), library.FacetFields(library.WorkFields, a.WorkFacets(category.MediaType)), true
	}
	return "", nil, false
}

// previewFilters says of each saved filter whether the library's list can take it, and which rules it cannot.
func (a ArrSync) previewFilters(from arrFilters, category settings.Category) []apiserver.ArrPreviewFilter {
	_, fields, ok := a.filterList(category)
	if !ok {
		return nil
	}
	names := from.names(a.Cache.Snapshot().QualityProfiles(), category.MediaType)
	previews := make([]apiserver.ArrPreviewFilter, len(from.filters))
	for index, filter := range from.filters {
		_, missing := arrmap.ConvertFilter(filter, fields, names)
		previews[index] = apiserver.ArrPreviewFilter{Name: filter.Label, Missing: missing}
	}
	return previews
}

// takeFilters saves the *Arr's filters among the person's own of each library's list; one taken before is replaced.
func (a ArrSync) takeFilters(ctx context.Context, instance settings.ArrInstance, client arrimport.LidarrClient, libraries []int64, userID int64) error {
	if len(libraries) == 0 || userID == 0 {
		return nil
	}
	from, err := a.readFilters(ctx, instance, client)
	if err != nil {
		return fmt.Errorf("read saved filters: %w", err)
	}
	var failures []error
	for _, id := range libraries {
		category, found := a.Cache.Snapshot().Category(id)
		if !found {
			failures = append(failures, fmt.Errorf("library %d not found", id))
			continue
		}
		if err := a.keepFilters(ctx, instance.ID, from, category, userID); err != nil {
			failures = append(failures, fmt.Errorf("%s: saved filters: %w", category.Name, err))
		}
	}
	return errors.Join(failures...)
}

func (a ArrSync) keepFilters(ctx context.Context, instanceID int64, from arrFilters, category settings.Category, userID int64) error {
	key, fields, ok := a.filterList(category)
	if !ok {
		return nil
	}
	var saved []savedFilter
	stored, found, err := a.Cache.GetPreference(ctx, userID, key)
	if err != nil {
		return err
	}
	if found {
		if err := json.Unmarshal([]byte(stored), &saved); err != nil {
			return fmt.Errorf("the filters saved so far could not be read: %w", err)
		}
	}
	names := from.names(a.Cache.Snapshot().QualityProfiles(), category.MediaType)
	before := len(saved)
	changed := false
	for _, filter := range from.filters {
		conditions, _ := arrmap.ConvertFilter(filter, fields, names)
		if len(conditions) == 0 {
			continue
		}
		taken := savedFilter{ID: "arr" + strconv.FormatInt(instanceID, 10) + "-" + strconv.FormatInt(filter.ID, 10), Name: filter.Label, Conditions: conditions}
		changed = true
		if at := slices.IndexFunc(saved[:before], func(kept savedFilter) bool { return kept.ID == taken.ID }); at >= 0 {
			saved[at] = taken
			continue
		}
		saved = append(saved, taken)
	}
	if !changed {
		return nil
	}
	encoded, err := json.Marshal(saved)
	if err != nil {
		return err
	}
	return a.Cache.SetPreference(ctx, userID, key, string(encoded))
}
