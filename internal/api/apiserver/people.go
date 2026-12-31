package apiserver

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/paginate"
)

// ErrPersonNotFound reports a person no library the caller may read knows of: 404, never 403 (ADR-27).
var ErrPersonNotFound = errors.New("apiserver: person not found")

// PeopleQuery narrows ListPeople: Visible are the libraries the caller may read, which nothing widens.
type PeopleQuery struct {
	Visible   []int64
	Category  int64
	Roles     []string
	Monitored *bool
	// FavoriteUserID narrows to what this user hearted; 0 is everyone.
	FavoriteUserID int64
	// NameContains narrows to names containing it, any case.
	NameContains string
	// Where is the custom filter as the JSON the request carried; malformed answers ErrInvalidChoice.
	Where string
	// Status keeps the people or organisations with a work showing this status or preset.
	Status string
	Sort   string
	Desc   bool
}

// PersonWorkRow is one work in a person's discography, plus the artist
// page's own "available / missing / requested" signal (Lidarr-like
// discography, user request 2026-09-12).
type PersonWorkRow struct {
	ID        int64
	MediaType string
	Title     string
	SortTitle string
	// Composer and ComposerSort are empty for a work no recording names one of.
	Composer, ComposerSort string
	Year                   *int64
	PrimaryType            *string
	// PosterURL is a provider's poster, for a work with no cover of its own.
	PosterURL string
	// WantedState is nil when nothing has ever wanted this work -- Work's
	// own wanted_state doc comment.
	WantedState *string
	OnDisk      bool
	// Elsewhere says a paired instance keeps it: neither missing nor wanted here.
	Elsewhere bool
	// PresentCount and RequiredCount are the album's own "9 of 12".
	PresentCount  *int64
	RequiredCount *int64
	// AvailableFrom is the release date, nil when unknown; Downloading
	// reports an acquisition in flight. Both feed AlbumStatus.
	AvailableFrom *time.Time
	Downloading   bool
	// Unverified is an album known only by its own tags or folder (D6).
	Unverified bool
	// CatalogueOnly is a release MusicBrainz does not list.
	CatalogueOnly  bool
	SecondaryTypes []string
}

// AlbumStatus is one colour vocabulary (red incomplete, purple downloading, yellow unreleased, green complete) shared by artist page, wall and album page.
type AlbumStatus string

// The four states, in the order albumStatus decides them.
const (
	AlbumUnreleased  AlbumStatus = "unreleased"
	AlbumUnverified  AlbumStatus = "unverified"
	AlbumDownloading AlbumStatus = "downloading"
	AlbumComplete    AlbumStatus = "complete"
	AlbumIncomplete  AlbumStatus = "incomplete"
	AlbumElsewhere   AlbumStatus = "elsewhere"
)

// albumStatus decides one album's colour. Unreleased outranks all but a complete album: one not out yet is not missing,
// and red would report a problem nobody can act on. Downloading outranks complete so a finishing upgrade shows.
func albumStatus(row PersonWorkRow, now time.Time) AlbumStatus {
	// Every track is here; below the cutoff is Cutoff Unmet's business, not missing (as Lidarr).
	allHere := row.WantedState != nil && (*row.WantedState == "COMPLETE" || *row.WantedState == "UPGRADABLE")
	switch {
	case row.Unverified:
		return AlbumUnverified
	case row.AvailableFrom != nil && row.AvailableFrom.After(now) && !allHere:
		return AlbumUnreleased
	case row.Downloading:
		return AlbumDownloading
	case row.Elsewhere:
		return AlbumElsewhere
	case allHere:
		return AlbumComplete
	case row.WantedState == nil && row.OnDisk:
		// Nothing wants it, but the files are here: on disk is complete.
		return AlbumComplete
	default:
		return AlbumIncomplete
	}
}

// PersonCreditRow is one credit of a person, its work as every list shows works.
type PersonCreditRow struct {
	CategoryID int64
	Role       string
	Character  string
	Parts      []string
	Work       PersonWorkRow
}

