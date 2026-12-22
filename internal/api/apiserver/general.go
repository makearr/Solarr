package apiserver

import (
	"context"
	"errors"
	"net/http"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/config"
)

func (s *Server) generalSettings() gen.GeneralSettings {
	snapshot := s.auth.Settings.Snapshot()
	hashing, previews, gaps := snapshot.VideoPerceptualHash(), snapshot.VideoPreviews(), snapshot.HuntGaps()
	mode := gen.GeneralSettingsSolarrMode(snapshot.SolarrMode())
	recommendations, collections, verify := snapshot.DiscoverGlobal().Enabled, snapshot.ShowCollections(), snapshot.VerifyFiles()
	safe := s.auth.SafeMode
	unsafe := snapshot.AllowUnsafePasswords()
	budget, activity := snapshot.FollowSweepBudget(), snapshot.ActivityKeepDays()
	debounce, played := int(s.auth.Settings.MediaServerPushDebounceSeconds()), int(s.auth.Settings.MediaServerPlayedPercent())
	return gen.GeneralSettings{AllowUnsafePasswords: &unsafe, VideoHashing: &hashing, VideoPreviews: &previews, HuntOldMissing: &gaps, Recommendations: &recommendations, ShowCollections: &collections, VerifyFiles: &verify, SolarrMode: &mode, SafeMode: &safe, FollowSweepBudget: &budget, ActivityKeepDays: &activity, MediaServerPushDebounceSeconds: &debounce, MediaServerPlayedPercent: &played}
}

// GetGeneralSettings answers the instance-wide switches of Settings -> General.
// Every screen reads it (FileThumb.tsx needs the thumbnail switch), so it stays open to any signed-in account.
func (s *Server) GetGeneralSettings(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, s.logger, http.StatusOK, s.generalSettings())
}

// PatchGeneralSettings changes the switches the body names. Administrator only.
func (s *Server) PatchGeneralSettings(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}
	var body gen.GeneralSettings
	if !s.decodeBody(w, r, maxUserBody, &body, "expected a JSON object") {
		return
	}
	if body.VideoHashing != nil {
		if err := s.auth.Settings.SetVideoPerceptualHash(r.Context(), s.auth.Clock, *body.VideoHashing); err != nil {
			writeError(w, s.logger, err)
			return
		}
	}
	if body.VideoPreviews != nil {
		if err := s.auth.Settings.SetVideoPreviews(r.Context(), s.auth.Clock, *body.VideoPreviews); err != nil {
			writeError(w, s.logger, err)
			return
		}
	}
	if body.HuntOldMissing != nil {
		if err := s.auth.Settings.SetHuntGaps(r.Context(), s.auth.Clock, *body.HuntOldMissing); err != nil {
			writeError(w, s.logger, err)
			return
		}
	}
	if body.VerifyFiles != nil {
		if err := s.auth.Settings.SetVerifyFiles(r.Context(), s.auth.Clock, *body.VerifyFiles); err != nil {
			writeError(w, s.logger, err)
			return
		}
	}
	if body.AllowUnsafePasswords != nil {
		if err := s.auth.Settings.SetAllowUnsafePasswords(r.Context(), s.auth.Clock, *body.AllowUnsafePasswords); err != nil {
			writeError(w, s.logger, err)
			return
		}
	}
	if body.FollowSweepBudget != nil {
		if err := s.auth.Settings.SetFollowSweepBudget(r.Context(), s.auth.Clock, int64(*body.FollowSweepBudget)); err != nil {
			var problems config.Problems
			if errors.As(err, &problems) {
				writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", problems.Report("the follow sweep budget", "Nothing was changed."))
				return
			}
			writeError(w, s.logger, err)
			return
		}
	}
	if body.ActivityKeepDays != nil {
		if !s.setGeneralTuning(w, r, "the activity history retention", s.auth.Settings.SetActivityKeepDays, int64(*body.ActivityKeepDays)) {
			return
		}
	}
	if body.MediaServerPushDebounceSeconds != nil {
		if !s.setGeneralTuning(w, r, "the media server push wait", s.auth.Settings.SetMediaServerPushDebounceSeconds, int64(*body.MediaServerPushDebounceSeconds)) {
			return
		}
	}
	if body.MediaServerPlayedPercent != nil {
		if !s.setGeneralTuning(w, r, "the played share", s.auth.Settings.SetMediaServerPlayedPercent, int64(*body.MediaServerPlayedPercent)) {
			return
		}
	}
	if body.ShowCollections != nil {
		if err := s.auth.Settings.SetShowCollections(r.Context(), s.auth.Clock, *body.ShowCollections); err != nil {
			writeError(w, s.logger, err)
			return
		}
	}
	if body.Recommendations != nil {
		if err := s.auth.Registry.LookupAll(settings.KeyDiscoverEnabled); err != nil {
			writeError(w, s.logger, err)
			return
		}
		if err := s.auth.Settings.SetDiscoverEnabled(r.Context(), s.auth.Clock, *body.Recommendations); err != nil {
			writeError(w, s.logger, err)
			return
		}
		if *body.Recommendations && !s.queueDiscoverRefresh(w, r, 0) {
			return
		}
	}
	if body.SolarrMode != nil {
		err := s.auth.Settings.SetSolarrMode(r.Context(), s.auth.Clock, settings.SolarrMode(*body.SolarrMode))
		var problems config.Problems
		if errors.As(err, &problems) {
			writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", problems.Report("the mode", "Nothing was changed."))
			return
		}
		if err != nil {
			writeError(w, s.logger, err)
			return
		}
	}
	writeJSON(w, s.logger, http.StatusOK, s.generalSettings())
}

// VideoPictures starts the sweeps that hash videos, and with previews make their pictures, whatever the settings say.
type VideoPictures interface {
	Generate(ctx context.Context, withPreviews bool) error
}

// GenerateVideoPreviews starts hashing and picture-making for every video still lacking them. Administrator only.
func (s *Server) GenerateVideoPreviews(w http.ResponseWriter, r *http.Request) {
	s.generateVideoPictures(w, r, true)
}

// GenerateVideoHashes starts hashing for every video still lacking a hash. Administrator only.
func (s *Server) GenerateVideoHashes(w http.ResponseWriter, r *http.Request) {
	s.generateVideoPictures(w, r, false)
}

func (s *Server) generateVideoPictures(w http.ResponseWriter, r *http.Request, withPreviews bool) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.videoPictures == nil {
		writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", "video pictures are not available here")
		return
	}
	if err := s.videoPictures.Generate(r.Context(), withPreviews); err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// UnreadableFiles makes the files the probe gave up on due again.
type UnreadableFiles interface {
	// Retry answers how many files will be read again; the sweep that reads them is queued.
	Retry(ctx context.Context) (int64, error)
}

// RetryUnreadableFiles has the probe read again every file it left alone because ffprobe could not read it. Administrator only.
func (s *Server) RetryUnreadableFiles(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.unreadableFiles == nil {
		writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", "reading files again is not available here")
		return
	}
	count, err := s.unreadableFiles.Retry(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusAccepted, gen.UnreadableFilesRetry{Count: count})
}

// setGeneralTuning writes one validated number; a refused value answers 400 and reports false.
func (s *Server) setGeneralTuning(w http.ResponseWriter, r *http.Request, what string, set func(context.Context, clock.Clock, int64) error, value int64) bool {
	err := set(r.Context(), s.auth.Clock, value)
	var problems config.Problems
	if errors.As(err, &problems) {
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", problems.Report(what, "Nothing was changed."))
		return false
	}
	if err != nil {
		writeError(w, s.logger, err)
		return false
	}
	return true
}
