package apiserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"slices"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
)

// DiscoverItem is one recommendation as the pool holds it.
type DiscoverItem struct {
	ID, CategoryID                              int64
	Kind, Provider, ExternalID, Title, Subtitle string
	Overview, PosterURL                         string
	Year, Votes, WorkID                         int64
	Popularity, Rating                          float64
	// Rank is what the page is ordered by for the viewer: popularity, tripled for an item crediting a favourite.
	Rank          float64
	Genres, Types []string
	// Age is the age the item is rated for, -1 when it is unrated.
	Age int64
	// Season and SeasonDate are the new season of a held work.
	Season     int64
	SeasonDate string
}

// DiscoverQuery asks one page of the pool for one person.
type DiscoverQuery struct {
	CategoryIDs              []int64
	Kind, Type, Genre, Title string
	UserID, Limit            int64
	HasCursor                bool
	AfterRank                float64
	AfterID                  int64
	// Row narrows to one own row; nil is the library's lists.
	Row *DiscoverPoolRow
}

// DiscoverFeedState is how far a feed was read and how its last read ended.
type DiscoverFeedState struct {
	Type, Kind, LastError string
	// Source is the display name of the provider that reads the list.
	Source      string
	Exhausted   bool
	RefreshedAt int64
}

// DiscoverDismissal is one thing a person is not interested in.
type DiscoverDismissal struct {
	MediaType, Kind, Provider, ExternalID, Title string
	CreatedAt                                    int64
}

// DiscoverGenre is a genre of a library's pool and how many recommendations carry it.
type DiscoverGenre struct {
	Genre string
	Items int64
}

// DiscoverPool is what Discover's read API reads and writes; implemented in cmd/solarr/adapters over library.db.
type DiscoverPool interface {
	List(ctx context.Context, query DiscoverQuery) ([]DiscoverItem, error)
	Item(ctx context.Context, id int64) (DiscoverItem, bool, error)
	Genres(ctx context.Context, categoryID int64, kind string) ([]DiscoverGenre, error)
	FeedStates(ctx context.Context, categoryID int64) ([]DiscoverFeedState, error)
	Dismiss(ctx context.Context, userID int64, mediaType string, item DiscoverItem) error
	Restore(ctx context.Context, userID int64, kind, provider, externalID string) error
	Dismissals(ctx context.Context, userID int64) ([]DiscoverDismissal, error)
}

type discoverCursor struct {
	Rank float64 `json:"p"`
	ID   int64   `json:"i"`
}

func encodeDiscoverCursor(item DiscoverItem) string {
	raw, _ := json.Marshal(discoverCursor{Rank: item.Rank, ID: item.ID})
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeDiscoverCursor(text string) (discoverCursor, bool) {
	raw, err := base64.RawURLEncoding.DecodeString(text)
	if err != nil {
		return discoverCursor{}, false
	}
	var cursor discoverCursor
	return cursor, json.Unmarshal(raw, &cursor) == nil
}

// discoverReady answers the caller's access when Discover is on and its pool is wired; otherwise the problem is written and false returned.
func (s *Server) discoverReady(w http.ResponseWriter, r *http.Request) (authz.Access, bool) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return authz.Access{}, false
	}
	if !s.auth.Settings.Snapshot().DiscoverGlobal().Enabled || s.discoverPool == nil {
		s.notFound(w, "recommendations are switched off")
		return authz.Access{}, false
	}
	return access, true
}

func recommendationView(item DiscoverItem) gen.Recommendation {
	view := gen.Recommendation{
		Id: item.ID, CategoryId: item.CategoryID, Kind: item.Kind, Provider: item.Provider, ExternalId: item.ExternalID, Title: item.Title,
		Subtitle: item.Subtitle, Overview: item.Overview, PosterUrl: item.PosterURL, Year: item.Year, Rating: item.Rating, Votes: item.Votes,
		Genres: nonNil(item.Genres), Types: listTypes(item.Types),
	}
	if item.Season != 0 {
		view.Season = &item.Season
	}
	if item.SeasonDate != "" {
		view.SeasonDate = &item.SeasonDate
	}
	if item.WorkID != 0 {
		view.LibraryId = &item.WorkID
	}
	return view
}

