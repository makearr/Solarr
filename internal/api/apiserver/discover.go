package apiserver

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/parallel"
)

// ErrDiscoverUnsupportedMediaType reports a library whose media type cannot add, or a candidate it cannot add.
var ErrDiscoverUnsupportedMediaType = errors.New("apiserver: no search provider for this category's media type")

// AddCandidateRow is one thing a lookup found.
type AddCandidateRow struct {
	Kind, Provider, ExternalID, Title     string
	Subtitle, Overview, PosterURL, Status string
	Year                                  int64
	// LibraryID is the work or person already held for it, 0 when new.
	LibraryID int64
	// Refusal says why the library would refuse the add (spoken_word); empty when it would not.
	Refusal string
	// Suggestion is the library it belongs in by the libraries' rules; nil when none says.
	Suggestion *LibrarySuggestion
}

// AddWorkRequest is one add a person asked for; Kind empty is the type's first.
type AddWorkRequest struct {
	CategoryID, UserID         int64
	Kind, Provider, ExternalID string
	Monitored                  bool
	MonitorOption              string
	Specials                   bool
	ProfileID                  *int64
	Search                     bool
	RootFolderID               *int64
}

// AddWorkResult is what an add stored; Searching says the type started looking for it.
type AddWorkResult struct {
	Kind             string
	WorkID, PersonID int64
	Searching        bool
}

// AddedWork is an item just added here, as an *Arr companion needs to know it.
type AddedWork struct {
	WorkID, CategoryID                int64
	Kind, Provider, ExternalID, Title string
	// Monitored, MonitorOption, Specials and Search are what the add dialog chose, which the *Arr is told the same.
	Monitored     bool
	MonitorOption string
	Specials      bool
	Search        bool
}

// ArrCompanion tells the connected *Arr about an item just added, when Solarr runs as its companion. Best effort:
// the add has already happened.
type ArrCompanion interface {
	Added(ctx context.Context, added AddedWork) error
}

// WorkAdder looks works up at a library's type's sources and adds one (ADR-56's per-library half). Defined here and
// implemented by the caller: ErrQueryTooShort under the floor, ErrDiscoverUnsupportedMediaType for a type that
// cannot add, ErrInvalidChoice for a kind the type does not have.
type WorkAdder interface {
	Lookup(ctx context.Context, categoryID int64, kind, query string, limit int) ([]AddCandidateRow, error)
	Add(ctx context.Context, request AddWorkRequest) (AddWorkResult, error)
	// Describe is one lookup result as its providers describe it, nothing stored.
	Describe(ctx context.Context, categoryID int64, kind, provider, externalID string) (WorkPreviewRow, error)
}

// WorkPreviewRow is a work as its providers describe it before the library holds it; Facts' keys are the interface's to word.
type WorkPreviewRow struct {
	Title, Subtitle, Tagline, Overview, PosterURL, Status string
	Year                                                  int64
	Genres                                                []string
	Facts                                                 []PreviewFactRow
	Ratings                                               []PreviewRatingRow
	People                                                []PreviewPersonRow
	Groups                                                []PreviewGroupRow
}

// PreviewFactRow is one labelled value of a preview.
type PreviewFactRow struct{ Key, Value string }

// PreviewRatingRow is one provider's score on a ten-point scale.
type PreviewRatingRow struct {
	Provider string
	Score    float64
	Votes    int64
}

// PreviewPersonRow is one cast or crew member of a preview.
type PreviewPersonRow struct{ Name, Role, Character, ImageURL string }

// PreviewGroupRow is one group of parts: a season, a disc.
type PreviewGroupRow struct {
	Number int
	Title  string
	Parts  []PreviewPartRow
}

// PreviewPartRow is one part of a group.
type PreviewPartRow struct {
	Number, Title, Date string
	DurationSec         int
}

func (s *Server) routeLookupWorks(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	categoryID, err := strconv.ParseInt(query.Get("category_id"), 10, 64)
	if err != nil {
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", "category_id is required and must be a number")
		return
	}
	params := gen.LookupWorksParams{CategoryId: categoryID, Q: query.Get("q")}
	if raw := query.Get("kind"); raw != "" {
		params.Kind = &raw
	}
	if raw := query.Get("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil {
			writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", "limit must be a number")
			return
		}
		params.Limit = &limit
	}
	s.LookupWorks(w, r, params)
}

