package apiserver

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/platform/paginate"
)

// NavigationProvider resolves a media type's ADR-54 declared levels. Defined
// here and implemented by the caller (cmd/solarr), the same reason
// WorksReader is: this package never imports internal/media/music directly.
type NavigationProvider interface {
	LevelsFor(mediaType string) ([]model.Level, bool)
}

// ListLibraries is the navigation root: every readable category with its levels and counts; a media type without a provider answers no levels.
func (s *Server) ListLibraries(w http.ResponseWriter, r *http.Request) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}

	visible := access.Categories(settings.PermissionRead)
	views := []gen.Library{}
	byID := map[int64]int{}
	for _, category := range visible {
		view := s.libraryView(r.Context(), access, category)
		if category.LibraryID == 0 {
			byID[category.ID] = len(views)
			views = append(views, view)
		}
	}
	// A further media type is shown inside its library, never as a library of its own (plan 10-libraries L4).
	for _, category := range visible {
		index, found := byID[category.LibraryID]
		if category.LibraryID == 0 || !found {
			continue
		}
		members := append(derefOr(views[index].Members, nil), s.libraryView(r.Context(), access, category))
		views[index].Members = &members
	}
	writeJSON(w, s.logger, http.StatusOK, views)
}

// lastLevelPreferenceKey is where ADR-54's last-visited level is stored,
// one row per (user, library) in settings.db's user_preference table.
func lastLevelPreferenceKey(categoryID int64) string {
	return "library.last_level." + strconv.FormatInt(categoryID, 10)
}

// lastLibraryLevel reads a caller's own last-visited level for one library,
// nil if never visited or if preferences are unavailable -- the same
// "render without the tile" fallback as every other optional figure here.
func (s *Server) lastLibraryLevel(ctx context.Context, userID, categoryID int64) *string {
	if s.auth.Settings == nil {
		return nil
	}
	raw, ok, err := s.auth.Settings.GetPreference(ctx, userID, lastLevelPreferenceKey(categoryID))
	if err != nil {
		s.logger.WarnContext(ctx, "last library level unavailable",
			"user_id", userID, "category_id", categoryID, "error", err)
		return nil
	}
	if !ok {
		return nil
	}
	var level string
	if err := json.Unmarshal([]byte(raw), &level); err != nil {
		return nil
	}
	return &level
}

// SetLibraryLastLevel stores the level the caller last visited in one
// library (ADR-54), so the sidebar tree costs one click on return.
func (s *Server) SetLibraryLastLevel(w http.ResponseWriter, r *http.Request, id int64) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	category, err := access.Category(id, settings.PermissionRead)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}

	var body gen.SetLibraryLastLevelJSONRequestBody
	if !s.decodeBody(w, r, maxImportBody, &body, "the request body could not be read") {
		return
	}
	if !s.libraryDeclaresLevel(category, body.Level) {
		s.notFound(w, "this library declares no such level")
		return
	}

	encoded, err := json.Marshal(body.Level)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.auth.Settings == nil {
		s.unavailable(w, "preferences are not available")
		return
	}
	if err := s.auth.Settings.SetPreference(r.Context(), access.UserID(), lastLevelPreferenceKey(id), string(encoded)); err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// libraryView is one category as a navigation root: its levels with their counts, its rating limit and Wanted count.
func (s *Server) libraryView(ctx context.Context, access authz.Access, category settings.Category) gen.Library {
	values := s.counterValues(ctx, category.ID)
	view := gen.Library{
		Id: category.ID, MediaType: category.MediaType, Name: category.Name,
		Permission: gen.Permission(access.Permission(category.ID)),
		Levels:     s.libraryLevels(category, values),
		LastLevel:  s.lastLibraryLevel(ctx, access.UserID(), category.ID),
	}
	if category.Kind != "" {
		view.Kind = &category.Kind
	}
	if category.MaxAge != nil {
		view.RatingLimit = &gen.RatingLimit{MaxAge: category.MaxAge, AllowUnrated: category.AllowUnrated}
	}
	if wanted, ok := values["works_wanted"]; ok {
		count := int(wanted)
		view.Wanted = &count
	}
	view.SubtitlesMissing = subtitlesMissingView(values)
	if watched, ok := values[watchedCountMetric]; ok {
		count := int(watched)
		view.Watched = &count
	}
	return view
}

