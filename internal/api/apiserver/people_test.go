package apiserver_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/platform/paginate"
)

// fakePeopleReader mirrors fakeWorksReader: records the arguments it was
// called with and answers canned rows, without a real library.db.
type fakePeopleReader struct {
	rows       []gen.PersonEntry
	detail     gen.PersonDetail
	credits    []apiserver.PersonCreditRow
	detailErr  error
	lastQuery  apiserver.PeopleQuery
	lastCursor paginate.TextCursor
	lastID     int64
	// lastVisible is what the detail read was told the caller may see.
	lastVisible []int64
}

func (f *fakePeopleReader) ListPeople(
	_ context.Context, query apiserver.PeopleQuery, cursor paginate.TextCursor, pageSize int,
) ([]gen.PersonEntry, error) {
	f.lastQuery = query
	f.lastCursor = cursor
	if len(f.rows) > pageSize {
		return f.rows[:pageSize], nil
	}
	return f.rows, nil
}

func (f *fakePeopleReader) GetPersonDetail(_ context.Context, id int64, visible []int64) (gen.PersonDetail, error) {
	f.lastID, f.lastVisible = id, visible
	if f.detailErr != nil {
		return gen.PersonDetail{}, f.detailErr
	}
	return f.detail, nil
}

// PersonCredits serves the credits a test set, the cursor being how many were served before.
func (f *fakePeopleReader) PersonCredits(_ context.Context, _ int64, _ []int64, cursor string, limit int) ([]apiserver.PersonCreditRow, string, error) {
	return pageOf(f.credits, cursor, limit)
}

// pageOf cuts one page from rows by a cursor that counts the rows served so far.
func pageOf(rows []apiserver.PersonCreditRow, cursor string, limit int) ([]apiserver.PersonCreditRow, string, error) {
	start, _ := strconv.Atoi(cursor)
	if start >= len(rows) {
		return nil, "", nil
	}
	end := min(start+limit, len(rows))
	if end == len(rows) {
		return rows[start:end], "", nil
	}
	return rows[start:end], strconv.Itoa(end), nil
}

func (f *fakePeopleReader) KnownFor(_ context.Context, id, _ int64, visible []int64) ([]gen.KnownFor, error) {
	f.lastID, f.lastVisible = id, visible
	return []gen.KnownFor{}, f.detailErr
}

// fakePeopleSubscriber records what Remove was called with.
type fakePeopleSubscriber struct {
	err            error
	removeCalled   bool
	removePersonID int64
	removeUserID   int64
}

func (f *fakePeopleSubscriber) Remove(_ context.Context, personID, userID int64) error {
	f.removeCalled = true
	f.removePersonID, f.removeUserID = personID, userID
	return f.err
}

// fakeFollower records the last follow call.
type fakeFollower struct {
	err         error
	called      string
	subject     string
	subjectID   int64
	userID      int64
	visible     []int64
	request     gen.FollowRequest
	categoryID  int64
	previewWith gen.FollowPreview
}

func (f *fakeFollower) record(call, subject string, id, user int64, visible []int64) {
	f.called, f.subject, f.subjectID, f.userID, f.visible = call, subject, id, user, visible
}

func (f *fakeFollower) Follows(_ context.Context, subject string, id, user int64, visible []int64) ([]gen.Follow, error) {
	f.record("follows", subject, id, user, visible)
	return []gen.Follow{}, f.err
}

func (f *fakeFollower) Follow(_ context.Context, subject string, id, user int64, visible []int64, request gen.FollowRequest) (gen.Follow, error) {
	f.record("follow", subject, id, user, visible)
	f.request = request
	return gen.Follow{Id: 1, CategoryId: request.CategoryId, Roles: []string{}, Options: map[string][]string{}}, f.err
}

func (f *fakeFollower) Unfollow(_ context.Context, subject string, id, user, categoryID int64, visible []int64) error {
	f.record("unfollow", subject, id, user, visible)
	f.categoryID = categoryID
	return f.err
}

func (f *fakeFollower) Preview(_ context.Context, subject string, id, _ int64, visible []int64, request gen.FollowRequest) (gen.FollowPreview, error) {
	f.record("preview", subject, id, 0, visible)
	f.request = request
	return f.previewWith, f.err
}

