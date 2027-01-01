package workcatalog

import (
	"context"
	"errors"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/media"
)

// ReleaseWeeks is apiserver.ReleaseWeekReader over the media types that list their weeks.
type ReleaseWeeks struct {
	Registry *media.Registry
	TypeOf   func(categoryID int64) (string, bool)
}

// ReleasesOfWeek asks the library's media type.
func (r ReleaseWeeks) ReleasesOfWeek(ctx context.Context, categoryID int64, year, week int) (apiserver.ReleaseWeek, error) {
	mediaType, found := r.TypeOf(categoryID)
	if !found {
		return apiserver.ReleaseWeek{}, apiserver.ErrNoReleaseList
	}
	listing, found := media.Capability[media.WeeklyReleasing](r.Registry, media.Key(mediaType))
	if !found {
		return apiserver.ReleaseWeek{}, apiserver.ErrNoReleaseList
	}
	listed, err := listing.ReleasesOfWeek(ctx, categoryID, year, week)
	switch {
	case errors.Is(err, media.ErrNotWired):
		return apiserver.ReleaseWeek{}, apiserver.ErrNoReleaseList
	case errors.Is(err, media.ErrSourceBusy):
		return apiserver.ReleaseWeek{}, apiserver.ErrReleasesBusy
	case err != nil:
		return apiserver.ReleaseWeek{}, err
	}
	out := apiserver.ReleaseWeek{Source: listed.Source, Items: make([]apiserver.ReleasedItem, len(listed.Items))}
	for i, item := range listed.Items {
		out.Items[i] = apiserver.ReleasedItem(item)
	}
	return out, nil
}