// subtitlesMissingPrefix starts the missing-subtitle counters the fetch job writes (library.MissingMetricPrefix).
const subtitlesMissingPrefix = "subtitles_missing."

// subtitlesMissingView reads the per-language missing-subtitle counters, languages in order, forced after plain; nil when none.
func subtitlesMissingView(values map[string]int64) *[]gen.SubtitlesMissing {
	var rows []gen.SubtitlesMissing
	for metric, count := range values {
		key, found := strings.CutPrefix(metric, subtitlesMissingPrefix)
		if !found || count <= 0 {
			continue
		}
		language, forced := strings.CutSuffix(key, ".forced")
		rows = append(rows, gen.SubtitlesMissing{Language: language, Forced: forced, Count: count})
	}
	if rows == nil {
		return nil
	}
	slices.SortFunc(rows, func(a, b gen.SubtitlesMissing) int {
		return cmp.Or(strings.Compare(a.Language, b.Language), compareBool(a.Forced, b.Forced))
	})
	return &rows
}

func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case !a:
		return -1
	}
	return 1
}

// libraryLevels renders one category's declared levels with their counts.
// Never errors: an unavailable counter or an unregistered media type both
// degrade to an absent/empty answer rather than failing navigation entirely.
func (s *Server) libraryLevels(category settings.Category, values map[string]int64) []gen.LibraryLevel {
	if s.navigation == nil {
		return []gen.LibraryLevel{}
	}
	levels, ok := s.navigation.LevelsFor(category.MediaType)
	if !ok {
		return []gen.LibraryLevel{}
	}
	levels = model.LevelsOfKind(levels, category.Kind)

	views := make([]gen.LibraryLevel, len(levels))
	for index, level := range levels {
		views[index] = gen.LibraryLevel{
			Key: level.Key, Label: s.levelLabelOfKind(category, level), DefaultSort: level.DefaultSort,
			Entity: gen.LibraryLevelEntity(level.Entity),
			Count:  countFor(values, level.Entity),
		}
		if level.Entity == model.LevelEntityWork && (len(level.Subtypes) > 0 || len(level.ExceptSubtypes) > 0) {
			views[index].Count = subtypeLevelCount(values, level)
		}
		if level.Role != "" {
			role := level.Role
			views[index].Role, views[index].Count = &role, nil
		}
	}
	return views
}

// levelLabelOfKind is the level's label, a type's own work noun swapped for the one the category's kind uses (movies, not scenes).
func (s *Server) levelLabelOfKind(category settings.Category, level model.Level) string {
	info, found := s.mediaTypeInfo(category.MediaType)
	if !found || level.Entity != model.LevelEntityWork || level.Label != info.Work.Many {
		return level.Label
	}
	if kind, known := info.kindOf(category.Kind); known && kind.Work.Many != "" {
		return kind.Work.Many
	}
	return level.Label
}

// subtypeCounterPrefix starts the per-subtype work counters CategoryCounters writes (library.SubtypeMetric).
const subtypeCounterPrefix = "works.subtype."

// subtypeLevelCount counts a work level cut by subtype: the subtypes it keeps, or every work less the subtypes it leaves out.
func subtypeLevelCount(values map[string]int64, level model.Level) *int {
	total, ok := values["works"]
	if !ok {
		return nil
	}
	count := total
	if len(level.Subtypes) > 0 {
		count = 0
		for _, subtype := range level.Subtypes {
			count += values[subtypeCounterPrefix+subtype]
		}
	}
	for _, subtype := range level.ExceptSubtypes {
		count -= values[subtypeCounterPrefix+subtype]
	}
	value := int(count)
	return &value
}

// counterValues reads every metric for one category's scope, once, so
// libraryLevels does not round-trip per level. Unavailable answers an empty
// map, the same fallback categoryCounts already uses for a single metric.
func (s *Server) counterValues(ctx context.Context, categoryID int64) map[string]int64 {
	if s.librarySize == nil {
		return nil
	}
	values, err := s.librarySize.Counters(ctx, "category:"+strconv.FormatInt(categoryID, 10))
	if err != nil {
		s.logger.WarnContext(ctx, "library level counters unavailable",
			"category_id", categoryID, "error", err)
		return nil
	}
	return values
}

