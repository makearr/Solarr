package apiserver

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
)

// ReleaseWeekReader lists a week's releases for a library.
type ReleaseWeekReader interface {
	ReleasesOfWeek(ctx context.Context, categoryID int64, year, week int) (ReleaseWeek, error)
}

var (
	// ErrNoReleaseList reports a library whose media type lists no weeks.
	ErrNoReleaseList = errors.New("apiserver: this library has no release list")
	// ErrReleasesBusy reports a source that may not be asked again yet.
	ErrReleasesBusy = errors.New("apiserver: the release source may not be asked again yet")
)

// ReleaseWeek is a week's releases and where they come from.
type ReleaseWeek struct {
	Source string
	Items  []ReleasedItem
}

// ReleasedItem is one release: what to add it by, and what the library already has of it.
type ReleasedItem struct {
	Publisher, Title, Number, Date, CoverURL string
	Kind, Provider, ExternalID               string
	WorkID                                   int64
	SameName                                 bool
}

// ListWeekReleases answers what the library's source lists as on sale in the week of the date.
func (s *Server) ListWeekReleases(w http.ResponseWriter, r *http.Request, params gen.ListWeekReleasesParams) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if err := access.Require(params.CategoryId, settings.PermissionRead); err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.releaseWeeks == nil {
		s.unavailable(w, "release lists are not available")
		return
	}
	date, err := time.Parse(time.DateOnly, params.Date)
	if err != nil {
		s.badRequest(w, "date must look like 2027-01-06")
		return
	}
	year, week := date.ISOWeek()
	listed, err := s.releaseWeeks.ReleasesOfWeek(r.Context(), params.CategoryId, year, week)
	switch {
	case errors.Is(err, ErrNoReleaseList):
		s.notFound(w, "this library has no release list")
		return
	case errors.Is(err, ErrReleasesBusy):
		writeProblem(w, s.logger, http.StatusTooManyRequests, TypeUnavailable, "Too many requests", "comics.org has answered all it allows for now; try again later, or add an account under Settings, Metadata.")
		return
	case err != nil:
		s.logger.Warn("release list not read", "library", params.CategoryId, "error", err)
		writeProblem(w, s.logger, http.StatusBadGateway, TypeUnavailable, "Source unavailable", "The release list could not be read.")
		return
	}
	monday := date.AddDate(0, 0, -(int(date.Weekday())+6)%7)
	view := gen.ReleaseWeek{From: monday.Format(time.DateOnly), To: monday.AddDate(0, 0, 6).Format(time.DateOnly), Source: listed.Source, Items: []gen.ReleasedItem{}}
	for _, item := range listed.Items {
		out := gen.ReleasedItem{Publisher: item.Publisher, Title: item.Title, Number: item.Number, Date: item.Date, CoverUrl: item.CoverURL,
			Kind: item.Kind, Provider: item.Provider, ExternalId: item.ExternalID, SameName: item.SameName}
		if item.WorkID > 0 {
			out.WorkId = &item.WorkID
		}
		view.Items = append(view.Items, out)
	}
	writeJSON(w, s.logger, http.StatusOK, view)
}
