package apiserver

import (
	"errors"
	"net/http"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/config"
)

func searchingLibrary(category settings.Category) gen.SearchingLibrary {
	return gen.SearchingLibrary{
		CategoryId: category.ID, Name: category.Name, MediaType: category.MediaType, HasTarget: category.QualityTarget != nil,
		Enabled: category.HuntEnabled, Shares: gen.LibrarySearchShares{New: category.SearchShares.New, Gap: category.SearchShares.Gap, Upgrade: category.SearchShares.Upgrade}, HuntOldMissing: category.HuntOldMissing, UpgradesBelowTarget: category.UpgradesBelowTarget,
	}
}

func searchShares(view gen.LibrarySearchShares) settings.SearchShares {
	return settings.SearchShares{New: view.New, Gap: view.Gap, Upgrade: view.Upgrade}
}

// GetSearchingSettings answers every library's automatic-search choices beside the general switch they follow. Administrator only.
func (s *Server) GetSearchingSettings(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}
	snapshot := s.auth.Settings.Snapshot()
	out := gen.SearchingSettings{HuntOldMissing: snapshot.HuntGaps(), Libraries: []gen.SearchingLibrary{}}
	for _, category := range snapshot.Categories() {
		if category.LibraryID != 0 {
			continue // a further media type follows its library
		}
		out.Libraries = append(out.Libraries, searchingLibrary(category))
	}
	writeJSON(w, s.logger, http.StatusOK, out)
}

// SetLibrarySearching saves one library's automatic-search choices. Administrator only.
func (s *Server) SetLibrarySearching(w http.ResponseWriter, r *http.Request, categoryID int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	var body gen.SearchingLibraryChoices
	if !s.decodeBody(w, r, maxSetupBody, &body, "expected enabled, shares and upgrades_below_target") {
		return
	}
	snapshot := s.auth.Settings.Snapshot()
	category, found := snapshot.Category(categoryID)
	if !found || category.LibraryID != 0 {
		writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", "no such library")
		return
	}
	// The share is checked first, so a refused share changes nothing.
	err := s.auth.Settings.SetCategorySearchShares(r.Context(), categoryID, searchShares(body.Shares))
	if err == nil {
		err = s.auth.Settings.SyncLibrary(r.Context(), categoryID)
	}
	if err == nil {
		err = s.auth.Settings.SetCategoryHunt(r.Context(), categoryID, settings.CategoryHunt{
			Enabled: body.Enabled, OldMissing: body.HuntOldMissing, UpgradesBelowTarget: body.UpgradesBelowTarget,
		})
	}
	var problems config.Problems
	switch {
	case errors.As(err, &problems):
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "The library's search settings have problems", problems.Report("the search settings", "Nothing was changed."))
		return
	case err != nil:
		writeError(w, s.logger, err)
		return
	}
	updated := s.auth.Settings.Snapshot()
	saved, _ := updated.Category(categoryID)
	writeJSON(w, s.logger, http.StatusOK, searchingLibrary(saved))
}