// countFor maps a level's entity to the counter metric CategoryCounters
// writes for it (internal/db/library/categorycounts.go). Organisation has no
// counter yet -- no media type declares an organisation-entity level today.
func countFor(values map[string]int64, entity model.LevelEntity) *int {
	var metric string
	switch entity {
	case model.LevelEntityWork:
		metric = "works"
	case model.LevelEntityWorkPart:
		metric = "parts"
	case model.LevelEntityPerson:
		metric = "artists"
	default:
		return nil
	}
	value, ok := values[metric]
	if !ok {
		return nil
	}
	// A zero artist count is never shown: credits exist only after enrichment, so "Artists 0" would suggest the add failed.
	if entity == model.LevelEntityPerson && value == 0 {
		return nil
	}
	count := int(value)
	return &count
}

// TracksFilter narrows ListLibraryTracks -- ADR-27's two visibility halves,
// exactly WorksFilter's own fields.
type TracksFilter struct {
	RootFolderIDs []int64
	CategoryIDs   []int64
	Descending    bool
	// Search keeps tracks whose title, album or artist contains it.
	Search string
	// Where is the custom filter as the JSON the request carried; malformed answers ErrInvalidChoice.
	Where string
	// FavoriteUserID keeps only the tracks this user hearted, 0 any.
	FavoriteUserID int64
}

// TracksCursor is a position among the albums backing a Tracks page --
// library.TrackAlbumCursor's own shape, since an album's parts are never
// split across two pages.
type TracksCursor struct {
	ArtistSortName string
	AlbumSortTitle string
	AlbumID        int64
}

// TrackRow is one work_part with its parent album's display fields.
// AlbumWorkID is the album's own work id -- the song-falls-back-to-album-
// image chain (2026-09-11) points a track's own cover art at it.
type TrackRow struct {
	ID          int64
	Title       *string
	AlbumWorkID int64
	AlbumTitle  string
	AlbumYear   *int64
	ArtistName  *string
}

// LibraryTracksReader lists the Tracks navigation level. Defined here and
// implemented by the caller, so this package never imports internal/db/library
// directly (WorksReader's own doc comment explains why).
type LibraryTracksReader interface {
	ListLibraryTracks(ctx context.Context, filter TracksFilter, cursor TracksCursor, albumPageSize int) (
		rows []TrackRow, nextCursor TracksCursor, hasMore bool, err error)
}

// ArtistsFilter narrows ListLibraryArtists -- ADR-27's two visibility
// halves, exactly WorksFilter's own fields.
type ArtistsFilter struct {
	RootFolderIDs []int64
	CategoryIDs   []int64
	Descending    bool
	// Monitored narrows to monitored (true) or unmonitored (false) artists; nil is both.
	Monitored *bool
	// Where is the custom filter as the JSON the request carried; malformed answers ErrInvalidChoice.
	Where string
	// FavoriteUserID keeps only the artists this user hearted, 0 any.
	FavoriteUserID int64
	// Status keeps the artists with an album showing this status or preset.
	Status string
	// Role is the credit role the level lists (its declared Role); empty is the artist role.
	Role string
	// NameContains narrows to names containing it, any case.
	NameContains string
}

// ArtistsCursor is a position in the Artists level, ordered by sort name.
type ArtistsCursor struct {
	SortName string
	ID       int64
}

// ArtistRow is one person credited as an artist on a work visible to the
// library (ADR-54's Artists level).
type ArtistRow struct {
	ID       int64
	Name     string
	SortName string
	// AlbumsWanted and AlbumsComplete draw the bar under the picture;
	// Downloading colours it while anything of theirs is in flight.
	AlbumsWanted   int64
	AlbumsComplete int64
	Downloading    bool
}

// LibraryArtistsReader lists the Artists level; separate from PeopleReader because a person spans media types and is not category-scoped (ADR-32).
type LibraryArtistsReader interface {
	ListLibraryArtists(ctx context.Context, filter ArtistsFilter, cursor ArtistsCursor, pageSize int) ([]ArtistRow, error)
}

// levelCursor is one opaque cursor (text fields plus id tie-break) general enough for every level's sort key.
type levelCursor struct {
	fields []string
	id     int64
}

const levelCursorFieldSep = "\x1f"

func (c levelCursor) encode() string {
	return base64.RawURLEncoding.EncodeToString(
		[]byte(strconv.FormatInt(c.id, 10) + ":" + strings.Join(c.fields, levelCursorFieldSep)))
}

