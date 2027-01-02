package apiserver

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
)

// ErrRowNotOffered is an own row no source of the library can answer.
var ErrRowNotOffered = errors.New("this library's sources cannot answer that row")

// DiscoverRowFilter is what an own row asks for; a zero field does not narrow.
type DiscoverRowFilter struct {
	Genre      string  `json:"genre"`
	YearFrom   int     `json:"year_from"`
	YearTo     int     `json:"year_to"`
	Language   string  `json:"language"`
	Country    string  `json:"country"`
	MinRating  float64 `json:"min_rating"`
	MinVotes   int64   `json:"min_votes"`
	MaxVotes   int64   `json:"max_votes"`
	RecentDays int     `json:"recent_days"`
	Person     string  `json:"person"`
	Studio     string  `json:"studio"`
	Service    string  `json:"service"`
	Region     string  `json:"region"`
	Similar    string  `json:"similar"`
	Sort       string  `json:"sort"`
}

// DiscoverPoolRow is an own row as the pool lists it: what its sources named, and with MatchPool whatever else matches.
type DiscoverPoolRow struct {
	List                   string
	MatchPool              bool
	Genre, Language, Order string
	YearFrom, YearTo       int64
	MinRating              float64
	MinVotes, MaxVotes     int64
}

// DiscoverOption is one choice for a field of an own row.
type DiscoverOption struct{ ID, Name, Detail string }

// DiscoverRows is what own rows read; implemented in cmd/solarr/app.
type DiscoverRows interface {
	// Fields names what a row of the library can be built from, and the genres to choose from.
	Fields(ctx context.Context, categoryID int64) (fields []string, genres []DiscoverOption, err error)
	Options(ctx context.Context, userID, categoryID int64, field, query, region string) ([]DiscoverOption, error)
	// Read brings the pool up to date for the row and says how to list it.
	Read(ctx context.Context, categoryID int64, filter DiscoverRowFilter) (DiscoverPoolRow, error)
}

// ownRowPrefix marks the pool's lists of own rows, which are no list a library enables.
const ownRowPrefix = "row:"

func listTypes(types []string) []string {
	return nonNil(slices.DeleteFunc(slices.Clone(types), func(one string) bool { return strings.HasPrefix(one, ownRowPrefix) }))
}

// rowLibraryAccess is the caller's access when own rows are wired and they may read the library.
func (s *Server) rowLibraryAccess(w http.ResponseWriter, r *http.Request, categoryID int64) (authz.Access, bool) {
	access, ok := s.discoverReady(w, r)
	if !ok {
		return authz.Access{}, false
	}
	if _, err := access.Category(categoryID, settings.PermissionRead); err != nil {
		writeError(w, s.logger, err)
		return authz.Access{}, false
	}
	if s.discoverRows == nil {
		s.notFound(w, "own rows are not available")
		return authz.Access{}, false
	}
	return access, true
}

func (s *Server) writeRowError(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrRowNotOffered) {
		s.badRequest(w, ErrRowNotOffered.Error())
		return
	}
	writeError(w, s.logger, err)
}

func optionViews(options []DiscoverOption) []gen.DiscoverOption {
	out := make([]gen.DiscoverOption, len(options))
	for index, one := range options {
		out[index] = gen.DiscoverOption{Id: one.ID, Name: one.Name, Detail: one.Detail}
	}
	return out
}

// GetDiscoverRowFields answers what an own row of a library can be built from.
func (s *Server) GetDiscoverRowFields(w http.ResponseWriter, r *http.Request, params gen.GetDiscoverRowFieldsParams) {
	if _, ok := s.rowLibraryAccess(w, r, params.CategoryId); !ok {
		return
	}
	fields, genres, err := s.discoverRows.Fields(r.Context(), params.CategoryId)
	if err != nil {
		s.writeRowError(w, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, gen.DiscoverRowFields{Fields: nonNil(fields), Genres: optionViews(genres)})
}

// ListDiscoverRowOptions answers the choices of one field of an own row.
func (s *Server) ListDiscoverRowOptions(w http.ResponseWriter, r *http.Request, params gen.ListDiscoverRowOptionsParams) {
	access, ok := s.rowLibraryAccess(w, r, params.CategoryId)
	if !ok {
		return
	}
	options, err := s.discoverRows.Options(r.Context(), access.UserID(), params.CategoryId, string(params.Field), derefOr(params.Q, ""), derefOr(params.Region, ""))
	if err != nil {
		s.writeRowError(w, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, optionViews(options))
}

// ReadDiscoverRow answers a page of one own row.
func (s *Server) ReadDiscoverRow(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CategoryID int64             `json:"category_id"`
		Filter     DiscoverRowFilter `json:"filter"`
		Cursor     string            `json:"cursor"`
		Limit      int               `json:"limit"`
	}
	if !s.decodeBody(w, r, maxUserBody, &body, "expected a JSON object") {
		return
	}
	access, ok := s.rowLibraryAccess(w, r, body.CategoryID)
	if !ok {
		return
	}
	query := DiscoverQuery{CategoryIDs: []int64{body.CategoryID}, UserID: access.UserID()}
	if body.Cursor != "" {
		cursor, valid := decodeDiscoverCursor(body.Cursor)
		if !valid {
			s.badRequest(w, "cursor is not one this server gave")
			return
		}
		query.HasCursor, query.AfterRank, query.AfterID = true, cursor.Rank, cursor.ID
	}
	row, err := s.discoverRows.Read(r.Context(), body.CategoryID, body.Filter)
	if err != nil {
		s.writeRowError(w, err)
		return
	}
	query.Row = &row
	limit := body.Limit
	if limit == 0 {
		limit = 40
	}
	items, resume, err := s.visibleRecommendations(r.Context(), viewerAgeOf(access), query, int64(min(max(limit, 1), 100)))
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	page := gen.RecommendationPage{Items: []gen.Recommendation{}}
	if resume != nil {
		next := encodeDiscoverCursor(*resume)
		page.NextCursor = &next
	}
	for _, item := range items {
		page.Items = append(page.Items, recommendationView(item))
	}
	writeJSON(w, s.logger, http.StatusOK, page)
}