// LookupWorks answers a library's type's sources; read on the library.
func (s *Server) LookupWorks(w http.ResponseWriter, r *http.Request, params gen.LookupWorksParams) {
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
	if s.workAdder == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "adding is not available")
		return
	}
	limit := min(derefOr(params.Limit, 20), 100)
	found, err := s.workAdder.Lookup(r.Context(), params.CategoryId, derefOr(params.Kind, ""), params.Q, max(limit, 1))
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	ignored, err := s.ignoredIn(r.Context(), category.MediaType)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	views := make([]gen.AddCandidate, len(found))
	for i, candidate := range found {
		views[i] = gen.AddCandidate{
			Kind: candidate.Kind, Provider: candidate.Provider, ExternalId: candidate.ExternalID, Title: candidate.Title,
			Subtitle: strPtr(candidate.Subtitle), Overview: strPtr(candidate.Overview), PosterUrl: strPtr(candidate.PosterURL),
			Status: strPtr(candidate.Status),
		}
		if candidate.Year > 0 {
			views[i].Year = &candidate.Year
		}
		if candidate.LibraryID != 0 {
			views[i].LibraryId = &candidate.LibraryID
		}
		if candidate.Refusal != "" {
			refusal := gen.AddCandidateRefusal(candidate.Refusal)
			views[i].Refusal = &refusal
		}
		if ignored[ignoredKey(candidate.Provider, candidate.ExternalID)] {
			yes := true
			views[i].Ignored = &yes
		}
		// Only a library the caller may add to is suggested.
		if suggestion := candidate.Suggestion; suggestion != nil {
			if _, err := access.Category(suggestion.CategoryID, settings.PermissionRequest); err == nil {
				view := suggestionView(*suggestion)
				views[i].Suggestion = &view
			}
		}
	}
	writeJSON(w, s.logger, http.StatusOK, views)
}

func (s *Server) routeDescribeWork(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	categoryID, err := strconv.ParseInt(query.Get("category_id"), 10, 64)
	if err != nil || query.Get("provider") == "" || query.Get("external_id") == "" {
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", "category_id, provider and external_id are required")
		return
	}
	params := gen.DescribeWorkParams{CategoryId: categoryID, Provider: query.Get("provider"), ExternalId: query.Get("external_id")}
	if raw := query.Get("kind"); raw != "" {
		params.Kind = &raw
	}
	s.DescribeWork(w, r, params)
}

// DescribeWork answers one lookup result as its providers describe it; read on the library.
func (s *Server) DescribeWork(w http.ResponseWriter, r *http.Request, params gen.DescribeWorkParams) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if _, err := access.Category(params.CategoryId, settings.PermissionRead); err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.workAdder == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "adding is not available")
		return
	}
	row, err := s.workAdder.Describe(r.Context(), params.CategoryId, derefOr(params.Kind, ""), params.Provider, params.ExternalId)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, workPreviewView(row))
}

func workPreviewView(row WorkPreviewRow) gen.WorkPreview {
	view := gen.WorkPreview{
		Title: row.Title, Subtitle: strPtr(row.Subtitle), Tagline: strPtr(row.Tagline), Overview: strPtr(row.Overview),
		PosterUrl: strPtr(row.PosterURL), Status: strPtr(row.Status), Genres: row.Genres,
		Facts: []gen.WorkPreviewFact{}, Ratings: []gen.WorkPreviewRating{}, People: []gen.WorkPreviewPerson{}, Groups: []gen.WorkPreviewGroup{},
	}
	if view.Genres == nil {
		view.Genres = []string{}
	}
	if row.Year > 0 {
		view.Year = &row.Year
	}
	for _, fact := range row.Facts {
		view.Facts = append(view.Facts, gen.WorkPreviewFact{Key: fact.Key, Value: fact.Value})
	}
	for _, rating := range row.Ratings {
		view.Ratings = append(view.Ratings, gen.WorkPreviewRating{Provider: rating.Provider, Score: rating.Score, Votes: rating.Votes})
	}
	for _, person := range row.People {
		view.People = append(view.People, gen.WorkPreviewPerson{Name: person.Name, Role: person.Role, Character: strPtr(person.Character), ImageUrl: strPtr(person.ImageURL)})
	}
	for _, group := range row.Groups {
		out := gen.WorkPreviewGroup{Number: group.Number, Title: strPtr(group.Title), Parts: []gen.WorkPreviewPart{}}
		for _, part := range group.Parts {
			item := gen.WorkPreviewPart{Number: part.Number, Title: part.Title, Date: strPtr(part.Date)}
			if part.DurationSec > 0 {
				item.DurationSec = &part.DurationSec
			}
			out.Parts = append(out.Parts, item)
		}
		view.Groups = append(view.Groups, out)
	}
	return view
}