func decodeLevelCursor(raw string) (levelCursor, error) {
	if raw == "" {
		return levelCursor{}, nil
	}
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return levelCursor{}, fmt.Errorf("%w: not base64", paginate.ErrBadCursor)
	}
	idPart, rest, found := strings.Cut(string(decoded), ":")
	if !found {
		return levelCursor{}, fmt.Errorf("%w: malformed", paginate.ErrBadCursor)
	}
	id, err := strconv.ParseInt(idPart, 10, 64)
	if err != nil {
		return levelCursor{}, fmt.Errorf("%w: id is not a number", paginate.ErrBadCursor)
	}
	return levelCursor{fields: strings.Split(rest, levelCursorFieldSep), id: id}, nil
}

// field returns fields[index], or "" past the end -- a fresh cursor decodes
// to one empty field, not len(fields)==N for whatever N a level needs.
func (c levelCursor) field(index int) string {
	if index >= len(c.fields) {
		return ""
	}
	return c.fields[index]
}

// routeListLibraryLevel parses path and query by hand, mirroring routeListWorks, because routes are registered directly for middleware control.
func (s *Server) routeListLibraryLevel(w http.ResponseWriter, r *http.Request) {
	id, err := parsePathID(w, s, r, "id", "a library id must be a number")
	if err != nil {
		return
	}
	level := chi.URLParam(r, "level")

	query := r.URL.Query()
	var params gen.ListLibraryLevelParams
	if raw := query.Get("cursor"); raw != "" {
		params.Cursor = &raw
	}
	if raw := query.Get("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil {
			s.badRequest(w, "limit must be a number")
			return
		}
		params.Limit = &limit
	}
	if raw := query.Get("sort"); raw != "" {
		sort := gen.ListLibraryLevelParamsSort(raw)
		params.Sort = &sort
	}
	if raw := query.Get("dir"); raw != "" {
		dir := gen.ListLibraryLevelParamsDir(raw)
		params.Dir = &dir
	}
	if raw := query.Get("monitored"); raw == "true" || raw == "false" {
		monitored := raw == "true"
		params.Monitored = &monitored
	}
	if raw := query.Get("favorite"); raw == "true" {
		favorite := true
		params.Favorite = &favorite
	}
	if raw := query.Get("where"); raw != "" {
		params.Where = &raw
	}
	if raw := query.Get("q"); raw != "" {
		params.Q = &raw
	}
	status, ok := s.readListStatus(w, r)
	if !ok {
		return
	}
	if status != "" {
		typed := gen.ListLibraryLevelParamsStatus(status)
		params.Status = &typed
	}
	if raw := query.Get("fresh"); raw != "" {
		fresh := raw == "true"
		params.Fresh = &fresh
	}
	s.ListLibraryLevel(w, r, id, level, params)
}

// ListLibraryLevel answers one page of one navigation level (ADR-54) as a generic row; one media type exists, so no typed-per-level shape yet.
func (s *Server) ListLibraryLevel(w http.ResponseWriter, r *http.Request, id int64, level string, params gen.ListLibraryLevelParams) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	category, err := access.Category(id, settings.PermissionRead)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	found, ok := s.findLevel(category.MediaType, level)
	if !ok {
		s.notFound(w, "this library declares no such level")
		return
	}

	cursor, err := decodeLevelCursor(derefOr(params.Cursor, ""))
	if err != nil {
		s.badRequest(w, err.Error())
		return
	}
	limit := paginate.ClampLimit(derefOr(params.Limit, 0))
	rootFolderIDs, categoryIDs, err := s.visibility(access, &id)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}

	sort := WorkSort(derefOr(params.Sort, ""))
	if sort == "title" {
		sort = WorkSortTitle
	}
	direction := SortAscending
	if derefOr(params.Dir, "") == "desc" {
		direction = SortDescending
	}

	favoriteUser := favoriteViewer(params.Favorite, access)
	switch found.Entity {
	case model.LevelEntityWork:
		s.listLibraryLevelWorks(w, r, found, rootFolderIDs, categoryIDs, cursor, limit, sort, direction, derefOr(params.Where, ""), favoriteUser, enumString(params.Status), derefOr(params.Fresh, false))
	case model.LevelEntityWorkPart:
		s.listLibraryLevelTracks(w, r, TracksFilter{
			RootFolderIDs: rootFolderIDs, CategoryIDs: categoryIDs, Descending: direction == SortDescending,
			Search: derefOr(params.Q, ""), Where: derefOr(params.Where, ""), FavoriteUserID: favoriteUser,
		}, cursor, limit)
	case model.LevelEntityPerson:
		if wider, whole := s.spanSections(nil, id, false); whole == 0 {
			categoryIDs, rootFolderIDs = wider, s.rootsOf(wider)
		}
		s.listLibraryLevelArtists(w, r, found.Role, derefOr(params.Q, ""), rootFolderIDs, categoryIDs, cursor, limit, direction == SortDescending, params.Monitored, derefOr(params.Where, ""), favoriteUser, enumString(params.Status))
	default:
		s.unavailable(w, "this level has no reader wired up yet")
	}
}

