package apiserver

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/platform/paginate"
)

// ErrOrganisationNotFound reports an organisation no library the caller may read knows of: 404, never 403.
var ErrOrganisationNotFound = errors.New("apiserver: organisation not found")

// ErrTagNotFound reports an unknown tag.
var ErrTagNotFound = errors.New("apiserver: tag not found")

// ErrWorkUnknown reports an unknown item.
var ErrWorkUnknown = errors.New("apiserver: work not found")

// OrganisationsReader lists and reads the labels, networks, studios and publishers of every media type.
type OrganisationsReader interface {
	ListOrganisations(ctx context.Context, query PeopleQuery, after paginate.TextCursor, limit int) ([]gen.OrganisationEntry, error)
	// GetOrganisation answers one no library in visible knows of with ErrOrganisationNotFound.
	GetOrganisation(ctx context.Context, id int64, visible []int64) (gen.OrganisationDetail, error)
	// OrganisationCredits answers one page of its works in visible's libraries from an opaque cursor ("" is the first page),
	// and the next page's cursor, "" on the last.
	OrganisationCredits(ctx context.Context, id int64, visible []int64, cursor string, limit int) ([]PersonCreditRow, string, error)
}

// routeListOrganisations parses the query string into the generated parameters.
func (s *Server) routeListOrganisations(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	var params gen.ListOrganisationsParams
	if raw := query.Get("category"); raw != "" {
		category, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", "category must be a number")
			return
		}
		params.Category = &category
	}
	if raw := query.Get("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil {
			writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", "limit must be a number")
			return
		}
		params.Limit = &limit
	}
	if raw := query.Get("monitored"); raw != "" {
		monitored, err := strconv.ParseBool(raw)
		if err != nil {
			writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", "monitored must be true or false")
			return
		}
		params.Monitored = &monitored
	}
	if raw := query.Get("favorite"); raw == "true" {
		favorite := true
		params.Favorite = &favorite
	}
	for name, target := range map[string]**string{"cursor": &params.Cursor, "from": &params.From, "q": &params.Q, "role": &params.Role} {
		if raw := query.Get(name); raw != "" {
			*target = &raw
		}
	}
	if raw := query.Get("sort"); raw != "" {
		sort := gen.ListOrganisationsParamsSort(raw)
		params.Sort = &sort
	}
	if raw := query.Get("dir"); raw != "" {
		dir := gen.ListOrganisationsParamsDir(raw)
		params.Dir = &dir
	}
	status, ok := s.readListStatus(w, r)
	if !ok {
		return
	}
	if status != "" {
		typed := gen.ListOrganisationsParamsStatus(status)
		params.Status = &typed
	}
	s.ListOrganisations(w, r, params)
}

// ListOrganisations answers a page of organisations of one library, or of every library the caller may read.
func (s *Server) ListOrganisations(w http.ResponseWriter, r *http.Request, params gen.ListOrganisationsParams) {
	if s.organisations == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "organisations are not available")
		return
	}
	cursor, err := paginate.DecodeText(derefOr(params.Cursor, ""))
	if err != nil {
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", err.Error())
		return
	}
	limit := paginate.ClampLimit(derefOr(params.Limit, 0))
	visible, ok := s.personVisibility(w, r)
	if !ok {
		return
	}
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	query := PeopleQuery{
		Visible: visible, Category: derefOr(params.Category, 0), Monitored: params.Monitored, NameContains: derefOr(params.Q, ""),
		Sort:           string(derefOr(params.Sort, gen.ListOrganisationsParamsSortName)),
		FavoriteUserID: favoriteViewer(params.Favorite, access), Status: enumString(params.Status),
		Desc: derefOr(params.Dir, gen.ListOrganisationsParamsDirAsc) == gen.ListOrganisationsParamsDirDesc,
	}
	for _, role := range strings.Split(derefOr(params.Role, ""), ",") {
		if role = strings.TrimSpace(role); role != "" {
			query.Roles = append(query.Roles, role)
		}
	}
	if query.Category != 0 && !slices.Contains(visible, query.Category) {
		writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", "no such library")
		return
	}
	query.Visible, query.Category = s.spanSections(query.Visible, query.Category)
	if cursor.Sort == "" && cursor.ID == 0 && params.From != nil && !query.Desc && query.Sort == string(gen.ListOrganisationsParamsSortName) {
		cursor = paginate.TextCursor{Sort: *params.From}
	}
	rows, err := s.organisations.ListOrganisations(r.Context(), query, cursor, limit+1)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	page := gen.OrganisationPage{Items: rows}
	if len(rows) > limit {
		page.Items = rows[:limit]
		last := page.Items[limit-1]
		sortValue := last.SortName
		switch query.Sort {
		case string(gen.ListOrganisationsParamsSortWorks):
			sortValue = strconv.FormatInt(last.Works, 10)
		case string(gen.ListOrganisationsParamsSortLatest):
			sortValue = strconv.Itoa(derefOr(last.Latest, 0))
		}
		next := paginate.TextCursor{Sort: sortValue, ID: last.Id}.Encode()
		page.NextCursor = &next
	}
	writeJSON(w, s.logger, http.StatusOK, page)
}

// GetOrganisation answers one organisation with its works in every library the caller may read.
func (s *Server) GetOrganisation(w http.ResponseWriter, r *http.Request, id int64) {
	if s.organisations == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "organisations are not available")
		return
	}
	visible, ok := s.personVisibility(w, r)
	if !ok {
		return
	}
	detail, err := s.organisations.GetOrganisation(r.Context(), id, visible)
	if errors.Is(err, ErrOrganisationNotFound) {
		writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", "no such organisation")
		return
	}
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	credits, next, err := s.visibleCreditPage(r.Context(), access, func(ctx context.Context, cursor string, limit int) ([]PersonCreditRow, string, error) {
		return s.organisations.OrganisationCredits(ctx, id, visible, cursor, limit)
	}, "", creditsPageSize)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	detail.Credits = creditViews(credits, s.wall.Now())
	if next != "" {
		detail.CreditsNextCursor = &next
	}
	writeJSON(w, s.logger, http.StatusOK, detail)
}

// ListOrganisationCredits answers the next page of an organisation's works.
func (s *Server) ListOrganisationCredits(w http.ResponseWriter, r *http.Request, id int64, params gen.ListOrganisationCreditsParams) {
	if s.organisations == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "organisations are not available")
		return
	}
	visible, ok := s.personVisibility(w, r)
	if !ok {
		return
	}
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	credits, next, err := s.visibleCreditPage(r.Context(), access, func(ctx context.Context, cursor string, limit int) ([]PersonCreditRow, string, error) {
		return s.organisations.OrganisationCredits(ctx, id, visible, cursor, limit)
	}, derefOr(params.Cursor, ""), creditPageLimit(params.Limit))
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	page := gen.CreditPage{Credits: creditViews(credits, s.wall.Now())}
	if next != "" {
		page.NextCursor = &next
	}
	writeJSON(w, s.logger, http.StatusOK, page)
}