// ListDiscoverLibraries answers the libraries the caller may read that have Discover on.
// While Discover is off the list is empty, not an error: every page asks for it to decide on a sidebar link.
func (s *Server) ListDiscoverLibraries(w http.ResponseWriter, r *http.Request) {
	if !s.auth.Settings.Snapshot().DiscoverGlobal().Enabled || s.discoverPool == nil {
		writeJSON(w, s.logger, http.StatusOK, []gen.DiscoverLibrary{})
		return
	}
	access, ok := s.discoverReady(w, r)
	if !ok {
		return
	}
	configured, err := s.auth.Settings.LibraryDiscovers(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	out := []gen.DiscoverLibrary{}
	for _, one := range configured {
		if !one.Enabled || !access.CanSee(one.CategoryID) {
			continue
		}
		view := gen.DiscoverLibrary{
			CategoryId: one.CategoryID, Name: one.Name, MediaType: one.MediaType, TotalAmount: int(one.TotalAmount), Types: []string{}, Feeds: []gen.DiscoverFeed{},
			CanAdd:      access.Permission(one.CategoryID).AtLeast(settings.PermissionRequest),
			RequestOnly: !access.Permission(one.CategoryID).AtLeast(settings.PermissionManage),
		}
		for _, setting := range one.Types {
			if setting.Enabled {
				view.Types = append(view.Types, setting.Type)
			}
		}
		states, err := s.discoverPool.FeedStates(r.Context(), one.CategoryID)
		if err != nil {
			writeError(w, s.logger, err)
			return
		}
		for _, state := range states {
			if slices.Contains(view.Types, state.Type) {
				view.Feeds = append(view.Feeds, gen.DiscoverFeed{Type: state.Type, Kind: state.Kind, Source: state.Source, Exhausted: state.Exhausted, LastError: state.LastError, RefreshedAt: state.RefreshedAt})
			}
		}
		out = append(out, view)
	}
	writeJSON(w, s.logger, http.StatusOK, out)
}

// ListRecommendations answers a page of one library's recommendations, or of every library the caller may see when none is named.
func (s *Server) ListRecommendations(w http.ResponseWriter, r *http.Request, params gen.ListRecommendationsParams) {
	access, ok := s.discoverReady(w, r)
	if !ok {
		return
	}
	categories := []int64{}
	if params.CategoryId != nil {
		if _, err := access.Category(*params.CategoryId, settings.PermissionRead); err != nil {
			writeError(w, s.logger, err)
			return
		}
		categories = append(categories, *params.CategoryId)
	} else {
		var err error
		if categories, err = s.discoverCategories(r.Context(), access); err != nil {
			writeError(w, s.logger, err)
			return
		}
	}
	limit := int64(min(max(derefOr(params.Limit, 40), 1), 100))
	weights, valid := parseMixWeights(derefOr(params.Weight, nil))
	if !valid {
		s.badRequest(w, "weight is category_id:turns with 0 to 5 turns")
		return
	}
	query := DiscoverQuery{
		CategoryIDs: categories, Kind: derefOr(params.Kind, ""), Genre: derefOr(params.Genre, ""), Title: derefOr(params.Q, ""),
		UserID: access.UserID(),
	}
	if params.Type != nil {
		query.Type = string(*params.Type)
	}
	if params.CategoryId == nil {
		s.listMixedRecommendations(w, r, access, query, categories, weights, derefOr(params.Cursor, ""), limit)
		return
	}
	if params.Cursor != nil && *params.Cursor != "" {
		cursor, valid := decodeDiscoverCursor(*params.Cursor)
		if !valid {
			s.badRequest(w, "cursor is not one this server gave")
			return
		}
		query.HasCursor, query.AfterRank, query.AfterID = true, cursor.Rank, cursor.ID
	}
	items, resume, err := s.visibleRecommendations(r.Context(), viewerAgeOf(access), query, limit)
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

// listMixedRecommendations answers a page of every library's recommendations, taken in turn.
func (s *Server) listMixedRecommendations(w http.ResponseWriter, r *http.Request, access authz.Access, query DiscoverQuery,
	categories []int64, weights map[int64]int, text string, limit int64) {
	from := mixCursor{}
	if text != "" {
		cursor, valid := decodeMixCursor(text)
		if !valid {
			s.badRequest(w, "cursor is not one this server gave")
			return
		}
		from = cursor
	}
	items, resume, err := s.mixedRecommendations(r.Context(), viewerAgeOf(access), query, categories, weights, from, limit)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	page := gen.RecommendationPage{Items: []gen.Recommendation{}}
	if resume != nil {
		next := encodeMixCursor(*resume)
		page.NextCursor = &next
	}
	for _, item := range items {
		page.Items = append(page.Items, recommendationView(item))
	}
	writeJSON(w, s.logger, http.StatusOK, page)
}

// maxDiscoverScan bounds how many raw pages one request reads to find what the viewer's age limit leaves visible.
const maxDiscoverScan = 8

// visibleRecommendations answers up to limit items the viewer may see, reading further raw pages when a page's items are
// hidden by their age limit, so filtering never leaves a page empty while more follows. resume is the raw position to
// continue from, nil once the pool has no more.
func (s *Server) visibleRecommendations(ctx context.Context, age *ViewerAge, query DiscoverQuery, limit int64) (items []DiscoverItem, resume *DiscoverItem, err error) {
	query.Limit = limit + 1
	for scanned := 0; scanned < maxDiscoverScan; scanned++ {
		raw, err := s.discoverPool.List(ctx, query)
		if err != nil {
			return nil, nil, err
		}
		for _, item := range withinAge(age, raw) {
			items = append(items, item)
			if int64(len(items)) > limit {
				kept := items[:limit]
				return kept, &kept[limit-1], nil
			}
		}
		if int64(len(raw)) <= limit || len(raw) == 0 {
			return items, nil, nil
		}
		last := raw[len(raw)-1]
		query.HasCursor, query.AfterRank, query.AfterID = true, last.Rank, last.ID
		resume = &last
	}
	return items, resume, nil
}

// discoverCategories is the libraries with recommendations on that the caller may read.
func (s *Server) discoverCategories(ctx context.Context, access authz.Access) ([]int64, error) {
	configured, err := s.auth.Settings.LibraryDiscovers(ctx)
	if err != nil {
		return nil, err
	}
	categories := []int64{}
	for _, one := range configured {
		if one.Enabled && access.CanSee(one.CategoryID) {
			categories = append(categories, one.CategoryID)
		}
	}
	return categories, nil
}

// ListRecommendationGenres answers the genre facet of one library.
func (s *Server) ListRecommendationGenres(w http.ResponseWriter, r *http.Request, params gen.ListRecommendationGenresParams) {
	access, ok := s.discoverReady(w, r)
	if !ok {
		return
	}
	if _, err := access.Category(params.CategoryId, settings.PermissionRead); err != nil {
		writeError(w, s.logger, err)
		return
	}
	genres, err := s.discoverPool.Genres(r.Context(), params.CategoryId, derefOr(params.Kind, ""))
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	out := make([]gen.RecommendationGenre, len(genres))
	for index, genre := range genres {
		out[index] = gen.RecommendationGenre{Genre: genre.Genre, Items: genre.Items}
	}
	writeJSON(w, s.logger, http.StatusOK, out)
}

// GetDiscoverDashboard answers one row of the caller's libraries interleaved, each one's most popular first.
func (s *Server) GetDiscoverDashboard(w http.ResponseWriter, r *http.Request, params gen.GetDiscoverDashboardParams) {
	access, ok := s.discoverReady(w, r)
	if !ok {
		return
	}
	weights, valid := parseMixWeights(derefOr(params.Weight, nil))
	if !valid {
		s.badRequest(w, "weight is category_id:turns with 0 to 5 turns")
		return
	}
	categories, err := s.discoverCategories(r.Context(), access)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	limit := int64(min(max(derefOr(params.Limit, 20), 1), 100))
	items, _, err := s.mixedRecommendations(r.Context(), viewerAgeOf(access), DiscoverQuery{UserID: access.UserID()}, categories, weights, mixCursor{}, limit)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	out := []gen.Recommendation{}
	for _, item := range items {
		out = append(out, recommendationView(item))
	}
	writeJSON(w, s.logger, http.StatusOK, out)
}

// DismissRecommendation hides a recommendation from the caller, in every library of theirs.
func (s *Server) DismissRecommendation(w http.ResponseWriter, r *http.Request, id int64) {
	access, ok := s.discoverReady(w, r)
	if !ok {
		return
	}
	item, found, err := s.discoverPool.Item(r.Context(), id)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	category, err := access.Category(item.CategoryID, settings.PermissionRead)
	if !found || err != nil {
		s.notFound(w, "no such recommendation")
		return
	}
	if err := s.discoverPool.Dismiss(r.Context(), access.UserID(), category.MediaType, item); err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ListRecommendationDismissals answers what the caller dismissed.
func (s *Server) ListRecommendationDismissals(w http.ResponseWriter, r *http.Request) {
	access, ok := s.discoverReady(w, r)
	if !ok {
		return
	}
	dismissals, err := s.discoverPool.Dismissals(r.Context(), access.UserID())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	out := make([]gen.RecommendationDismissal, len(dismissals))
	for index, one := range dismissals {
		out[index] = gen.RecommendationDismissal{MediaType: one.MediaType, Kind: one.Kind, Provider: one.Provider, ExternalId: one.ExternalID, Title: one.Title, CreatedAt: one.CreatedAt}
	}
	writeJSON(w, s.logger, http.StatusOK, out)
}

// RestoreRecommendation undoes one of the caller's dismissals.
func (s *Server) RestoreRecommendation(w http.ResponseWriter, r *http.Request, provider, externalID string, params gen.RestoreRecommendationParams) {
	access, ok := s.discoverReady(w, r)
	if !ok {
		return
	}
	if err := s.discoverPool.Restore(r.Context(), access.UserID(), derefOr(params.Kind, ""), provider, externalID); err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// LoadMoreRecommendations reads the next provider page of a library's lists into the pool.
func (s *Server) LoadMoreRecommendations(w http.ResponseWriter, r *http.Request) {
	access, ok := s.discoverReady(w, r)
	if !ok {
		return
	}
	var body gen.LoadMoreRecommendationsJSONRequestBody
	if !s.decodeBody(w, r, maxUserBody, &body, "expected a JSON object") {
		return
	}
	if _, err := access.Category(body.CategoryId, settings.PermissionRead); err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.discoverRefresher == nil {
		s.notFound(w, "recommendations cannot be read further")
		return
	}
	listType := ""
	if body.Type != nil {
		listType = string(*body.Type)
	}
	added, exhausted, err := s.discoverRefresher.MoreDiscover(r.Context(), body.CategoryId, listType)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, struct {
		Added     int  `json:"added"`
		Exhausted bool `json:"exhausted"`
	}{added, exhausted})
}

// withinAge leaves out the recommendations rated above the account's age limit, and the unrated ones unless a
// library of the kids kind holds them; an account with no limit sees them all.
func withinAge(limit *ViewerAge, items []DiscoverItem) []DiscoverItem {
	if limit == nil {
		return items
	}
	kept := make([]DiscoverItem, 0, len(items))
	for _, item := range items {
		if item.Age >= 0 && item.Age <= limit.MaxAge || item.Age < 0 && slices.Contains(limit.KidsCategoryIDs, item.CategoryID) {
			kept = append(kept, item)
		}
	}
	return kept
}