// wholeLibraryLevel is the level key of the page listing every section of a library at once.
const wholeLibraryLevel = "all"

// findLevel looks up one level by key among what mediaType declares.
// libraryDeclaresLevel says the library declares the level in any of its sections: a page of a further media type of a
// multi-section library records that type's levels under the library's first category.
func (s *Server) libraryDeclaresLevel(category settings.Category, key string) bool {
	if _, ok := s.findLevel(category.MediaType, key); ok {
		return true
	}
	members := s.auth.Settings.Snapshot().LibraryCategories(category.ID)
	// The web interface's whole-library page of a library of several sections.
	if key == wholeLibraryLevel && len(members) > 1 {
		return true
	}
	for _, member := range members {
		if _, ok := s.findLevel(member.MediaType, key); ok {
			return true
		}
	}
	return false
}

func (s *Server) findLevel(mediaType, key string) (model.Level, bool) {
	if s.navigation == nil {
		return model.Level{}, false
	}
	levels, ok := s.navigation.LevelsFor(mediaType)
	if !ok {
		return model.Level{}, false
	}
	for _, level := range levels {
		if level.Key == key {
			return level, true
		}
	}
	return model.Level{}, false
}

// listLibraryLevelWorks serves a work-entity level (Albums) over the
// existing WorksReader -- a level is a filter and a default sort, not a new
// list implementation.
func (s *Server) listLibraryLevelWorks(
	w http.ResponseWriter, r *http.Request, level model.Level, rootFolderIDs, categoryIDs []int64,
	cursor levelCursor, limit int, sort WorkSort, direction SortDirection, where string, favoriteUser int64, status string, fresh bool,
) {
	if s.works == nil {
		s.unavailable(w, "the library is not available")
		return
	}
	workCursor, err := levelWorksCursor(sort, cursor)
	if err != nil {
		s.badRequest(w, err.Error())
		return
	}
	var viewerAge *ViewerAge
	if access, err := authz.FromContext(r.Context()); err == nil {
		viewerAge = viewerAgeOf(access)
	}
	rows, err := s.works.ListWorks(r.Context(),
		WorksFilter{
			RootFolderIDs: rootFolderIDs, CategoryIDs: categoryIDs,
			Sort: sort, Direction: direction, Where: where, FavoriteUserID: favoriteUser, Status: status, Fresh: fresh,
			Subtypes: level.Subtypes, ExceptSubtypes: level.ExceptSubtypes,
			ViewerAge: viewerAge,
		},
		workCursor, limit+1)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}

	items := rows
	var next string
	if len(rows) > limit {
		items = rows[:limit]
		next = encodeLevelWorksCursor(sort, items[len(items)-1])
	}

	now := s.wall.Now()
	views := make([]gen.LibraryLevelItem, len(items))
	for index, row := range items {
		status := gen.LibraryLevelItemStatus(albumStatus(PersonWorkRow{
			WantedState: row.WantedState, OnDisk: row.OnDisk, Elsewhere: row.Elsewhere,
			AvailableFrom: row.AvailableFrom, Downloading: row.Downloading, Unverified: row.Unverified,
		}, now))
		views[index] = gen.LibraryLevelItem{
			Id: row.ID, Title: row.Title, Subtitle: row.Artist, Year: yearOf(row.Year),
			PresentCount: row.PresentCount, RequiredCount: row.RequiredCount, Status: &status,
			ArtistCover: &row.ArtistCover, Monitored: &row.Monitored, SizeBytes: &row.SizeBytes,
		}
		if row.Description != "" {
			overview := overviewOf(row.Description)
			views[index].Overview = &overview
		}
	}
	writeLibraryLevelPage(w, s.logger, views, next)
}

