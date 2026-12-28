package apiserver

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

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
	// SyncOffsetMs is how far the sidecar was moved to meet the audio; nil when never measured.
	SyncOffsetMs *int64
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
	// MissingIn narrows it to one wanted subtitle ("en", "en.forced", "" for any); a page may be short while next is not 0.
	MissingIn(ctx context.Context, categoryID, afterID int64, language string, limit int) (items []MissingSubtitleRow, next int64, err error)
	// VideoLibrary says a library of the media type holds video, so subtitles apply to it.
	VideoLibrary(mediaType string) bool
	// SearchSubtitles asks the providers for one subtitle of a file of the work; failed names the providers that did not answer.
	// hearingImpaired is "ignore", "only" or "any", empty for the library profile's rule; rule is the one used.
	SearchSubtitles(ctx context.Context, workID, mediaObjectID int64, language string, forced bool, hearingImpaired string) (candidates []SubtitleCandidateRow, failed []string, rule string, err error)
	// DownloadSubtitle writes the chosen subtitle beside the file and answers the track it became.
	DownloadSubtitle(ctx context.Context, workID int64, choice SubtitleChoiceRow) (SubtitleTrackRow, error)
	// BlockSubtitle keeps a subtitle from being offered or chosen for the file again.
	BlockSubtitle(ctx context.Context, workID int64, choice SubtitleChoiceRow) error
}

// The ways a subtitle request fails that the caller can act on.
var (
	// ErrNoSuchSubtitleFile means the media object is no video file of the work.
	ErrNoSuchSubtitleFile = errors.New("apiserver: no such video file in the work")
	// ErrSubtitleTaken means a subtitle of that name already lies beside the video.
	ErrSubtitleTaken = errors.New("apiserver: the subtitle file already exists")
	// ErrSubtitleReadOnly means the video lies on a read-only root folder.
	ErrSubtitleReadOnly = errors.New("apiserver: the root folder is read-only")
	// ErrSubtitleProviderFailed means the provider could not deliver the subtitle.
	ErrSubtitleProviderFailed = errors.New("apiserver: the subtitle provider failed")
)

// SubtitleCandidateRow is one subtitle a provider offers, with how it scored.
type SubtitleCandidateRow struct {
	Provider, ID, Language, Release string
	Forced, HearingImpaired         bool
	HashMatch                       bool
	Downloads, Score                int
	Rejected                        string
	Components                      []SubtitleComponentRow
}

// SubtitleComponentRow is one part of a score.
type SubtitleComponentRow struct {
	Name   string
	Points int
}

// SubtitleChoiceRow names a subtitle chosen for one file.
type SubtitleChoiceRow struct {
	MediaObjectID           int64
	Provider, ID, Language  string
	Forced, HearingImpaired bool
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
		s.unavailable(w, "the library is not available")
		return false
	}
	roots, categories, err := s.workDetail.WorkPlaces(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		s.notFound(w, "no such work")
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
		s.notFound(w, "no such work")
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
		s.unavailable(w, "subtitles are not available")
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
				Source: source, FileName: strPtr(track.FileName), Language: strPtr(track.Language),
				Forced: track.Forced, HearingImpaired: track.HearingImpaired, Format: strPtr(track.Format), SyncOffsetMs: track.SyncOffsetMs,
			}
		}
		files[index] = gen.FileSubtitles{MediaObjectId: row.MediaObjectID, Path: path.Join(rootPath[row.RootFolderID], row.RelPath), Tracks: tracks}
	}
	writeJSON(w, s.logger, http.StatusOK, gen.WorkSubtitles{Files: files})
}

// missingSubtitlesMax bounds one page of videos without a wanted subtitle.
const missingSubtitlesMax = 200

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
		s.unavailable(w, "subtitles are not available")
		return
	}
	limit := min(max(derefOr(params.Limit, 50), 1), missingSubtitlesMax)
	rows, next, err := s.subtitles.Missing(r.Context(), id, derefOr(params.After, 0), limit)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	rows = onlyViewable(r.Context(), s, access, rows, func(row MissingSubtitleRow) int64 { return row.WorkID })
	body := gen.MissingSubtitles{Items: s.missingSubtitleViews(rows, 0)}
	if next != 0 {
		body.NextAfter = &next
	}
	writeJSON(w, s.logger, http.StatusOK, body)
}