// PeopleReader lists and reads people of every media type (ADR-32). Defined here and implemented by the caller.
type PeopleReader interface {
	// ListPeople answers one page; the cursor's Sort is the sort value of the last row.
	ListPeople(ctx context.Context, query PeopleQuery, after paginate.TextCursor, limit int) ([]gen.PersonEntry, error)
	// GetPersonDetail answers a person no library in visible knows of with ErrPersonNotFound.
	GetPersonDetail(ctx context.Context, id int64, visible []int64) (gen.PersonDetail, error)
	// PersonCredits answers one page of the person's credits in visible's libraries from an opaque cursor ("" is the
	// first page), and the cursor of the next page, "" on the last. A cursor it did not give wraps paginate.ErrBadCursor.
	PersonCredits(ctx context.Context, id int64, visible []int64, cursor string, limit int) ([]PersonCreditRow, string, error)
	// KnownFor asks one library's media type what its providers know the person for; ErrPersonNotFound as above.
	KnownFor(ctx context.Context, id, categoryID int64, visible []int64) ([]gen.KnownFor, error)
}

// PersonRemover removes an artist the caller no longer wants (revision 7.3).
type PersonRemover interface {
	// Remove unfollows and deletes the person, never their files. A missing person answers an error wrapping
	// sql.ErrNoRows.
	Remove(ctx context.Context, personID, userID int64) error
}

// PersonEditor changes a person by hand.
type PersonEditor interface {
	// Edit answers ErrPersonNotFound for an id that is none and ErrInvalidChoice for an empty name.
	Edit(ctx context.Context, personID int64, edit gen.PersonEdit) error
	// Merge folds the loser into the winner; ErrPersonNotFound when either is none.
	Merge(ctx context.Context, loserID, winnerID int64) error
	// Merges are the merges into a person that can still be undone, newest first.
	Merges(ctx context.Context, personID int64) ([]gen.PersonMergeEntry, error)
	// Unmerge undoes one of them, or with preview says what that would do; ErrMergeGone when it cannot be undone.
	Unmerge(ctx context.Context, personID, mergeID int64, preview bool) ([]gen.PersonUnmergeLine, error)
	// IDs are a person's provider ids; ForgetID and RestoreID answer ErrPersonIDGone for one that is not there.
	IDs(ctx context.Context, personID int64) (gen.PersonIds, error)
	ForgetID(ctx context.Context, personID int64, id gen.PersonProviderId) error
	RestoreID(ctx context.Context, personID int64, id gen.PersonProviderId) error
}

// ErrPersonIDGone is an id the person does not hold, or has not forgotten.
var ErrPersonIDGone = errors.New("the person has no such id")

// ErrMergeGone is a merge that was undone already, or whose kept person or old id is taken.
var ErrMergeGone = errors.New("this merge cannot be undone")

