package apiserver

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"path"
	"slices"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/config"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

// SubtitleTrackRow is one subtitle of a video file: an embedded stream or a sidecar file.
type SubtitleTrackRow struct {
	Sidecar         bool
	FileName        string
	Language        string
	Forced          bool
	HearingImpaired bool
	Format          string
}

// SubtitleFileRow is one video file of a work with its subtitles.
type SubtitleFileRow struct {
	MediaObjectID int64
	RootFolderID  int64
	RelPath       string
	Tracks        []SubtitleTrackRow
}

// SubtitleService is what the subtitle routes ask. Optional: without it they answer 503.
type SubtitleService interface {
	WorkSubtitles(ctx context.Context, workID int64) ([]SubtitleFileRow, error)
	// Missing lists the library's videos that lack a subtitle its profile wants, after a cursor; next is 0 at the end.
	Missing(ctx context.Context, categoryID, afterID int64, limit int) (items []MissingSubtitleRow, next int64, err error)
	// VideoLibrary says a library of the media type holds video, so subtitles apply to it.
	VideoLibrary(mediaType string) bool
}

// MissingSubtitleRow is one video lacking subtitles.
type MissingSubtitleRow struct {
	MediaObjectID, WorkID, RootFolderID int64
	Title, RelPath                      string
	Missing                             []MissingSubtitleWant
}

// MissingSubtitleWant is one language a file lacks, forced or not.
type MissingSubtitleWant struct {
	Language string
	Forced   bool
}

// visibleWork answers whether the caller may see the work, writing the 404 or 503 itself when not.
func (s *Server) visibleWork(w http.ResponseWriter, r *http.Request, id int64) bool {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return false
	}
	if s.workDetail == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "the library is not available")
		return false
	}
	roots, categories, err := s.workDetail.WorkPlaces(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", "no such work")
		return false
	}
	if err != nil {
		writeError(w, s.logger, err)
		return false
	}
	visibleRoots, visibleCategories, err := s.visibility(access, nil)
	if err != nil {
		writeError(w, s.logger, err)
		return false
	}
	if !workDetailVisible(visibleRoots, visibleCategories, WorkDetailRow{RootFolderIDs: roots, CategoryIDs: categories}) || s.keptFromWork(r.Context(), access, id) {
		writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", "no such work")
		return false
	}
	return true
}

func (s *Server) routeGetWorkSubtitles(w http.ResponseWriter, r *http.Request) {
	id, err := parsePathID(w, s, r, "id", "a work id must be a number")
	if err != nil {
		return
	}
	s.GetWorkSubtitles(w, r, id)
}

// GetWorkSubtitles answers the subtitles of each of a work's video files, embedded and beside the file.
func (s *Server) GetWorkSubtitles(w http.ResponseWriter, r *http.Request, id int64) {
	if s.subtitles == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "subtitles are not available")
		return
	}
	if !s.visibleWork(w, r, id) {
		return
	}
	rows, err := s.subtitles.WorkSubtitles(r.Context(), id)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	rootPath := map[int64]string{}
	for _, folder := range s.auth.Settings.Snapshot().RootFolders() {
		rootPath[folder.ID] = folder.Path
	}
	files := make([]gen.FileSubtitles, len(rows))
	for index, row := range rows {
		tracks := make([]gen.SubtitleTrack, len(row.Tracks))
		for at, track := range row.Tracks {
			source := gen.SubtitleTrackSourceEmbedded
			if track.Sidecar {
				source = gen.SubtitleTrackSourceSidecar
			}
			tracks[at] = gen.SubtitleTrack{
				Source: source, FileName: nonEmpty(track.FileName), Language: nonEmpty(track.Language),
				Forced: track.Forced, HearingImpaired: track.HearingImpaired, Format: nonEmpty(track.Format),
			}
		}
		files[index] = gen.FileSubtitles{MediaObjectId: row.MediaObjectID, Path: path.Join(rootPath[row.RootFolderID], row.RelPath), Tracks: tracks}
	}
	writeJSON(w, s.logger, http.StatusOK, gen.WorkSubtitles{Files: files})
}

// GetMissingSubtitles lists a library's videos lacking a wanted subtitle, a page at a time.
func (s *Server) GetMissingSubtitles(w http.ResponseWriter, r *http.Request, id int64, params gen.GetMissingSubtitlesParams) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if _, err := access.Category(id, settings.PermissionRead); err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.subtitles == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "subtitles are not available")
		return
	}
	limit, after := 50, int64(0)
	if params.Limit != nil {
		limit = *params.Limit
	}
	if params.After != nil {
		after = *params.After
	}
	rows, next, err := s.subtitles.Missing(r.Context(), id, after, limit)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	rootPath := map[int64]string{}
	for _, folder := range s.auth.Settings.Snapshot().RootFolders() {
		rootPath[folder.ID] = folder.Path
	}
	body := gen.MissingSubtitles{Items: make([]gen.MissingSubtitle, len(rows))}
	for index, row := range rows {
		wants := make([]struct {
			Forced   bool   `json:"forced"`
			Language string `json:"language"`
		}, len(row.Missing))
		for at, want := range row.Missing {
			wants[at].Forced, wants[at].Language = want.Forced, want.Language
		}
		body.Items[index] = gen.MissingSubtitle{
			MediaObjectId: row.MediaObjectID, WorkId: row.WorkID, Title: row.Title, Path: path.Join(rootPath[row.RootFolderID], row.RelPath), Missing: wants,
		}
	}
	if next != 0 {
		body.NextAfter = &next
	}
	writeJSON(w, s.logger, http.StatusOK, body)
}