func (s *Server) missingSubtitleViews(rows []MissingSubtitleRow, categoryID int64) []gen.MissingSubtitle {
	rootPath := map[int64]string{}
	for _, folder := range s.auth.Settings.Snapshot().RootFolders() {
		rootPath[folder.ID] = folder.Path
	}
	views := make([]gen.MissingSubtitle, len(rows))
	for index, row := range rows {
		wants := make([]struct {
			Forced   bool   `json:"forced"`
			Language string `json:"language"`
		}, len(row.Missing))
		for at, want := range row.Missing {
			wants[at].Forced, wants[at].Language = want.Forced, want.Language
		}
		views[index] = gen.MissingSubtitle{
			MediaObjectId: row.MediaObjectID, WorkId: row.WorkID, Title: row.Title, Path: path.Join(rootPath[row.RootFolderID], row.RelPath), Missing: wants,
		}
		if categoryID != 0 {
			views[index].CategoryId = &categoryID
		}
	}
	return views
}

// subtitleCursor says where a listing across libraries goes on: in library categoryID after file afterID.
func subtitleCursor(text string) (categoryID, afterID int64, ok bool) {
	if text == "" {
		return 0, 0, true
	}
	first, second, found := strings.Cut(text, ".")
	categoryID, firstErr := strconv.ParseInt(first, 10, 64)
	afterID, secondErr := strconv.ParseInt(second, 10, 64)
	return categoryID, afterID, found && firstErr == nil && secondErr == nil
}

// subtitleLibraries are the video libraries a listing covers, by id: the named library with its media types, else every one the caller may read.
func (s *Server) subtitleLibraries(access authz.Access, named *int64) ([]int64, error) {
	var library []int64
	if named != nil {
		var err error
		if _, library, err = s.libraryVisibility(access, named, true, settings.PermissionRead); err != nil {
			return nil, err
		}
	}
	var ids []int64
	for _, category := range access.Categories(settings.PermissionRead) {
		if (named == nil || slices.Contains(library, category.ID)) && s.subtitles.VideoLibrary(category.MediaType) {
			ids = append(ids, category.ID)
		}
	}
	slices.Sort(ids)
	return ids, nil
}

// ListSubtitlesMissing lists videos lacking a wanted subtitle across libraries, library by library.
func (s *Server) ListSubtitlesMissing(w http.ResponseWriter, r *http.Request, params gen.ListSubtitlesMissingParams) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.subtitles == nil {
		s.unavailable(w, "subtitles are not available")
		return
	}
	fromCategory, after, ok := subtitleCursor(derefOr(params.Cursor, ""))
	if !ok {
		s.badRequest(w, "the cursor is not one this list gave")
		return
	}
	libraries, err := s.subtitleLibraries(access, params.CategoryId)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	limit := min(max(derefOr(params.Limit, 50), 1), missingSubtitlesMax)
	page := gen.SubtitlesMissingPage{Items: []gen.MissingSubtitle{}}
	for at, categoryID := range libraries {
		if categoryID < fromCategory {
			continue
		}
		start := int64(0)
		if categoryID == fromCategory {
			start = after
		}
		rows, next, err := s.subtitles.MissingIn(r.Context(), categoryID, start, derefOr(params.Language, ""), limit-len(page.Items))
		if err != nil {
			writeError(w, s.logger, err)
			return
		}
		rows = onlyViewable(r.Context(), s, access, rows, func(row MissingSubtitleRow) int64 { return row.WorkID })
		page.Items = append(page.Items, s.missingSubtitleViews(rows, categoryID)...)
		cursor := ""
		if next != 0 {
			cursor = fmt.Sprintf("%d.%d", categoryID, next)
		} else if len(page.Items) >= limit && at+1 < len(libraries) {
			cursor = fmt.Sprintf("%d.0", libraries[at+1])
		}
		if cursor != "" {
			page.NextCursor = &cursor
			break
		}
	}
	writeJSON(w, s.logger, http.StatusOK, page)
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
			view.Account = strPtr(provider.Account)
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
		s.badRequest(w, problems.Report("the subtitle settings", "Nothing was changed."))
	case errors.Is(err, settings.ErrNotFound):
		s.notFound(w, "no such library or provider")
	case errors.Is(err, settings.ErrSecretsUnavailable):
		s.unavailable(w, "no encryption key is configured; an account cannot be stored")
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
	s.notFound(w, "no such provider")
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
		s.notFound(w, "no such library")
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

func (s *Server) subtitleWriteAllowed(w http.ResponseWriter, r *http.Request, id int64) bool {
	if s.subtitles == nil {
		s.unavailable(w, "subtitles are not available")
		return false
	}
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return false
	}
	if s.workDetail == nil {
		s.unavailable(w, "the library is not available")
		return false
	}
	return s.workPermitted(w, r, access, id, actionLevels[actionFetchSubtitles])
}