// listLibraryLevelTracks serves a work_part-entity level (Tracks) over
// LibraryTracksReader.
func (s *Server) listLibraryLevelTracks(w http.ResponseWriter, r *http.Request, filter TracksFilter, cursor levelCursor, limit int) {
	if s.libraryTracks == nil {
		s.unavailable(w, "the library is not available")
		return
	}
	rows, next, hasMore, err := s.libraryTracks.ListLibraryTracks(r.Context(), filter,
		TracksCursor{ArtistSortName: cursor.field(0), AlbumSortTitle: cursor.field(1), AlbumID: cursor.id}, limit)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}

	var nextEncoded string
	if hasMore {
		nextEncoded = (levelCursor{
			fields: []string{next.ArtistSortName, next.AlbumSortTitle}, id: next.AlbumID,
		}).encode()
	}

	views := make([]gen.LibraryLevelItem, len(rows))
	for index, row := range rows {
		workID := row.AlbumWorkID
		views[index] = gen.LibraryLevelItem{
			Id: row.ID, Title: derefOr(row.Title, ""), Subtitle: trackSubtitle(row), Year: yearOf(row.AlbumYear),
			WorkId: &workID,
		}
	}
	writeLibraryLevelPage(w, s.logger, views, nextEncoded)
}

// listLibraryLevelArtists serves a person-entity level (Artists) over
// LibraryArtistsReader.
func (s *Server) listLibraryLevelArtists(
	w http.ResponseWriter, r *http.Request, role, nameContains string, rootFolderIDs, categoryIDs []int64, cursor levelCursor, limit int,
	descending bool, monitored *bool, where string, favoriteUser int64, status string,
) {
	if s.libraryArtists == nil {
		s.unavailable(w, "the library is not available")
		return
	}
	rows, err := s.libraryArtists.ListLibraryArtists(r.Context(),
		ArtistsFilter{RootFolderIDs: rootFolderIDs, CategoryIDs: categoryIDs, Descending: descending, Monitored: monitored, Where: where, FavoriteUserID: favoriteUser, Status: status, Role: role, NameContains: nameContains},
		ArtistsCursor{SortName: cursor.field(0), ID: cursor.id}, limit+1)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}

	items := rows
	var next string
	if len(rows) > limit {
		items = rows[:limit]
		last := items[len(items)-1]
		next = (levelCursor{fields: []string{last.SortName}, id: last.ID}).encode()
	}

	views := make([]gen.LibraryLevelItem, len(items))
	for index, row := range items {
		views[index] = gen.LibraryLevelItem{Id: row.ID, Title: row.Name}
		if row.AlbumsWanted > 0 || row.Downloading {
			wanted, complete := row.AlbumsWanted, row.AlbumsComplete
			status := gen.LibraryLevelItemStatus(artistStatus(row))
			views[index].PresentCount = &complete
			views[index].RequiredCount = &wanted
			views[index].Status = &status
		}
	}
	writeLibraryLevelPage(w, s.logger, views, next)
}

// trackSubtitle is a track row's secondary line: its artist and album,
// whichever of the two are actually known.
func trackSubtitle(row TrackRow) *string {
	artist := derefOr(row.ArtistName, "")
	if artist == "" {
		return &row.AlbumTitle
	}
	subtitle := artist + " -- " + row.AlbumTitle
	return &subtitle
}

// writeLibraryLevelPage renders the shared LibraryLevelPage shape every
// level's dispatch function ends with.
func writeLibraryLevelPage(w http.ResponseWriter, logger *slog.Logger, items []gen.LibraryLevelItem, nextCursor string) {
	page := gen.LibraryLevelPage{Items: items}
	if nextCursor != "" {
		page.NextCursor = &nextCursor
	}
	writeJSON(w, logger, http.StatusOK, page)
}

// artistStatus is albumStatus one level up: an artist is as complete as
// their wanted discography, and shows as downloading while anything of
// theirs is in flight. There is no unreleased artist.
func artistStatus(row ArtistRow) AlbumStatus {
	switch {
	case row.Downloading:
		return AlbumDownloading
	case row.AlbumsWanted > 0 && row.AlbumsComplete >= row.AlbumsWanted:
		return AlbumComplete
	default:
		return AlbumIncomplete
	}
}