// ListPersonMerges lists what was merged into a person.
func (s *Server) ListPersonMerges(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.personEditor == nil {
		s.unavailable(w, "people are not available")
		return
	}
	merges, err := s.personEditor.Merges(r.Context(), id)
	if err != nil {
		s.writePersonError(w, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, nonNil(merges))
}

// UndoPersonMerge splits a merged person off again.
func (s *Server) UndoPersonMerge(w http.ResponseWriter, r *http.Request, id, mergeID int64, params gen.UndoPersonMergeParams) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.personEditor == nil {
		s.unavailable(w, "people are not available")
		return
	}
	lines, err := s.personEditor.Unmerge(r.Context(), id, mergeID, derefOr(params.Preview, false))
	if errors.Is(err, ErrMergeGone) {
		writeProblem(w, s.logger, http.StatusConflict, TypeConflict, "Cannot undo", err.Error())
		return
	}
	if err != nil {
		s.writePersonError(w, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, nonNil(lines))
}

// GetPersonIDs lists a person's provider ids, held and forgotten.
func (s *Server) GetPersonIDs(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.personEditor == nil {
		s.unavailable(w, "people are not available")
		return
	}
	ids, err := s.personEditor.IDs(r.Context(), id)
	if err != nil {
		s.writePersonError(w, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, ids)
}

// ForgetPersonID takes a wrong id from a person.
func (s *Server) ForgetPersonID(w http.ResponseWriter, r *http.Request, id int64) {
	s.changePersonID(w, r, id, PersonEditor.ForgetID)
}

// RestorePersonID takes a forgetting back.
func (s *Server) RestorePersonID(w http.ResponseWriter, r *http.Request, id int64) {
	s.changePersonID(w, r, id, PersonEditor.RestoreID)
}

func (s *Server) changePersonID(w http.ResponseWriter, r *http.Request, id int64,
	change func(PersonEditor, context.Context, int64, gen.PersonProviderId) error,
) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.personEditor == nil {
		s.unavailable(w, "people are not available")
		return
	}
	var body gen.PersonProviderId
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.badRequest(w, "the body is not valid")
		return
	}
	err := change(s.personEditor, r.Context(), id, body)
	if errors.Is(err, ErrPersonIDGone) {
		writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", err.Error())
		return
	}
	if err != nil {
		s.writePersonError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// routeListPeople parses the query string into the generated parameters.
func (s *Server) routeListPeople(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	var params gen.ListPeopleParams
	if raw := query.Get("category"); raw != "" {
		category, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			s.badRequest(w, "category must be a number")
			return
		}
		params.Category = &category
	}
	if raw := query.Get("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil {
			s.badRequest(w, "limit must be a number")
			return
		}
		params.Limit = &limit
	}
	if raw := query.Get("monitored"); raw != "" {
		monitored, err := strconv.ParseBool(raw)
		if err != nil {
			s.badRequest(w, "monitored must be true or false")
			return
		}
		params.Monitored = &monitored
	}
	if raw := query.Get("favorite"); raw == "true" {
		favorite := true
		params.Favorite = &favorite
	}
	for name, target := range map[string]**string{"cursor": &params.Cursor, "q": &params.Q, "role": &params.Role, "where": &params.Where, "from": &params.From} {
		if raw := query.Get(name); raw != "" {
			*target = &raw
		}
	}
	if raw := query.Get("sort"); raw != "" {
		sort := gen.ListPeopleParamsSort(raw)
		params.Sort = &sort
	}
	if raw := query.Get("dir"); raw != "" {
		dir := gen.ListPeopleParamsDir(raw)
		params.Dir = &dir
	}
	status, ok := s.readListStatus(w, r)
	if !ok {
		return
	}
	if status != "" {
		typed := gen.ListPeopleParamsStatus(status)
		params.Status = &typed
	}
	params.WholeLibrary = boolParam(r, "whole_library")
	s.ListPeople(w, r, params)
}

// ListPeople answers a page of people of one library, or of every library the caller may read. A person is listed
// when a library the caller may read credits or follows them, and not otherwise (2026-10-04).
func (s *Server) ListPeople(w http.ResponseWriter, r *http.Request, params gen.ListPeopleParams) {
	if s.people == nil {
		s.unavailable(w, "people are not available")
		return
	}
	cursor, err := paginate.DecodeText(derefOr(params.Cursor, ""))
	if err != nil {
		s.badRequest(w, err.Error())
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
		Where: derefOr(params.Where, ""), Sort: string(derefOr(params.Sort, gen.ListPeopleParamsSortName)),
		FavoriteUserID: favoriteViewer(params.Favorite, access), Status: enumString(params.Status),
		Desc: derefOr(params.Dir, gen.ListPeopleParamsDirAsc) == gen.ListPeopleParamsDirDesc,
	}
	for _, role := range strings.Split(derefOr(params.Role, ""), ",") {
		if role = strings.TrimSpace(role); role != "" {
			query.Roles = append(query.Roles, role)
		}
	}
	if query.Category != 0 && !slices.Contains(visible, query.Category) {
		s.notFound(w, "no such library")
		return
	}
	query.Visible, query.Category = s.spanSections(query.Visible, query.Category, derefOr(params.WholeLibrary, false))
	if cursor.Sort == "" && cursor.ID == 0 && params.From != nil && !query.Desc && query.Sort == string(gen.ListPeopleParamsSortName) {
		cursor = paginate.TextCursor{Sort: *params.From}
	}
	rows, err := s.people.ListPeople(r.Context(), query, cursor, limit+1)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	page := gen.PersonPage{Items: rows}
	if len(rows) > limit {
		page.Items = rows[:limit]
		last := page.Items[limit-1]
		next := paginate.TextCursor{Sort: personSortValue(last, query.Sort), ID: last.Id}.Encode()
		page.NextCursor = &next
	}
	writeJSON(w, s.logger, http.StatusOK, page)
}

