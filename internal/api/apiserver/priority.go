package apiserver

import (
	"net/http"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/priority"
)

// GetPrioritySettings answers ADR-36's own trigger weights and ADR-55's
// freshness window, the same direct-settings.Cache shape GetNetworkSettings
// already uses.
func (s *Server) GetPrioritySettings(w http.ResponseWriter, r *http.Request) {
	if _, err := authz.FromContext(r.Context()); err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, s.prioritySettingsView())
}

// UpdatePrioritySettings changes the weights or the freshness window.
// Administrator only, written wholesale like the network and cache
// settings (ADR-44).
func (s *Server) UpdatePrioritySettings(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}

	var body gen.UpdatePrioritySettingsJSONRequestBody
	if !s.decodeBody(w, r, maxUserBody, &body, "expected the four weights and new_release_days") {
		return
	}

	if err := s.auth.Registry.LookupAll(
		settings.KeyPriorityUserRequestWeight, settings.KeyPriorityNewReleaseWeight,
		settings.KeyPriorityGapWeight, settings.KeyPriorityUpgradeWeight, settings.KeyPriorityNewReleaseDays,
		settings.KeySearchesPerHour, settings.KeyHuntMode, settings.KeyRSSFreshHours,
		settings.KeyRequestShareUser, settings.KeyRequestShareFresh, settings.KeyRequestShareBackground,
		settings.KeySearchSplitNew, settings.KeySearchSplitGap, settings.KeySearchSplitUpgrade,
	); err != nil {
		writeError(w, s.logger, err)
		return
	}

	wanted := settings.PrioritySettings{
		UserRequestWeight: body.UserRequestWeight, NewReleaseWeight: body.NewReleaseWeight,
		GapWeight: body.GapWeight, UpgradeWeight: body.UpgradeWeight, NewReleaseDays: body.NewReleaseDays,
		SearchesPerHour: body.SearchesPerHour, RSSFreshHours: body.RssFreshHours, HuntMode: string(derefOr(body.HuntMode, "")),
	}
	if shares := body.RequestShares; shares != nil {
		wanted.RequestShares = &settings.RequestShares{User: shares.User, Fresh: shares.Fresh, Background: shares.Background}
	}
	if split := body.SearchSplit; split != nil {
		wanted.SearchSplit = &settings.SearchSplit{New: split.New, Gap: split.Gap, Upgrade: split.Upgrade}
	}
	// Checked before the shares are written, so a refused change applies nothing.
	if err := settings.ValidatePrioritySettings(wanted); err != nil {
		s.writePriorityProblems(w, err)
		return
	}
	if body.SearchShares != nil {
		for _, share := range *body.SearchShares {
			err := s.auth.Settings.SetCategorySearchShare(r.Context(), share.LibraryId, share.Share)
			if err == nil {
				err = s.auth.Settings.SyncLibrary(r.Context(), share.LibraryId)
			}
			if err != nil {
				s.writeSettingsProblem(w, err, "A library's search share has problems", "the search shares", "Later libraries were not changed.")
				return
			}
		}
	}
	if err := s.auth.Settings.SetPrioritySettings(r.Context(), s.auth.Clock, wanted); err != nil {
		s.writePriorityProblems(w, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, s.prioritySettingsView())
}

func (s *Server) writePriorityProblems(w http.ResponseWriter, err error) {
	s.writeSettingsProblem(w, err, "The priority settings have problems", "the priority settings", "Nothing was changed.")
}