// subtitleSettings answers the providers and every video library's profile.
func (s *Server) subtitleSettings(ctx context.Context) (gen.SubtitleSettings, error) {
	states, err := s.auth.Settings.SubtitleProviderStates(ctx)
	if err != nil {
		return gen.SubtitleSettings{}, err
	}
	out := gen.SubtitleSettings{Providers: make([]gen.SubtitleProviderState, len(states)), Libraries: []gen.SubtitleLibrary{}}
	for index, state := range states {
		out.Providers[index] = subtitleProviderView(state)
	}
	libraries, err := s.auth.Settings.SubtitleLibraries(ctx)
	if err != nil {
		return gen.SubtitleSettings{}, err
	}
	for _, library := range libraries {
		if s.subtitles != nil && s.subtitles.VideoLibrary(library.MediaType) {
			out.Libraries = append(out.Libraries, subtitleLibraryView(library))
		}
	}
	return out, nil
}

func subtitleProviderView(state settings.SubtitleProviderState) gen.SubtitleProviderState {
	view := gen.SubtitleProviderState{Key: state.Provider, Enabled: state.Enabled, HasCredentials: state.HasCredentials}
	for _, provider := range settings.SubtitleProviders {
		if provider.Key == state.Provider {
			view.Label, view.TvOnly = provider.Label, provider.TVOnly
			view.Account = nonEmpty(provider.Account)
		}
	}
	return view
}

func subtitleLibraryView(library settings.SubtitleLibrary) gen.SubtitleLibrary {
	profile := library.SubtitleProfile
	return gen.SubtitleLibrary{
		CategoryId: profile.CategoryID, Name: library.Name, MediaType: library.MediaType, Enabled: profile.Enabled, Languages: append([]string{}, profile.Languages...),
		Forced: gen.SubtitleLibraryForced(profile.Forced), HearingImpaired: gen.SubtitleLibraryHearingImpaired(profile.HearingImpaired), MinScore: profile.MinScore,
	}
}

// writeSubtitleProblem answers a settings error and reports whether it did; nil is no error.
func (s *Server) writeSubtitleProblem(w http.ResponseWriter, err error) bool {
	var problems config.Problems
	switch {
	case err == nil:
		return false
	case errors.As(err, &problems):
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", problems.Report("the subtitle settings", "Nothing was changed."))
	case errors.Is(err, settings.ErrNotFound):
		writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", "no such library or provider")
	default:
		writeError(w, s.logger, err)
	}
	return true
}

// GetSubtitleSettings answers the providers and the video libraries' profiles. Administrator only.
func (s *Server) GetSubtitleSettings(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}
	body, err := s.subtitleSettings(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, body)
}

// SetSubtitleProvider switches a provider and replaces its credentials when given. Administrator only.
func (s *Server) SetSubtitleProvider(w http.ResponseWriter, r *http.Request, provider string) {
	if !s.requireAdministrator(w, r) {
		return
	}
	var body gen.SubtitleProviderRequest
	if !s.decodeBody(w, r, maxUserBody, &body, "expected a JSON object") {
		return
	}
	var credentials *secrets.Secret
	if body.Credentials != nil {
		sealed := secrets.Secret(*body.Credentials)
		credentials = &sealed
	}
	if s.writeSubtitleProblem(w, s.auth.Settings.SetSubtitleProvider(r.Context(), provider, body.Enabled, credentials)) {
		return
	}
	states, err := s.auth.Settings.SubtitleProviderStates(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	for _, state := range states {
		if state.Provider == provider {
			writeJSON(w, s.logger, http.StatusOK, subtitleProviderView(state))
			return
		}
	}
	writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", "no such provider")
}

// SetSubtitleLibrary saves one video library's profile. Administrator only.
func (s *Server) SetSubtitleLibrary(w http.ResponseWriter, r *http.Request, categoryID int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	var body gen.SubtitleLibraryRow
	if !s.decodeBody(w, r, maxUserBody, &body, "expected a JSON object") {
		return
	}
	libraries, err := s.auth.Settings.SubtitleLibraries(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	at := slices.IndexFunc(libraries, func(library settings.SubtitleLibrary) bool { return library.CategoryID == categoryID })
	if at < 0 {
		writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", "no such library")
		return
	}
	library := libraries[at]
	if s.subtitles == nil || !s.subtitles.VideoLibrary(library.MediaType) {
		writeProblem(w, s.logger, http.StatusConflict, TypeConflict, "Not supported", "subtitles need a library of video")
		return
	}
	profile := settings.SubtitleProfile{
		CategoryID: categoryID, Enabled: body.Enabled, Languages: body.Languages, Forced: string(body.Forced), HearingImpaired: string(body.HearingImpaired), MinScore: body.MinScore,
	}
	if s.writeSubtitleProblem(w, s.auth.Settings.SetSubtitleProfile(r.Context(), profile)) {
		return
	}
	library.SubtitleProfile = profile
	writeJSON(w, s.logger, http.StatusOK, subtitleLibraryView(library))
}