// personSortValue is the value a page of people is ordered by, as its cursor carries it.
func personSortValue(entry gen.PersonEntry, sort string) string {
	switch sort {
	case string(gen.ListPeopleParamsSortWorks):
		return strconv.FormatInt(entry.Works, 10)
	case string(gen.ListPeopleParamsSortLatest):
		return strconv.Itoa(derefOr(entry.Latest, 0))
	case string(gen.ListPeopleParamsSortAdded):
		return strconv.FormatInt(derefOr(entry.AddedAt, 0), 10)
	default:
		return entry.SortName
	}
}

// GetPerson answers one person with their credits in every library the caller may read.
func (s *Server) GetPerson(w http.ResponseWriter, r *http.Request, id int64) {
	if s.people == nil {
		s.unavailable(w, "people are not available")
		return
	}
	visible, ok := s.personVisibility(w, r)
	if !ok {
		return
	}
	detail, err := s.people.GetPersonDetail(r.Context(), id, visible)
	if errors.Is(err, ErrPersonNotFound) {
		s.notFound(w, "no such person")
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
		return s.people.PersonCredits(ctx, id, visible, cursor, limit)
	}, "", creditsPageSize)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	discography, videos := s.splitLeveledSubtypes(credits)
	detail.Credits = creditViews(discography, s.wall.Now())
	if len(videos) > 0 {
		views := creditViews(videos, s.wall.Now())
		detail.Videos = &views
	}
	if next != "" {
		detail.CreditsNextCursor = &next
	}
	writeJSON(w, s.logger, http.StatusOK, detail)
}

// ListPersonCredits answers the next page of a person's credits.
func (s *Server) ListPersonCredits(w http.ResponseWriter, r *http.Request, id int64, params gen.ListPersonCreditsParams) {
	if s.people == nil {
		s.unavailable(w, "people are not available")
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
		return s.people.PersonCredits(ctx, id, visible, cursor, limit)
	}, derefOr(params.Cursor, ""), creditPageLimit(params.Limit))
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	discography, videos := s.splitLeveledSubtypes(credits)
	page := gen.CreditPage{Credits: creditViews(discography, s.wall.Now())}
	if len(videos) > 0 {
		views := creditViews(videos, s.wall.Now())
		page.Videos = &views
	}
	if next != "" {
		page.NextCursor = &next
	}
	writeJSON(w, s.logger, http.StatusOK, page)
}

// creditsPageSize is how many credits a detail carries before the rest are asked for.
const creditsPageSize = 60

func creditPageLimit(asked *int) int { return min(max(derefOr(asked, creditsPageSize), 1), 200) }

// visibleCreditPage reads credit pages until limit of them are ones the viewer may see or there are no more, so the
// viewer's restrictions never leave a page short while more follows; the scan is bounded.
func (s *Server) visibleCreditPage(ctx context.Context, access authz.Access, fetch func(ctx context.Context, cursor string, limit int) ([]PersonCreditRow, string, error), cursor string, limit int) ([]PersonCreditRow, string, error) {
	var out []PersonCreditRow
	for scans := 0; scans < maxDiscoverScan; scans++ {
		rows, next, err := fetch(ctx, cursor, limit)
		if err != nil {
			return nil, "", err
		}
		out = append(out, onlyViewable(ctx, s, access, rows, func(credit PersonCreditRow) int64 { return credit.Work.ID })...)
		cursor = next
		if next == "" || len(out) >= limit {
			return out, next, nil
		}
	}
	return out, cursor, nil
}