func (s *Server) writeSubtitleServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrNoSuchSubtitleFile):
		s.notFound(w, "no such video file in this work")
	case errors.Is(err, ErrSubtitleTaken):
		writeProblem(w, s.logger, http.StatusConflict, TypeConflict, "Already there", "a subtitle file of that name already lies beside the video")
	case errors.Is(err, ErrSubtitleReadOnly):
		writeProblem(w, s.logger, http.StatusConflict, TypeConflict, "Read-only", "the video is in a read-only root folder")
	case errors.Is(err, ErrSubtitleProviderFailed):
		writeProblem(w, s.logger, http.StatusBadGateway, TypeUnavailable, "Provider failed", "the subtitle provider could not deliver it")
	default:
		writeError(w, s.logger, err)
	}
}

var subtitleLanguage = regexp.MustCompile(`^[a-z]{2}$`)

// SearchSubtitles lists what the providers offer for one subtitle of a file, scored; the manual search dialog's answer.
func (s *Server) SearchSubtitles(w http.ResponseWriter, r *http.Request, id int64, params gen.SearchSubtitlesParams) {
	if !s.subtitleWriteAllowed(w, r, id) {
		return
	}
	if !subtitleLanguage.MatchString(params.Language) {
		s.badRequest(w, "language must be a two-letter code")
		return
	}
	override := ""
	if params.HearingImpaired != nil {
		override = string(*params.HearingImpaired)
	}
	rows, failed, rule, err := s.subtitles.SearchSubtitles(r.Context(), id, params.MediaObjectId, params.Language, params.Forced != nil && *params.Forced, override)
	if err != nil {
		s.writeSubtitleServiceError(w, err)
		return
	}
	out := gen.SubtitleSearch{HearingImpairedRule: gen.SubtitleSearchHearingImpairedRule(rule), Candidates: make([]gen.SubtitleCandidate, len(rows)), FailedProviders: append([]string{}, failed...)}
	for index, row := range rows {
		candidate := gen.SubtitleCandidate{
			Provider: row.Provider, Id: row.ID, Language: row.Language, Forced: row.Forced, HearingImpaired: row.HearingImpaired, HashMatch: row.HashMatch,
			Release: strPtr(row.Release), Downloads: row.Downloads, Score: row.Score,
		}
		if row.Rejected != "" {
			rejected := gen.SubtitleCandidateRejected(row.Rejected)
			candidate.Rejected = &rejected
		}
		for _, component := range row.Components {
			candidate.Components = append(candidate.Components, struct {
				Name   string `json:"name"`
				Points int    `json:"points"`
			}{component.Name, component.Points})
		}
		if candidate.Components == nil {
			candidate.Components = []struct {
				Name   string `json:"name"`
				Points int    `json:"points"`
			}{}
		}
		out.Candidates[index] = candidate
	}
	writeJSON(w, s.logger, http.StatusOK, out)
}

func (s *Server) readSubtitleChoice(w http.ResponseWriter, r *http.Request) (SubtitleChoiceRow, bool) {
	var body gen.SubtitleChoice
	if !s.decodeBody(w, r, maxUserBody, &body, "expected a JSON object") {
		return SubtitleChoiceRow{}, false
	}
	if !subtitleLanguage.MatchString(body.Language) || body.Provider == "" || body.Id == "" {
		s.badRequest(w, "a subtitle needs a provider, an id and a two-letter language")
		return SubtitleChoiceRow{}, false
	}
	return SubtitleChoiceRow{
		MediaObjectID: body.MediaObjectId, Provider: body.Provider, ID: body.Id, Language: body.Language,
		Forced: body.Forced != nil && *body.Forced, HearingImpaired: body.HearingImpaired != nil && *body.HearingImpaired,
	}, true
}

// DownloadSubtitle writes a chosen subtitle beside its video.
func (s *Server) DownloadSubtitle(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.subtitleWriteAllowed(w, r, id) {
		return
	}
	choice, ok := s.readSubtitleChoice(w, r)
	if !ok {
		return
	}
	track, err := s.subtitles.DownloadSubtitle(r.Context(), id, choice)
	if err != nil {
		s.writeSubtitleServiceError(w, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, gen.SubtitleTrack{
		Source: gen.SubtitleTrackSourceSidecar, FileName: strPtr(track.FileName), Language: strPtr(track.Language),
		Forced: track.Forced, HearingImpaired: track.HearingImpaired, Format: strPtr(track.Format), SyncOffsetMs: track.SyncOffsetMs,
	})
}

// BlockSubtitle keeps a subtitle from being offered for the file again.
func (s *Server) BlockSubtitle(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.subtitleWriteAllowed(w, r, id) {
		return
	}
	choice, ok := s.readSubtitleChoice(w, r)
	if !ok {
		return
	}
	if err := s.subtitles.BlockSubtitle(r.Context(), id, choice); err != nil {
		s.writeSubtitleServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