// levelWorksCursor and encodeLevelWorksCursor carry whichever field the
// active sort orders on through the level cursor's own generic text fields.
// Year and added_at are encoded as decimal text and validated when read.
func levelWorksCursor(sort WorkSort, cursor levelCursor) (WorksCursor, error) {
	out := WorksCursor{ID: cursor.id}
	switch sort {
	case WorkSortYear:
		value, err := parseLevelNumericCursor(cursor.field(0), cursor.id)
		if err != nil {
			return WorksCursor{}, err
		}
		out.SortYear = value
	case WorkSortAdded:
		value, err := parseLevelNumericCursor(cursor.field(0), cursor.id)
		if err != nil {
			return WorksCursor{}, err
		}
		out.SortAdded = value
	case WorkSortArtist:
		out.SortArtist, out.SortTitle = cursor.field(0), cursor.field(1)
	default:
		out.SortTitle = cursor.field(0)
	}
	return out, nil
}

func parseLevelNumericCursor(value string, id int64) (int64, error) {
	if value == "" && id == 0 {
		return 0, nil
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%w: numeric cursor key is not a number", paginate.ErrBadCursor)
	}
	return parsed, nil
}

func encodeLevelWorksCursor(sort WorkSort, last WorkRow) string {
	switch sort {
	case WorkSortYear:
		year := int64(0)
		if last.Year != nil {
			year = *last.Year
		}
		return (levelCursor{fields: []string{strconv.FormatInt(year, 10)}, id: last.ID}).encode()
	case WorkSortAdded:
		return (levelCursor{
			fields: []string{strconv.FormatInt(last.AddedAt.Unix(), 10)}, id: last.ID,
		}).encode()
	case WorkSortArtist:
		return (levelCursor{fields: []string{last.ArtistSortName, last.SortTitle}, id: last.ID}).encode()
	default:
		return (levelCursor{fields: []string{last.SortTitle}, id: last.ID}).encode()
	}
}

// overviewMaxRunes keeps an overview row to a paragraph, as Radarr's Overview view does.
const overviewMaxRunes = 400

// overviewOf is a description cut to a paragraph at a word boundary.
func overviewOf(description string) string {
	runes := []rune(description)
	if len(runes) <= overviewMaxRunes {
		return description
	}
	cut := string(runes[:overviewMaxRunes])
	if space := strings.LastIndex(cut, " "); space > 0 {
		cut = cut[:space]
	}
	return cut + "…"
}

// watchedCountMetric is the counter the playback sync writes (library.WatchedCountMetric; apiserver never imports the store).
const watchedCountMetric = "works_watched"

// spanSections widens a people or organisation list to the library's sections of that type, with whole to every member.
// Widened, it answers those categories and category 0; else both as they came, a nil visible allowing every section.
func (s *Server) spanSections(visible []int64, categoryID int64, whole bool) ([]int64, int64) {
	if categoryID == 0 {
		return visible, categoryID
	}
	snapshot := s.auth.Settings.Snapshot()
	category, found := snapshot.Category(categoryID)
	if !found {
		return visible, categoryID
	}
	var sections []int64
	for _, member := range snapshot.LibraryCategories(categoryID) {
		if (whole || member.MediaType == category.MediaType) && (visible == nil || slices.Contains(visible, member.ID)) {
			sections = append(sections, member.ID)
		}
	}
	if len(sections) < 2 {
		return visible, categoryID
	}
	return sections, 0
}

// listedMembers are the categories a list of one library's category reads: that one, or with whole every member of its
// library the caller may read.
func (s *Server) listedMembers(access authz.Access, category settings.Category, whole bool) []settings.Category {
	if !whole {
		return []settings.Category{category}
	}
	var members []settings.Category
	for _, member := range s.auth.Settings.Snapshot().LibraryCategories(category.ID) {
		if readable, err := access.Category(member.ID, settings.PermissionRead); err == nil {
			members = append(members, readable)
		}
	}
	return members
}

// ignoredAcross is ignoredIn for every media type the categories hold.
func (s *Server) ignoredAcross(ctx context.Context, categories []settings.Category) (map[string]bool, error) {
	all := map[string]bool{}
	for _, category := range categories {
		ignored, err := s.ignoredIn(ctx, category.MediaType)
		if err != nil {
			return nil, err
		}
		maps.Copy(all, ignored)
	}
	return all, nil
}