// AddWork adds a candidate to a library as intent, never a download; manage on the library, as adding always needed.
func (s *Server) AddWork(w http.ResponseWriter, r *http.Request) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	var body gen.AddWorkRequest
	if !s.decodeBody(w, r, maxImportBody, &body, "the request body could not be read") {
		return
	}
	if body.Provider == "" || body.ExternalId == "" {
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", "provider and external_id are required")
		return
	}
	if body.QualityProfileId != nil {
		if _, found := s.auth.Settings.Snapshot().QualityProfile(*body.QualityProfileId); !found {
			writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", "quality_profile_id does not exist")
			return
		}
	}
	if permission := access.Permission(body.CategoryId); !permission.AtLeast(settings.PermissionManage) {
		if _, err := access.Category(body.CategoryId, settings.PermissionRequest); err != nil {
			writeError(w, s.logger, err)
			return
		}
		s.fileRequest(w, r, access, body)
		return
	}
	if s.workAdder == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "adding is not available")
		return
	}
	result, err := s.performAdd(r.Context(), access.UserID(), body)
	if err != nil {
		s.writeAddError(w, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, addWorkView(result))
}

// addFailure marks an error that came from applying the form's tags and facets, which the Edit dialog's own save words.
type addFailure struct{ error }

// performAdd adds what the form asked for as the user named, then gives it the tags and facets the form carried.
func (s *Server) performAdd(ctx context.Context, userID int64, body gen.AddWorkRequest) (AddWorkResult, error) {
	result, err := s.workAdder.Add(ctx, AddWorkRequest{
		CategoryID: body.CategoryId, UserID: userID, Kind: derefOr(body.Kind, ""), Provider: body.Provider,
		ExternalID: body.ExternalId, Monitored: derefOr(body.Monitored, true), MonitorOption: derefOr(body.MonitorOption, ""),
		Specials: derefOr(body.Specials, false), ProfileID: body.QualityProfileId, Search: derefOr(body.Search, false),
		RootFolderID: body.RootFolderId,
	})
	if err != nil {
		return AddWorkResult{}, err
	}
	if err := s.applyAddExtras(ctx, result.WorkID, body); err != nil {
		return AddWorkResult{}, addFailure{err}
	}
	s.tellCompanion(ctx, result, body)
	return result, nil
}

// tellCompanion lets the connected *Arr know about an add, out of the request: a failure is logged, never the add's.
func (s *Server) tellCompanion(ctx context.Context, result AddWorkResult, body gen.AddWorkRequest) {
	if s.arrCompanion == nil || result.WorkID == 0 {
		return
	}
	added := AddedWork{
		WorkID: result.WorkID, CategoryID: body.CategoryId, Kind: result.Kind, Provider: body.Provider,
		ExternalID: body.ExternalId, Title: derefOr(body.Title, ""),
		Monitored: derefOr(body.Monitored, true), MonitorOption: derefOr(body.MonitorOption, ""),
		Specials: derefOr(body.Specials, false), Search: derefOr(body.Search, false),
	}
	background := context.WithoutCancel(ctx)
	go func() {
		withLimit, cancel := context.WithTimeout(background, time.Minute)
		defer cancel()
		if err := parallel.Protect(func() error { return s.arrCompanion.Added(withLimit, added) }); err != nil {
			s.logger.Warn("arr companion: the *Arr was not told about an add", "work_id", added.WorkID, "error", err)
		}
	}()
}

func (s *Server) writeAddError(w http.ResponseWriter, err error) {
	var failure addFailure
	if errors.As(err, &failure) {
		s.writeWorkEditError(w, failure.error)
		return
	}
	writeError(w, s.logger, err)
}

func addWorkView(result AddWorkResult) gen.AddWorkResult {
	view := gen.AddWorkResult{Kind: result.Kind, Searching: result.Searching}
	if result.WorkID != 0 {
		view.WorkId = &result.WorkID
	}
	if result.PersonID != 0 {
		view.PersonId = &result.PersonID
	}
	return view
}

// applyAddExtras gives a work just added the tags and editable facets the add form carried, through the Edit dialog's own save.
func (s *Server) applyAddExtras(ctx context.Context, workID int64, body gen.AddWorkRequest) error {
	fields := derefOr(body.Fields, nil)
	if workID == 0 || s.workEditor == nil || (len(fields) == 0 && body.TargetId == nil && (body.Tags == nil || len(*body.Tags) == 0)) {
		return nil
	}
	edit, err := s.workEditor.GetWorkEdit(ctx, workID)
	if err != nil {
		return err
	}
	for _, name := range derefOr(body.Tags, nil) {
		if !slices.Contains(edit.Tags, name) {
			edit.Tags = append(edit.Tags, name)
		}
	}
	if body.TargetId != nil {
		edit.TargetID = body.TargetId
	}
	edit.Fields = maps.Clone(edit.Fields)
	if edit.Fields == nil {
		edit.Fields = map[string]string{}
	}
	maps.Copy(edit.Fields, fields)
	return s.workEditor.SaveWorkEdit(ctx, workID, edit)
}