// splitLeveledSubtypes parts the credits whose work its media type lists on a level of its own (music's videos) from the rest, so a discography holds one kind of work.
func (s *Server) splitLeveledSubtypes(credits []PersonCreditRow) (kept, leveled []PersonCreditRow) {
	kept = make([]PersonCreditRow, 0, len(credits))
	for _, credit := range credits {
		if credit.Work.PrimaryType != nil && s.subtypeHasOwnLevel(credit.Work.MediaType, *credit.Work.PrimaryType) {
			leveled = append(leveled, credit)
			continue
		}
		kept = append(kept, credit)
	}
	return kept, leveled
}

// subtypeHasOwnLevel says the media type shows works of this subtype on a level that only lists subtypes.
func (s *Server) subtypeHasOwnLevel(mediaType, subtype string) bool {
	if s.navigation == nil {
		return false
	}
	levels, _ := s.navigation.LevelsFor(mediaType)
	for _, level := range levels {
		if slices.Contains(level.Subtypes, subtype) {
			return true
		}
	}
	return false
}

// ListPersonKnownFor answers what one library's providers know a person for.
func (s *Server) ListPersonKnownFor(w http.ResponseWriter, r *http.Request, id int64, params gen.ListPersonKnownForParams) {
	if s.people == nil {
		s.unavailable(w, "people are not available")
		return
	}
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if _, err := access.Category(params.Category, settings.PermissionRead); err != nil {
		writeError(w, s.logger, err)
		return
	}
	visible, ok := s.personVisibility(w, r)
	if !ok {
		return
	}
	titles, err := s.people.KnownFor(r.Context(), id, params.Category, visible)
	if errors.Is(err, ErrPersonNotFound) {
		s.notFound(w, "no such person")
		return
	}
	if err != nil {
		writeProblem(w, s.logger, http.StatusBadGateway, TypeUnavailable, "Provider unavailable", "the providers could not be asked")
		return
	}
	writeJSON(w, s.logger, http.StatusOK, titles)
}

// OrganisationKnownForReader is what a studio's, label's or publisher's page lists beyond its works in the library.
type OrganisationKnownForReader interface {
	OrganisationKnownFor(ctx context.Context, id, categoryID int64, visible []int64) ([]gen.KnownFor, error)
}

// ListOrganisationKnownFor answers what one library's providers list for an organisation.
func (s *Server) ListOrganisationKnownFor(w http.ResponseWriter, r *http.Request, id int64, params gen.ListOrganisationKnownForParams) {
	reader, ok := s.people.(OrganisationKnownForReader)
	if !ok {
		s.unavailable(w, "organisations are not available")
		return
	}
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if _, err := access.Category(params.Category, settings.PermissionRead); err != nil {
		writeError(w, s.logger, err)
		return
	}
	visible, ok := s.personVisibility(w, r)
	if !ok {
		return
	}
	titles, err := reader.OrganisationKnownFor(r.Context(), id, params.Category, visible)
	if err != nil {
		writeProblem(w, s.logger, http.StatusBadGateway, TypeUnavailable, "Provider unavailable", "the providers could not be asked")
		return
	}
	writeJSON(w, s.logger, http.StatusOK, titles)
}

func (s *Server) routeListOrganisationKnownFor(w http.ResponseWriter, r *http.Request) {
	id, err := parsePathID(w, s, r, "id", "an organisation id must be a number")
	if err != nil {
		return
	}
	category, err := strconv.ParseInt(r.URL.Query().Get("category"), 10, 64)
	if err != nil {
		s.badRequest(w, "category must be a number")
		return
	}
	s.ListOrganisationKnownFor(w, r, id, gen.ListOrganisationKnownForParams{Category: category})
}