func TestListPeople_ResponseShapeAndCursor(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	disambiguation := "band"
	fixture.people.rows = []gen.PersonEntry{
		{Id: 1, Name: "Katupoken", SortName: "Katupoken", Disambiguation: &disambiguation, Monitored: true, Roles: []string{"artist"}, Works: 3},
		{Id: 2, Name: "Vutu Doci", SortName: "Doci, Vutu", Roles: []string{"artist"}},
	}

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/people?limit=1"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d (%s)", recorder.Code, recorder.Body)
	}

	var body struct {
		Items []struct {
			ID             int64   `json:"id"`
			Name           string  `json:"name"`
			Disambiguation *string `json:"disambiguation"`
			Monitored      bool    `json:"monitored"`
		} `json:"items"`
		NextCursor string `json:"next_cursor"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(body.Items) != 1 || body.Items[0].Name != "Katupoken" {
		t.Fatalf("items = %+v, want exactly the first row (limit=1)", body.Items)
	}
	if body.Items[0].Disambiguation == nil || *body.Items[0].Disambiguation != "band" {
		t.Errorf("Disambiguation = %v, want \"band\"", body.Items[0].Disambiguation)
	}
	if !body.Items[0].Monitored {
		t.Error("Monitored = false, want true")
	}
	if body.NextCursor == "" {
		t.Error("NextCursor is empty, want a cursor: there is a second row beyond the limit")
	}
}

func TestListPeople_MonitoredAndQueryParamsReachTheFilter(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/people?monitored=true&q=Rad&role=actor,%20director&sort=works&dir=desc"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d (%s)", recorder.Code, recorder.Body)
	}
	query := fixture.people.lastQuery
	if query.Monitored == nil || !*query.Monitored || query.NameContains != "Rad" || !slices.Equal(query.Roles, []string{"actor", "director"}) ||
		query.Sort != "works" || !query.Desc {
		t.Errorf("query = %+v, want monitored, prefix Rad, the two roles, by works descending", query)
	}
}

// People belong to the library, not to one of its sections: a list asked for one section covers them all.
func TestListPeople_ASectionListCoversTheLibrary(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")
	scenes, err := fixture.cache.CreateCategory(t.Context(), "adult", "Library", 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.cache.SetCategoryKind(t.Context(), scenes.ID, "scenes"); err != nil {
		t.Fatal(err)
	}
	films, err := fixture.cache.AddLibraryType(t.Context(), scenes.ID, "adult", "movies")
	if err != nil {
		t.Fatal(err)
	}
	other, err := fixture.cache.CreateCategory(t.Context(), "music", "Music", 2)
	if err != nil {
		t.Fatal(err)
	}

	fixture.do(authedGet(t, cookies, fmt.Sprintf("/api/v1/people?category=%d", scenes.ID)))
	if query := fixture.people.lastQuery; query.Category != 0 || !slices.Equal(query.Visible, []int64{scenes.ID, films.ID}) {
		t.Errorf("section list = %+v, want category 0 over both sections", query)
	}
	fixture.do(authedGet(t, cookies, fmt.Sprintf("/api/v1/people?category=%d", other.ID)))
	if query := fixture.people.lastQuery; query.Category != other.ID {
		t.Errorf("plain library list = %+v, want its own category", query)
	}
}

// A whole library spans every member whatever its type; access is one for a library, so it is all or nothing.
func TestListPeople_AWholeLibraryCoversEveryMember(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	reader := fixture.createUser(t, "reader", settings.RoleUser)
	series, err := fixture.cache.CreateCategory(t.Context(), "tv", "Anime", 1)
	if err != nil {
		t.Fatal(err)
	}
	films, err := fixture.cache.AddLibraryType(t.Context(), series.ID, "movie", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := fixture.cache.SetCategoryAccess(t.Context(), reader.ID, series.ID, settings.PermissionNone); err != nil {
		t.Fatal(err)
	}

	for _, list := range []string{"people", "organisations"} {
		target := fmt.Sprintf("/api/v1/%s?category=%d&whole_library=true", list, series.ID)
		query := func() apiserver.PeopleQuery {
			if list == "people" {
				return fixture.people.lastQuery
			}
			return fixture.organisations.lastQuery
		}
		fixture.do(authedGet(t, fixture.signIn(t, "admin"), target))
		if got := query(); got.Category != 0 || !slices.Equal(got.Visible, []int64{series.ID, films.ID}) {
			t.Errorf("%s of a whole library = %+v, want both members", list, got)
		}
		if recorder := fixture.do(authedGet(t, fixture.signIn(t, "reader"), target)); recorder.Code != http.StatusNotFound {
			t.Errorf("%s of a library the caller may not read = %d, want 404", list, recorder.Code)
		}
		fixture.do(authedGet(t, fixture.signIn(t, "admin"), fmt.Sprintf("/api/v1/%s?category=%d", list, series.ID)))
		if got := query(); got.Category != series.ID {
			t.Errorf("%s without whole_library = %+v, want the member asked for", list, got)
		}
	}
}

// Crossovers of a whole library are one list by name, paged across the members.
func TestListCrossovers_AWholeLibraryMergesItsMembers(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	series, err := fixture.cache.CreateCategory(t.Context(), "tv", "Anime", 1)
	if err != nil {
		t.Fatal(err)
	}
	films, err := fixture.cache.AddLibraryType(t.Context(), series.ID, "movie", "")
	if err != nil {
		t.Fatal(err)
	}
	fixture.crossovers.byCategory = map[int64][]gen.Crossover{
		series.ID: {{Id: 1, Name: "Amber"}, {Id: 3, Name: "Cedar"}},
		films.ID:  {{Id: 2, Name: "Birch"}},
	}
	cookies := fixture.signIn(t, "admin")
	page := func(query string) (names []string, next string) {
		recorder := fixture.do(authedGet(t, cookies, fmt.Sprintf("/api/v1/crossovers?category_id=%d%s", series.ID, query)))
		var body struct {
			Events     []gen.Crossover `json:"events"`
			NextCursor string          `json:"next_cursor"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
			t.Fatalf("%v in %s", err, recorder.Body)
		}
		for _, event := range body.Events {
			names = append(names, event.Name)
		}
		return names, body.NextCursor
	}

	first, next := page("&whole_library=true&limit=2")
	second, end := page("&whole_library=true&limit=2&cursor=" + next)
	if !slices.Equal(first, []string{"Amber", "Birch"}) || !slices.Equal(second, []string{"Cedar"}) || end != "" {
		t.Errorf("pages = %v, %v (%q), want the merged list in two pages", first, second, end)
	}
	if own, _ := page(""); !slices.Equal(own, []string{"Amber", "Cedar"}) {
		t.Errorf("without whole_library = %v, want the member's own", own)
	}
}

