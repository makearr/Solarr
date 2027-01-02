package apiserver

import (
	"context"
	"encoding/json"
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
	Genre      string  `json:"genre,omitempty"`
	YearFrom   int     `json:"year_from,omitempty"`
	YearTo     int     `json:"year_to,omitempty"`
	Language   string  `json:"language,omitempty"`
	Country    string  `json:"country,omitempty"`
	MinRating  float64 `json:"min_rating,omitempty"`
	MinVotes   int64   `json:"min_votes,omitempty"`
	MaxVotes   int64   `json:"max_votes,omitempty"`
	RecentDays int     `json:"recent_days,omitempty"`
	Person     string  `json:"person,omitempty"`
	Studio     string  `json:"studio,omitempty"`
	Service    string  `json:"service,omitempty"`
	Region     string  `json:"region,omitempty"`
	Similar    string  `json:"similar,omitempty"`
	Sort       string  `json:"sort,omitempty"`
	Network    string  `json:"network,omitempty"`
	NewSeason  bool    `json:"new_season,omitempty"`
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
	// NewSeasons are the library's held works with a new or announced season.
	NewSeasons(ctx context.Context, categoryID int64) ([]DiscoverItem, error)
	// Preview answers what a row would add by itself now; nothing is added.
	Preview(ctx context.Context, row settings.DiscoverAutoRow) ([]DiscoverPreviewItem, error)
	// Added is the latest works rows added by themselves.
	Added(ctx context.Context) ([]DiscoverRowAddition, error)
}

// DiscoverRowAddition is one work a row added by itself.
type DiscoverRowAddition struct {
	RowID, CategoryID, WorkID, AddedAt int64
	Title                              string
	Held                               bool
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
	if body.Filter.NewSeason {
		s.writeNewSeasons(w, r, viewerAgeOf(access), body.CategoryID, body.Cursor, body.Limit)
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

// writeNewSeasons pages through the held works with a new season; the cursor carries how many were read.
func (s *Server) writeNewSeasons(w http.ResponseWriter, r *http.Request, age *ViewerAge, categoryID int64, cursor string, limit int) {
	var from int64
	if cursor != "" {
		read, valid := decodeDiscoverCursor(cursor)
		if !valid || read.ID < 0 {
			s.badRequest(w, "cursor is not one this server gave")
			return
		}
		from = read.ID
	}
	items, err := s.discoverRows.NewSeasons(r.Context(), categoryID)
	if err != nil {
		s.writeRowError(w, err)
		return
	}
	items = withinAge(age, items)
	if limit == 0 {
		limit = 40
	}
	limit = min(max(limit, 1), 100)
	page := gen.RecommendationPage{Items: []gen.Recommendation{}}
	from = min(from, int64(len(items)))
	end := min(from+int64(limit), int64(len(items)))
	if end < int64(len(items)) {
		next := encodeDiscoverCursor(DiscoverItem{ID: end})
		page.NextCursor = &next
	}
	for _, item := range items[from:end] {
		page.Items = append(page.Items, recommendationView(item))
	}
	writeJSON(w, s.logger, http.StatusOK, page)
}

// autoRowView is a stored row as the API answers it.
func autoRowView(row settings.DiscoverAutoRow) (discoverAutoRow, error) {
	out := discoverAutoRow{ID: row.ID, CategoryID: row.CategoryID, Name: row.Name, RowKey: row.RowKey, PerDay: row.PerDay, MinRating: row.MinRating, Search: row.Search}
	return out, json.Unmarshal([]byte(row.FilterJSON), &out.Filter)
}

// discoverAutoRow is the API's form of a row that adds by itself.
type discoverAutoRow struct {
	ID         int64             `json:"id,omitempty"`
	CategoryID int64             `json:"category_id"`
	Name       string            `json:"name"`
	RowKey     string            `json:"row_key,omitempty"`
	Filter     DiscoverRowFilter `json:"filter"`
	PerDay     int64             `json:"per_day"`
	MinRating  float64           `json:"min_rating"`
	Search     bool              `json:"search"`
}

// autoRowBody reads a row an administrator sent; otherwise the problem is written and false returned.
func (s *Server) autoRowBody(w http.ResponseWriter, r *http.Request) (settings.DiscoverAutoRow, bool) {
	var body discoverAutoRow
	if !s.decodeBody(w, r, maxUserBody, &body, "expected a JSON object") {
		return settings.DiscoverAutoRow{}, false
	}
	filter, err := json.Marshal(body.Filter)
	if err != nil {
		writeError(w, s.logger, err)
		return settings.DiscoverAutoRow{}, false
	}
	row := settings.DiscoverAutoRow{ID: body.ID, CategoryID: body.CategoryID, Name: body.Name, RowKey: body.RowKey, FilterJSON: string(filter), PerDay: body.PerDay, MinRating: body.MinRating, Search: body.Search}
	if problems := settings.ValidateDiscoverAutoRow(row); len(problems) > 0 {
		s.badRequest(w, problems.Report("the row", "Nothing was changed."))
		return settings.DiscoverAutoRow{}, false
	}
	if s.discoverRows == nil {
		s.notFound(w, "own rows are not available")
		return settings.DiscoverAutoRow{}, false
	}
	return row, true
}

// GetDiscoverAutoRows answers the rows that add by themselves and what they added. Administrator only.
func (s *Server) GetDiscoverAutoRows(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.discoverRows == nil {
		s.notFound(w, "own rows are not available")
		return
	}
	stored, err := s.auth.Settings.DiscoverAutoRows(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	added, err := s.discoverRows.Added(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	out := struct {
		Rows  []discoverAutoRow         `json:"rows"`
		Added []gen.DiscoverRowAddition `json:"added"`
	}{Rows: []discoverAutoRow{}, Added: []gen.DiscoverRowAddition{}}
	for _, one := range stored {
		view, err := autoRowView(one)
		if err != nil {
			writeError(w, s.logger, err)
			return
		}
		out.Rows = append(out.Rows, view)
	}
	for _, one := range added {
		out.Added = append(out.Added, gen.DiscoverRowAddition{RowId: one.RowID, CategoryId: one.CategoryID, WorkId: one.WorkID, AddedAt: one.AddedAt, Title: one.Title, Held: one.Held})
	}
	writeJSON(w, s.logger, http.StatusOK, out)
}

// SetDiscoverAutoRow saves a row and refreshes its library, which adds what it matches. Administrator only.
func (s *Server) SetDiscoverAutoRow(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}
	row, ok := s.autoRowBody(w, r)
	if !ok {
		return
	}
	id, err := s.auth.Settings.SaveDiscoverAutoRow(r.Context(), row)
	if errors.Is(err, settings.ErrNotFound) {
		s.notFound(w, "no such library or row")
		return
	}
	if err != nil {
		s.writeSettingsProblem(w, err, "Bad request", "the row", "Nothing was changed.")
		return
	}
	row.ID = id
	if !s.queueDiscoverRefresh(w, r, row.CategoryID) {
		return
	}
	view, err := autoRowView(row)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, view)
}

// PreviewDiscoverAutoRow answers what a row would add now. Administrator only.
func (s *Server) PreviewDiscoverAutoRow(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}
	row, ok := s.autoRowBody(w, r)
	if !ok {
		return
	}
	items, err := s.discoverRows.Preview(r.Context(), row)
	if err != nil {
		s.writeRowError(w, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, autoAddPreview(items))
}

// DeleteDiscoverAutoRow stops a row from adding. Administrator only.
func (s *Server) DeleteDiscoverAutoRow(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if err := s.auth.Settings.DeleteDiscoverAutoRow(r.Context(), id); err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