func (s *Server) prioritySettingsView() gen.PrioritySettings {
	snapshot := s.auth.Settings.Snapshot()
	stored := snapshot.PrioritySettings()
	split := snapshot.SearchSplit()
	huntMode := gen.PrioritySettingsHuntMode(stored.HuntMode)
	shares := []gen.LibrarySearchShare{}
	for _, category := range snapshot.Categories() {
		if category.LibraryID != 0 {
			continue // a further media type shares its library's share
		}
		name := category.Name
		shares = append(shares, gen.LibrarySearchShare{LibraryId: category.ID, Name: &name, Share: category.SearchShare})
	}
	return gen.PrioritySettings{
		UserRequestWeight: stored.UserRequestWeight, NewReleaseWeight: stored.NewReleaseWeight,
		GapWeight: stored.GapWeight, UpgradeWeight: stored.UpgradeWeight, NewReleaseDays: stored.NewReleaseDays,
		SearchesPerHour: stored.SearchesPerHour, RssFreshHours: stored.RSSFreshHours, HuntMode: &huntMode,
		SearchShares:  &shares,
		SearchSplit:   &gen.SearchSplit{New: split.New, Gap: split.Gap, Upgrade: split.Upgrade},
		RequestShares: &gen.RequestShares{User: stored.RequestShares.User, Fresh: stored.RequestShares.Fresh, Background: stored.RequestShares.Background},
	}
}

// HuntBudgetView is the hourly search budget and what the last hour spent of it, by share.
type HuntBudgetView struct {
	PerHour, NewRelease, Gap, Upgrade int
	// QueuesFull says the hunt is paused because no download client has room.
	QueuesFull bool
}

// GetHuntBudget answers where the last hour's searches went.
func (s *Server) GetHuntBudget(w http.ResponseWriter, r *http.Request) {
	if _, err := authz.FromContext(r.Context()); err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.huntBudget == nil {
		s.unavailable(w, "the hunt is not running")
		return
	}
	view, err := s.huntBudget(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, gen.HuntBudget{QueuesFull: view.QueuesFull, PerHour: view.PerHour, NewRelease: view.NewRelease, Gap: view.Gap, Upgrade: view.Upgrade})
}

// DownloaderSpeedView is one client's average over the window (F34).
type DownloaderSpeedView struct {
	DownloaderID, Downloads, SizeBytes, BytesPerSecond int64
}

// ListDownloaderSpeeds answers what each client managed over the last 30 days.
func (s *Server) ListDownloaderSpeeds(w http.ResponseWriter, r *http.Request) {
	if _, err := authz.FromContext(r.Context()); err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.downloaderSpeeds == nil {
		s.unavailable(w, "download speeds are not recorded")
		return
	}
	views, err := s.downloaderSpeeds(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	out := make([]gen.DownloaderSpeed, len(views))
	for i, view := range views {
		out[i] = gen.DownloaderSpeed{DownloaderId: view.DownloaderID, Downloads: view.Downloads, SizeBytes: view.SizeBytes, BytesPerSecond: view.BytesPerSecond}
	}
	writeJSON(w, s.logger, http.StatusOK, out)
}

// GetRequestPriority answers what a user request in a library would rank at, against the best an automatic search reaches.
func (s *Server) GetRequestPriority(w http.ResponseWriter, r *http.Request, params gen.GetRequestPriorityParams) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	category, err := access.Category(params.CategoryId, settings.PermissionRead)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	snapshot := s.auth.Settings.Snapshot()
	stored := snapshot.PrioritySettings()
	weights := priority.Weights{
		UserRequest: stored.UserRequestWeight, RSS: priority.DefaultWeights().RSS, NewRelease: stored.NewReleaseWeight,
		Gap: stored.GapWeight, Upgrade: stored.UpgradeWeight,
	}
	now := s.auth.Clock.Now()
	asking := priority.Input{CategoryRank: category.PriorityRank, QueuedSince: now}
	asking.Trigger = priority.TriggerUserRequest
	request := priority.Compute(weights, asking, now)
	asking.Trigger = priority.TriggerRSS
	automatic := priority.Compute(weights, asking, now)
	if newRelease := priority.Compute(weights, priority.Input{Trigger: priority.TriggerNewRelease, CategoryRank: category.PriorityRank, QueuedSince: now}, now); newRelease > automatic {
		automatic = newRelease
	}
	writeJSON(w, s.logger, http.StatusOK, gen.RequestPriority{Request: request, BestAutomatic: automatic})
}