func TestGetPerson_ResponseShape(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	biography := "English singer-songwriter."
	primaryType := "Album"
	wantedState := "PARTIAL"
	fixture.people.detail = gen.PersonDetail{
		Id: 7, Name: "Vutu Doci", SortName: "Doci, Vutu", Biography: &biography,
		Aliases: []string{"Cathy"}, Genres: []string{"Art Pop"}, Ids: map[string]string{},
		Libraries: []gen.PersonLibrary{{CategoryId: 3, Role: "artist", Works: 1}},
	}
	fixture.people.credits = []apiserver.PersonCreditRow{{CategoryID: 3, Role: "artist", Work: apiserver.PersonWorkRow{
		ID: 41, MediaType: "music", Title: "Cotevo of Love", SortTitle: "cotevo of love",
		PrimaryType: &primaryType, WantedState: &wantedState, OnDisk: true,
	}}}

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/people/7"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d (%s)", recorder.Code, recorder.Body)
	}
	if fixture.people.lastID != 7 {
		t.Errorf("GetPersonDetail called with id %d, want 7", fixture.people.lastID)
	}

	var body struct {
		Name      string   `json:"name"`
		Biography *string  `json:"biography"`
		Aliases   []string `json:"aliases"`
		Genres    []string `json:"genres"`
		Credits   []struct {
			CategoryID int64  `json:"category_id"`
			Role       string `json:"role"`
			Work       struct {
				ID          int64   `json:"id"`
				Title       string  `json:"title"`
				PrimaryType *string `json:"primary_type"`
				WantedState *string `json:"wanted_state"`
				OnDisk      bool    `json:"on_disk"`
				Status      string  `json:"status"`
			} `json:"work"`
		} `json:"credits"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if body.Name != "Vutu Doci" {
		t.Errorf("Name = %q, want Vutu Doci", body.Name)
	}
	if body.Biography == nil || *body.Biography != biography {
		t.Errorf("Biography = %v, want %q", body.Biography, biography)
	}
	if len(body.Aliases) != 1 || body.Aliases[0] != "Cathy" {
		t.Errorf("Aliases = %+v, want [Cathy]", body.Aliases)
	}
	if len(body.Genres) != 1 || body.Genres[0] != "Art Pop" {
		t.Errorf("Genres = %+v, want [Art Pop]", body.Genres)
	}
	if len(body.Credits) != 1 || body.Credits[0].Work.Title != "Cotevo of Love" || body.Credits[0].CategoryID != 3 {
		t.Fatalf("Credits = %+v, want [Cotevo of Love] in library 3", body.Credits)
	}
	work := body.Credits[0].Work
	if work.PrimaryType == nil || *work.PrimaryType != "Album" {
		t.Errorf("PrimaryType = %v, want Album", work.PrimaryType)
	}
	if work.WantedState == nil || *work.WantedState != "PARTIAL" {
		t.Errorf("WantedState = %v, want PARTIAL", work.WantedState)
	}
	if !work.OnDisk {
		t.Errorf("OnDisk = false, want true")
	}
}

func TestGetPerson_MissingPersonAnswers404(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	fixture.people.detailErr = apiserver.ErrPersonNotFound

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/people/404"))
	if recorder.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404 for a person id the reader reports missing", recorder.Code)
	}
}

func TestGetPerson_NonNumericIDAnswers400(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/people/not-a-number"))
	if recorder.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400 for a non-numeric id", recorder.Code)
	}
}

// requestingListener signs in a user holding permission in the one music library.
func requestingListener(t *testing.T, permission settings.Permission) (worksFixture, settings.User, []*http.Cookie) {
	t.Helper()
	fixture := newWorksFixture(t)
	category, _ := fixture.createCategoryWithRoot(t, "Music", "/media/music")
	user := fixture.createUser(t, "listener", settings.RoleReadonly)
	if err := fixture.cache.SetCategoryAccess(t.Context(), user.ID, category.ID, permission); err != nil {
		t.Fatalf("SetCategoryAccess: %v", err)
	}
	return fixture, user, fixture.signIn(t, "listener")
}

// A follow adds works to a library: it needs request there, and reaches the follower as the caller.
func TestFollowPerson_NeedsRequestInTheLibrary(t *testing.T) {
	fixture, _, cookies := requestingListener(t, settings.PermissionRead)
	music := fixture.cache.Snapshot().Categories()[0]
	body := fmt.Sprintf(`{"category_id":%d,"roles":["artist"],"options":{"include_primary_types":["Album"]},"back_catalogue":true}`, music.ID)
	if recorder := fixture.do(authedPut(t, cookies, "/api/v1/people/7/follow", body)); recorder.Code != http.StatusForbidden || fixture.follower.called != "" {
		t.Errorf("read only: status %d, called %q; want 403 and nothing followed", recorder.Code, fixture.follower.called)
	}

	fixture, user, cookies := requestingListener(t, settings.PermissionAdd)
	music = fixture.cache.Snapshot().Categories()[0]
	body = fmt.Sprintf(`{"category_id":%d,"roles":["artist"],"options":{"include_primary_types":["Album"]},"back_catalogue":true}`, music.ID)
	recorder := fixture.do(authedPut(t, cookies, "/api/v1/people/7/follow", body))
	follower := fixture.follower
	if recorder.Code != http.StatusOK || follower.called != "follow" || follower.subject != apiserver.SubjectPerson || follower.subjectID != 7 ||
		follower.userID != user.ID || !slices.Equal(follower.visible, []int64{music.ID}) || follower.request.CategoryId != music.ID ||
		!slices.Equal((*follower.request.Options)["include_primary_types"], []string{"Album"}) {
		t.Errorf("request: status %d (%s), follower %+v; want 200 as the caller into library %d", recorder.Code, recorder.Body, follower, music.ID)
	}
}

func TestFollow_AnswersByWhatTheFollowerReports(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want int
	}{
		{apiserver.ErrPersonNotFound, http.StatusNotFound},
		{apiserver.ErrOrganisationNotFound, http.StatusNotFound},
		{apiserver.ErrNotFollowable, http.StatusBadRequest},
		{apiserver.ErrFollowSourceMissing, http.StatusConflict},
	} {
		fixture, _, cookies := requestingListener(t, settings.PermissionAdd)
		music := fixture.cache.Snapshot().Categories()[0]
		fixture.follower.err = tc.err
		recorder := fixture.do(authedPost(t, cookies, "/api/v1/organisations/3/follow/preview", fmt.Sprintf(`{"category_id":%d}`, music.ID)))
		if recorder.Code != tc.want || fixture.follower.subject != apiserver.SubjectOrganisation {
			t.Errorf("%v: status %d, subject %q; want %d", tc.err, recorder.Code, fixture.follower.subject, tc.want)
		}
	}
}

func TestUnfollowPerson_NamesTheLibrary(t *testing.T) {
	fixture, user, cookies := requestingListener(t, settings.PermissionAdd)
	music := fixture.cache.Snapshot().Categories()[0]
	recorder := fixture.do(authedDelete(t, cookies, fmt.Sprintf("/api/v1/people/7/follow?category_id=%d", music.ID)))
	if recorder.Code != http.StatusNoContent || fixture.follower.called != "unfollow" || fixture.follower.categoryID != music.ID ||
		fixture.follower.userID != user.ID {
		t.Errorf("status %d, follower %+v; want 204 for library %d as the caller", recorder.Code, fixture.follower, music.ID)
	}
}

func TestRemovePerson_RequiresAdministrator(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "listener", settings.RoleReadonly)
	cookies := fixture.signIn(t, "listener")

	recorder := fixture.do(authedPost(t, cookies, "/api/v1/people/1/remove", ""))
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", recorder.Code)
	}
	if fixture.subscriber.removeCalled {
		t.Error("a non-administrator must not reach the engine")
	}
}

// The subscription removed is the caller's own, so the user id has to reach
// the engine rather than being guessed there.
func TestRemovePerson_PassesThePersonAndCallingUser(t *testing.T) {
	fixture := newWorksFixture(t)
	user := fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	recorder := fixture.do(authedPost(t, cookies, "/api/v1/people/7/remove", ""))
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d, body = %s, want 204", recorder.Code, recorder.Body)
	}
	if fixture.subscriber.removePersonID != 7 {
		t.Errorf("removePersonID = %d, want 7", fixture.subscriber.removePersonID)
	}
	if fixture.subscriber.removeUserID != user.ID {
		t.Errorf("removeUserID = %d, want %d", fixture.subscriber.removeUserID, user.ID)
	}
}

// The spec declares a 404 for a missing person; before this was checked the
// handler answered 500, which is the "declares a 404 that can never fire"
// defect this codebase has now hit twice.
func TestRemovePerson_MissingPersonIsNotFound(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")
	fixture.subscriber.err = sql.ErrNoRows

	recorder := fixture.do(authedPost(t, cookies, "/api/v1/people/999/remove", ""))
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (%s)", recorder.Code, recorder.Body)
	}
}

// fakeArtistActions records which libraries an artist search named.
type fakeArtistActions struct{ searchedCategories []int64 }

func (f *fakeArtistActions) SearchMissing(_ context.Context, _ int64, categoryIDs []int64) (bool, error) {
	f.searchedCategories = categoryIDs
	return false, nil
}
func (f *fakeArtistActions) Refresh(context.Context, int64) (bool, error)     { return false, nil }
func (f *fakeArtistActions) MonitorAll(context.Context, int64) (int64, error) { return 0, nil }

// "Search all missing" sends downloads: only the libraries the caller may request in are searched.
func TestSearchPersonMissing_SearchesOnlyTheLibrariesTheCallerMayRequestIn(t *testing.T) {
	fixture, _, cookies := requestingListener(t, settings.PermissionRead)
	if recorder := fixture.do(authedPost(t, cookies, "/api/v1/people/7/search", "")); recorder.Code != http.StatusForbidden ||
		fixture.artistActions.searchedCategories != nil {
		t.Errorf("read only: status %d, searched %v; want 403 and nothing searched", recorder.Code, fixture.artistActions.searchedCategories)
	}

	fixture, _, cookies = requestingListener(t, settings.PermissionAdd)
	music := fixture.cache.Snapshot().Categories()[0]
	recorder := fixture.do(authedPost(t, cookies, "/api/v1/people/7/search", ""))
	if recorder.Code != http.StatusAccepted || !slices.Equal(fixture.artistActions.searchedCategories, []int64{music.ID}) {
		t.Errorf("request: status %d, searched %v; want 202 in library %d", recorder.Code, fixture.artistActions.searchedCategories, music.ID)
	}
}

// The people list and a person's page are read as the caller: only the libraries they may see decide who exists
// for them, and a person the reader does not find for them is a 404.
func TestPeople_AreReadAsTheCallerMaySeeThem(t *testing.T) {
	fixture := newWorksFixture(t)
	shown, err := fixture.cache.CreateCategory(t.Context(), "music", "Shown", 10)
	if err != nil {
		t.Fatalf("CreateCategory: %v", err)
	}
	if _, err := fixture.cache.CreateCategory(t.Context(), "tv", "Hidden", 20); err != nil {
		t.Fatalf("CreateCategory: %v", err)
	}
	user := fixture.createUser(t, "listener", settings.RoleReadonly)
	if err := fixture.cache.SetCategoryAccess(t.Context(), user.ID, shown.ID, settings.PermissionRead); err != nil {
		t.Fatalf("SetCategoryAccess: %v", err)
	}
	cookies := fixture.signIn(t, "listener")

	if recorder := fixture.do(authedGet(t, cookies, "/api/v1/people")); recorder.Code != http.StatusOK {
		t.Fatalf("list status = %d, body = %s", recorder.Code, recorder.Body)
	}
	want := []int64{shown.ID}
	if got := fixture.people.lastQuery.Visible; !reflect.DeepEqual(got, want) {
		t.Errorf("the list was read as %+v, want %+v", got, want)
	}

	fixture.people.detailErr = apiserver.ErrPersonNotFound
	recorder := fixture.do(authedGet(t, cookies, "/api/v1/people/9"))
	if recorder.Code != http.StatusNotFound {
		t.Errorf("a person the caller may not know of: status = %d, want 404", recorder.Code)
	}
	if got := fixture.people.lastVisible; !reflect.DeepEqual(got, want) {
		t.Errorf("the person was read as %+v, want %+v", got, want)
	}
}

// fakeOrganisationsReader records the libraries the caller may see.
type fakeOrganisationsReader struct {
	lastQuery   apiserver.PeopleQuery
	lastVisible []int64
	detailErr   error
	credits     []apiserver.PersonCreditRow
}

func (f *fakeOrganisationsReader) ListOrganisations(_ context.Context, query apiserver.PeopleQuery, _ paginate.TextCursor, _ int) ([]gen.OrganisationEntry, error) {
	f.lastQuery = query
	return []gen.OrganisationEntry{}, nil
}

func (f *fakeOrganisationsReader) GetOrganisation(_ context.Context, _ int64, visible []int64) (gen.OrganisationDetail, error) {
	f.lastVisible = visible
	return gen.OrganisationDetail{}, f.detailErr
}

func (f *fakeOrganisationsReader) OrganisationCredits(_ context.Context, _ int64, _ []int64, cursor string, limit int) ([]apiserver.PersonCreditRow, string, error) {
	return pageOf(f.credits, cursor, limit)
}

// Organisations are read as the caller may see them, exactly as people are.
func TestOrganisations_AreReadAsTheCallerMaySeeThem(t *testing.T) {
	fixture := newWorksFixture(t)
	shown, err := fixture.cache.CreateCategory(t.Context(), "music", "Shown", 10)
	if err != nil {
		t.Fatalf("CreateCategory: %v", err)
	}
	hidden, err := fixture.cache.CreateCategory(t.Context(), "tv", "Hidden", 20)
	if err != nil {
		t.Fatalf("CreateCategory: %v", err)
	}
	user := fixture.createUser(t, "listener", settings.RoleReadonly)
	if err := fixture.cache.SetCategoryAccess(t.Context(), user.ID, shown.ID, settings.PermissionRead); err != nil {
		t.Fatalf("SetCategoryAccess: %v", err)
	}
	cookies := fixture.signIn(t, "listener")
	want := []int64{shown.ID}

	if recorder := fixture.do(authedGet(t, cookies, "/api/v1/organisations")); recorder.Code != http.StatusOK {
		t.Fatalf("list status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if got := fixture.organisations.lastQuery.Visible; !reflect.DeepEqual(got, want) {
		t.Errorf("the list was read as %+v, want %+v", got, want)
	}
	if recorder := fixture.do(authedGet(t, cookies, fmt.Sprintf("/api/v1/organisations?category=%d", hidden.ID))); recorder.Code != http.StatusNotFound {
		t.Errorf("a library the caller may not read: status = %d, want 404", recorder.Code)
	}

	fixture.organisations.detailErr = apiserver.ErrOrganisationNotFound
	if recorder := fixture.do(authedGet(t, cookies, "/api/v1/organisations/9")); recorder.Code != http.StatusNotFound {
		t.Errorf("an organisation the caller may not know of: status = %d, want 404", recorder.Code)
	}
	if got := fixture.organisations.lastVisible; !reflect.DeepEqual(got, want) {
		t.Errorf("the organisation was read as %+v, want %+v", got, want)
	}
}

// SEC-16: an account that may only ask cannot follow, which would make a whole catalogue wanted.
func TestFollowPerson_ARequestOnlyAccountIsRefused(t *testing.T) {
	fixture, _, cookies := requestingListener(t, settings.PermissionRequest)
	music := fixture.cache.Snapshot().Categories()[0]
	body := fmt.Sprintf(`{"category_id":%d,"roles":["artist"]}`, music.ID)
	if recorder := fixture.do(authedPut(t, cookies, "/api/v1/people/7/follow", body)); recorder.Code != http.StatusForbidden || fixture.follower.called != "" {
		t.Errorf("status %d, called %q; want 403 and nothing followed", recorder.Code, fixture.follower.called)
	}
	if recorder := fixture.do(authedDelete(t, cookies, fmt.Sprintf("/api/v1/people/7/follow?category_id=%d", music.ID))); recorder.Code != http.StatusForbidden {
		t.Errorf("unfollow: status %d, want 403", recorder.Code)
	}
}

// V6 / SEC-13: a credit on a work carrying a tag the account is blocked from is left out of the person's page.
func TestGetPerson_LeavesOutCreditsOnWorksWithATagTheAccountIsBlockedFrom(t *testing.T) {
	fixture := newWorksFixture(t)
	category, _ := fixture.createCategoryWithRoot(t, "Music", "/media/music")
	user := fixture.createUser(t, "listener", settings.RoleReadonly)
	if err := fixture.cache.SetCategoryAccess(t.Context(), user.ID, category.ID, settings.PermissionRead); err != nil {
		t.Fatal(err)
	}
	if err := fixture.cache.SetUserBlockedTags(t.Context(), user.ID, []settings.UserBlockedTag{{TagID: 1, Name: "Rock"}}); err != nil {
		t.Fatal(err)
	}
	cookies := fixture.signIn(t, "listener")
	fixture.people.detail = gen.PersonDetail{Id: 7, Name: "Vutu Doci", SortName: "Doci, Vutu", Aliases: []string{}, Genres: []string{}, Ids: map[string]string{}}
	fixture.people.credits = []apiserver.PersonCreditRow{
		{CategoryID: category.ID, Role: "artist", Work: apiserver.PersonWorkRow{ID: 41, MediaType: "music", Title: "Open Album", SortTitle: "open album"}},
		{CategoryID: category.ID, Role: "artist", Work: apiserver.PersonWorkRow{ID: 42, MediaType: "music", Title: "Kept Album", SortTitle: "kept album"}},
	}
	fixture.workEditor.carrying = map[int64]bool{42: true}

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/people/7"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d (%s)", recorder.Code, recorder.Body)
	}
	var body struct {
		Credits []struct {
			Work struct {
				ID int64 `json:"id"`
			} `json:"work"`
		} `json:"credits"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Credits) != 1 || body.Credits[0].Work.ID != 41 {
		t.Errorf("credits %+v, want only work 41", body.Credits)
	}
}