func (s *Server) routeListPersonKnownFor(w http.ResponseWriter, r *http.Request) {
	id, err := parsePathID(w, s, r, "id", "a person id must be a number")
	if err != nil {
		return
	}
	category, err := strconv.ParseInt(r.URL.Query().Get("category"), 10, 64)
	if err != nil {
		s.badRequest(w, "category must be a number")
		return
	}
	s.ListPersonKnownFor(w, r, id, gen.ListPersonKnownForParams{Category: category})
}

// creditViews maps credits with each work's status colour as of now.
func creditViews(credits []PersonCreditRow, now time.Time) []gen.WorkCredit {
	views := make([]gen.WorkCredit, len(credits))
	for index, credit := range credits {
		view := gen.WorkCredit{CategoryId: credit.CategoryID, Role: credit.Role, Work: personWorkView(credit.Work, now)}
		if credit.Character != "" {
			view.Character = &credit.Character
		}
		if len(credit.Parts) > 0 {
			view.Parts = &credit.Parts
		}
		views[index] = view
	}
	return views
}

func personWorkView(row PersonWorkRow, now time.Time) gen.PersonWork {
	view := gen.PersonWork{
		Id: row.ID, MediaType: row.MediaType, Title: row.Title, SortTitle: row.SortTitle,
		Year: yearOf(row.Year), PrimaryType: row.PrimaryType, OnDisk: row.OnDisk,
		PresentCount: row.PresentCount, RequiredCount: row.RequiredCount,
		Status: gen.PersonWorkStatus(albumStatus(row, now)),
	}
	if row.Composer != "" {
		view.Composer, view.ComposerSort = &row.Composer, &row.ComposerSort
	}
	if len(row.SecondaryTypes) > 0 {
		view.SecondaryTypes = &row.SecondaryTypes
	}
	if row.CatalogueOnly {
		view.CatalogueOnly = &row.CatalogueOnly
	}
	if row.WantedState != nil {
		state := gen.PersonWorkWantedState(*row.WantedState)
		view.WantedState = &state
	}
	if row.PosterURL != "" {
		view.PosterUrl = &row.PosterURL
	}
	return view
}

// RemovePerson stops following an artist and forgets them (revision 7.3).
// Administrator only, and deliberately not a DELETE on /people/{id}: the
// files stay, so this removes a relationship rather than the content.
func (s *Server) RemovePerson(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.personRemover == nil {
		s.unavailable(w, "people are not available")
		return
	}
	if err := s.personRemover.Remove(r.Context(), id, access.UserID()); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			s.notFound(w, "no such person")
			return
		}
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// personVisibility is the libraries the caller may read; false means the answer was already written.
func (s *Server) personVisibility(w http.ResponseWriter, r *http.Request) ([]int64, bool) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return nil, false
	}
	_, categoryIDs := s.visibleAt(access, settings.PermissionRead)
	if categoryIDs == nil {
		categoryIDs = []int64{}
	}
	return categoryIDs, true
}

// EditPerson renames a person or sets their gender and attributes by hand.
func (s *Server) EditPerson(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	var body gen.PersonEdit
	if !s.decodeBody(w, r, maxUserBody, &body, "expected a name and the attributes") {
		return
	}
	if strings.TrimSpace(body.Name) == "" {
		s.badRequest(w, "expected a name and the attributes")
		return
	}
	if s.personEditor == nil {
		s.unavailable(w, "people are not available")
		return
	}
	if err := s.personEditor.Edit(r.Context(), id, body); err != nil {
		s.writePersonError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// MergePerson folds a person into another.
func (s *Server) MergePerson(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	var body struct {
		IntoID int64 `json:"into_id"`
	}
	if !s.decodeBody(w, r, maxUserBody, &body, "expected into_id, another person") {
		return
	}
	if body.IntoID <= 0 || body.IntoID == id {
		s.badRequest(w, "expected into_id, another person")
		return
	}
	if s.personEditor == nil {
		s.unavailable(w, "people are not available")
		return
	}
	if err := s.personEditor.Merge(r.Context(), id, body.IntoID); err != nil {
		s.writePersonError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) writePersonError(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrPersonNotFound) {
		s.notFound(w, "no such person")
		return
	}
	writeError(w, s.logger, err)
}