// A work whose subtype has a level of its own (music videos) is no part of the discography.
func TestGetPerson_LeavesOutWorksOfASubtypeWithItsOwnLevel(t *testing.T) {
	navigation := fakeNavigation{"music": {{Key: "videos", Label: "Videos", Entity: model.LevelEntityWork, Subtypes: []string{"Concert video"}}}}
	fixture := newWorksFixtureWithLibrarySizeAndNavigation(t, nil, navigation)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")
	album, video := "Album", "Concert video"
	fixture.people.detail = gen.PersonDetail{Id: 7, Name: "Vutu Doci", SortName: "Doci, Vutu", Ids: map[string]string{}}
	fixture.people.credits = []apiserver.PersonCreditRow{
		{CategoryID: 3, Role: "artist", Work: apiserver.PersonWorkRow{ID: 41, MediaType: "music", Title: "Cotevo of Love", PrimaryType: &album}},
		{CategoryID: 3, Role: "artist", Work: apiserver.PersonWorkRow{ID: 42, MediaType: "music", Title: "Cotevo Live", PrimaryType: &video}},
	}

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/people/7"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d (%s)", recorder.Code, recorder.Body)
	}
	var body struct {
		Credits []struct {
			Work struct {
				ID int64 `json:"id"`
			} `json:"work"`
		} `json:"credits"`
		Videos []struct {
			Work struct {
				ID int64 `json:"id"`
			} `json:"work"`
		} `json:"videos"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(body.Credits) != 1 || body.Credits[0].Work.ID != 41 {
		t.Errorf("credits = %+v, want only work 41", body.Credits)
	}
	if len(body.Videos) != 1 || body.Videos[0].Work.ID != 42 {
		t.Errorf("videos = %+v, want only work 42", body.Videos)
	}
}

// An organisation page applies the same viewer filter as a person page: held works do not show.
func TestGetOrganisation_LeavesOutCreditsOnHeldWorks(t *testing.T) {
	fixture := newWorksFixture(t)
	category, _ := fixture.createCategoryWithRoot(t, "Music", "/media/music")
	user := fixture.createUser(t, "listener", settings.RoleReadonly)
	if err := fixture.cache.SetCategoryAccess(t.Context(), user.ID, category.ID, settings.PermissionRead); err != nil {
		t.Fatal(err)
	}
	if err := fixture.cache.SetUserBlockedTags(t.Context(), user.ID, []settings.UserBlockedTag{{TagID: 1, Name: "Rock"}}); err != nil {
		t.Fatal(err)
	}
	cookies := fixture.signIn(t, "listener")
	fixture.organisations.credits = []apiserver.PersonCreditRow{
		{CategoryID: category.ID, Role: "label", Work: apiserver.PersonWorkRow{ID: 41, MediaType: "music", Title: "Open Album", SortTitle: "open album"}},
		{CategoryID: category.ID, Role: "label", Work: apiserver.PersonWorkRow{ID: 42, MediaType: "music", Title: "Kept Album", SortTitle: "kept album"}},
	}
	fixture.workEditor.carrying = map[int64]bool{42: true}

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/organisations/7"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d (%s)", recorder.Code, recorder.Body)
	}
	var body struct {
		Credits []struct {
			Work struct {
				ID int64 `json:"id"`
			} `json:"work"`
		} `json:"credits"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Credits) != 1 || body.Credits[0].Work.ID != 41 {
		t.Errorf("credits %+v, want only work 41", body.Credits)
	}
}

// A whole page of credits is checked against the viewer's restrictions with a fixed number of reads, not one per work.
func TestGetPerson_ViewerRestrictionsAreReadOncePerRestrictionNotOncePerWork(t *testing.T) {
	fixture := newWorksFixture(t)
	category, _ := fixture.createCategoryWithRoot(t, "Music", "/media/music")
	user := fixture.createUser(t, "listener", settings.RoleReadonly)
	if err := fixture.cache.SetCategoryAccess(t.Context(), user.ID, category.ID, settings.PermissionRead); err != nil {
		t.Fatal(err)
	}
	if err := fixture.cache.SetUserBlockedTags(t.Context(), user.ID, []settings.UserBlockedTag{{TagID: 1, Name: "Rock"}}); err != nil {
		t.Fatal(err)
	}
	cookies := fixture.signIn(t, "listener")
	fixture.people.detail = gen.PersonDetail{Id: 7, Name: "Vutu Doci", SortName: "Doci, Vutu", Aliases: []string{}, Genres: []string{}, Ids: map[string]string{}}
	for id := int64(1); id <= 60; id++ {
		fixture.people.credits = append(fixture.people.credits, apiserver.PersonCreditRow{CategoryID: category.ID, Role: "artist", Work: apiserver.PersonWorkRow{ID: id, MediaType: "music", Title: "Album", SortTitle: "album"}})
	}
	fixture.workEditor.carrying = map[int64]bool{42: true}
	fixture.workEditor.viewerReads = 0
	if recorder := fixture.do(authedGet(t, cookies, "/api/v1/people/7")); recorder.Code != http.StatusOK {
		t.Fatalf("status %d (%s)", recorder.Code, recorder.Body)
	}
	if fixture.workEditor.viewerReads != 1 {
		t.Errorf("viewer-restriction reads = %d for 60 credits, want 1 (one blocked tag, no age limit)", fixture.workEditor.viewerReads)
	}
}

// A person with more credits than a page gets a bounded first page and the rest from the cursor, each credit once.
func TestGetPerson_CreditsComeInPagesAndTheCursorContinuesThemOnce(t *testing.T) {
	fixture := newWorksFixture(t)
	category, _ := fixture.createCategoryWithRoot(t, "Music", "/media/music")
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")
	fixture.people.detail = gen.PersonDetail{Id: 7, Name: "Vutu Doci", SortName: "Doci, Vutu", Aliases: []string{}, Genres: []string{}, Ids: map[string]string{}}
	for id := int64(1); id <= 130; id++ {
		fixture.people.credits = append(fixture.people.credits, apiserver.PersonCreditRow{CategoryID: category.ID, Role: "artist", Work: apiserver.PersonWorkRow{ID: id, MediaType: "music", Title: "Album", SortTitle: "album"}})
	}
	type page struct {
		Credits []struct {
			Work struct {
				ID int64 `json:"id"`
			} `json:"work"`
		} `json:"credits"`
		Next       *string `json:"credits_next_cursor"`
		NextCursor *string `json:"next_cursor"`
	}
	read := func(target string) page {
		recorder := fixture.do(authedGet(t, cookies, target))
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s = %d (%s)", target, recorder.Code, recorder.Body)
		}
		var body page
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body
	}
	first := read("/api/v1/people/7")
	if len(first.Credits) != 60 || first.Next == nil {
		t.Fatalf("first page has %d credits, cursor %v; want 60 and a cursor", len(first.Credits), first.Next)
	}
	seen := map[int64]int{}
	for _, c := range first.Credits {
		seen[c.Work.ID]++
	}
	cursor := *first.Next
	for cursor != "" {
		next := read("/api/v1/people/7/credits?cursor=" + cursor + "&limit=60")
		for _, c := range next.Credits {
			seen[c.Work.ID]++
		}
		cursor = ""
		if next.NextCursor != nil {
			cursor = *next.NextCursor
		}
	}
	if len(seen) != 130 {
		t.Errorf("credits seen = %d, want all 130", len(seen))
	}
	for id, count := range seen {
		if count != 1 {
			t.Errorf("work %d came %d times", id, count)
		}
	}
}
