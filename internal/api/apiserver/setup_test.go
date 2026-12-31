package apiserver_test

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/api/auth"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/migrations"
)

// An install with no accounts: the state the wizard exists for.
type setupFixture struct {
	server *apiserver.Server
	cache  *settings.Cache
}

func newSetupFixture(t *testing.T, roots apiserver.RootChecker) setupFixture {
	t.Helper()
	return newSetupFixtureWithCode(t, roots, "")
}

func newSetupFixtureWithCode(t *testing.T, roots apiserver.RootChecker, setupCode string) setupFixture {
	t.Helper()
	directory := t.TempDir()
	backups := filepath.Join(directory, "backups")
	if err := os.MkdirAll(backups, 0o755); err != nil {
		t.Fatalf("create backup directory: %v", err)
	}

	fake := clock.NewFakeAtEpoch()
	opened, err := storetest.Open(t, fake, store.Config{
		Name: "settings", Path: filepath.Join(directory, "settings.db"),
		Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = opened.Close() })

	owner, err := migrations.Settings()
	if err != nil {
		t.Fatalf("migrations: %v", err)
	}
	if err := store.Migrate(t.Context(), opened, backups, owner); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	cache, err := settings.NewCache(t.Context(), opened)
	if err != nil {
		t.Fatalf("NewCache: %v", err)
	}

	server, err := apiserver.New(apiserver.Config{
		Bind: "127.0.0.1", Port: 0, BaseURL: "/", SetupCode: setupCode,
		Checker: fakeChecker{},
		Clock:   fake,
		Logger:  slog.New(slog.DiscardHandler),
		Roots:   roots,
		FS:      fsx.NewMem(fake),
		Auth: apiserver.AuthConfig{
			Mode:     apiserver.AuthLocal,
			Sessions: auth.NewSessions([]byte("0123456789abcdef0123456789abcdef"), fake, time.Hour),
			Settings: cache,
			Clock:    fake,
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return setupFixture{server: server, cache: cache}
}

func (f setupFixture) post(t *testing.T, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(recorder, request)
	return recorder
}

// authed replays a request with the cookies a prior claim/login response set,
// for the PATCH endpoints that require an administrator.
func (f setupFixture) authed(t *testing.T, method, path, body string, cookies []*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	for _, cookie := range cookies {
		request.AddCookie(cookie)
	}
	recorder := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(recorder, request)
	return recorder
}

// The claim closes on the first account, not when the wizard finishes.
func TestCreateFirstAdministrator_ClosesPermanently(t *testing.T) {
	fixture := newSetupFixture(t, nil)

	first := fixture.post(t, "/api/v1/setup/admin",
		`{"username":"avs","password":"correct horse battery"}`)
	if first.Code != http.StatusCreated {
		t.Fatalf("first claim: status = %d, want 201 (%s)", first.Code, first.Body)
	}
	// Signed in by the same response.
	if len(first.Result().Cookies()) == 0 {
		t.Error("the claim did not set a session cookie")
	}

	second := fixture.post(t, "/api/v1/setup/admin",
		`{"username":"attacker","password":"correct horse battery"}`)
	if second.Code != http.StatusConflict {
		t.Errorf("second claim: status = %d, want 409 -- the install is claimable twice",
			second.Code)
	}
	if users := fixture.cache.Snapshot().Users(); len(users) != 1 {
		t.Errorf("%d accounts exist, want 1", len(users))
	}
}

// SEC-6: a password under eight characters is refused with the rule named; no composition rule applies.
func TestCreateFirstAdministrator_RefusesAShortPassword(t *testing.T) {
	fixture := newSetupFixture(t, nil)

	got := fixture.post(t, "/api/v1/setup/admin", `{"username":"avs","password":"x"}`)
	if got.Code != http.StatusBadRequest || !strings.Contains(got.Body.String(), "a password is at least 8 characters") {
		t.Fatalf("status = %d (%s), want 400 naming the rule", got.Code, got.Body)
	}
	if users := fixture.cache.Snapshot().Users(); len(users) != 0 {
		t.Errorf("%d accounts exist, want 0", len(users))
	}
	if got := fixture.post(t, "/api/v1/setup/admin", `{"username":"avs","password":"alllowercase"}`); got.Code != http.StatusCreated {
		t.Errorf("a plain long password: status %d, want 201", got.Code)
	}
}

func TestCreateFirstAdministrator_RejectsWeakInput(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{"no username", `{"username":"  ","password":"correct horse battery"}`},
		{"no password", `{"username":"avs","password":""}`},
		{"not json", `not json at all`},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fixture := newSetupFixture(t, nil)

			if got := fixture.post(t, "/api/v1/setup/admin", test.body).Code; got != http.StatusBadRequest {
				t.Errorf("status = %d, want 400", got)
			}
			// A rejected attempt must not consume the one claim available.
			if users := fixture.cache.Snapshot().Users(); len(users) != 0 {
				t.Errorf("%d accounts created by a rejected request", len(users))
			}
		})
	}
}

// Unauthenticated, so it must give away nothing but the outstanding steps.
func TestGetSetupStatus_IsUnauthenticatedAndMinimal(t *testing.T) {
	fixture := newSetupFixture(t, nil)

	recorder := httptest.NewRecorder()
	fixture.server.Handler().ServeHTTP(recorder,
		httptest.NewRequest(http.MethodGet, "/api/v1/setup", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}

	var body map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("body: %v", err)
	}
	if body["needs_administrator"] != true {
		t.Errorf("needs_administrator = %v, want true on a fresh install", body["needs_administrator"])
	}
	for _, leaked := range []string{"version", "commit", "users", "path", "paths"} {
		if _, present := body[leaked]; present {
			t.Errorf("the unauthenticated status leaks %q", leaked)
		}
	}
}

// Makes a path unusable or unwritable without arranging either on disk.
type stubRoots struct {
	invalid     error
	notWritable error
	freeBytes   int64
	usageErr    error
}

func (r stubRoots) Validate(string) error { return r.invalid }
func (r stubRoots) Writable(string) error { return r.notWritable }
func (r stubRoots) Usage(string) (int64, int64, error) {
	return r.freeBytes * 2, r.freeBytes, r.usageErr
}

// A path that does not exist is a typo, and is refused.
func TestAddRootFolder_RefusesAnUnusablePath(t *testing.T) {
	fixture := newSetupFixture(t, stubRoots{invalid: errUnusable})

	created := fixture.post(t, "/api/v1/setup/admin",
		`{"username":"avs","password":"correct horse battery"}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("claim: %d", created.Code)
	}
	cookie := created.Result().Cookies()

	request := httptest.NewRequest(http.MethodPost, "/api/v1/rootfolders",
		strings.NewReader(`{"path":"/media/music"}`))
	request.Header.Set("Content-Type", "application/json")
	for _, c := range cookie {
		request.AddCookie(c)
	}
	recorder := httptest.NewRecorder()
	fixture.server.Handler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (%s)", recorder.Code, recorder.Body)
	}
	if folders := fixture.cache.Snapshot().RootFolders(); len(folders) != 0 {
		t.Errorf("an unusable root was stored anyway: %+v", folders)
	}
}

var errUnusable = errors.New("\"/media/music\" does not exist inside the container")

// Owned by somebody else is the operator's call, so it is flagged and accepted.
func TestAddRootFolder_AcceptsAndFlagsAnUnwritablePath(t *testing.T) {
	fixture := newSetupFixture(t, stubRoots{notWritable: errUnwritable})

	created := fixture.post(t, "/api/v1/setup/admin",
		`{"username":"avs","password":"correct horse battery"}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("claim: %d", created.Code)
	}

	request := httptest.NewRequest(http.MethodPost, "/api/v1/rootfolders",
		strings.NewReader(`{"path":"/media/music"}`))
	request.Header.Set("Content-Type", "application/json")
	for _, cookie := range created.Result().Cookies() {
		request.AddCookie(cookie)
	}
	recorder := httptest.NewRecorder()
	fixture.server.Handler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 -- ownership is the operator's to decide (%s)",
			recorder.Code, recorder.Body)
	}

	var body struct {
		Path     string `json:"path"`
		Writable *bool  `json:"writable"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("body: %v", err)
	}
	if body.Writable == nil || *body.Writable {
		t.Error("the root was stored without being flagged as unwritable")
	}

	// Stored, so the interface can show it.
	if folders := fixture.cache.Snapshot().RootFolders(); len(folders) != 1 {
		t.Errorf("%d root folders stored, want 1", len(folders))
	}
}

var errUnwritable = errors.New(`"/media/music" is owned by uid=0 gid=0`)

// addedRootFolder claims the install and adds one root, returning its id and
// the admin's session cookies for the PATCH tests below.
func addedRootFolder(t *testing.T, fixture setupFixture) (id int64, cookies []*http.Cookie) {
	t.Helper()
	claim := fixture.post(t, "/api/v1/setup/admin", `{"username":"avs","password":"correct horse battery"}`)
	if claim.Code != http.StatusCreated {
		t.Fatalf("claim: %d", claim.Code)
	}
	cookies = claim.Result().Cookies()

	created := fixture.authed(t, http.MethodPost, "/api/v1/rootfolders", `{"path":"/media/music"}`, cookies)
	if created.Code != http.StatusCreated {
		t.Fatalf("add root folder: %d (%s)", created.Code, created.Body)
	}
	var body struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &body); err != nil {
		t.Fatalf("body: %v", err)
	}
	return body.ID, cookies
}

func TestUpdateRootFolderPolicy_UpdatesReadOnlyAllowRenameAndReserve(t *testing.T) {
	fixture := newSetupFixture(t, stubRoots{})
	id, cookies := addedRootFolder(t, fixture)

	recorder := fixture.authed(t, http.MethodPatch, "/api/v1/rootfolders/"+itoa(id),
		`{"read_only":true,"allow_rename":true,"min_free_bytes":50000000000}`, cookies)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", recorder.Code, recorder.Body)
	}

	updated, found := fixture.cache.Snapshot().RootFolder(id)
	if !found {
		t.Fatal("root folder not found after update")
	}
	if !updated.ReadOnly || !updated.AllowRename || updated.MinFreeBytes != 50_000_000_000 {
		t.Errorf("root = %+v, want ReadOnly/AllowRename true and MinFreeBytes 50_000_000_000", updated)
	}
}

func TestUpdateRootFolderPolicy_RequiresAdministrator(t *testing.T) {
	fixture := newSetupFixture(t, stubRoots{})
	id, _ := addedRootFolder(t, fixture)

	recorder := fixture.authed(t, http.MethodPatch, "/api/v1/rootfolders/"+itoa(id),
		`{"read_only":true,"allow_rename":false,"min_free_bytes":0}`, nil)
	if recorder.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401 for an unauthenticated policy change", recorder.Code)
	}
}

func TestUpdateRootFolderPolicy_RefusesAnUnknownRoot(t *testing.T) {
	fixture := newSetupFixture(t, stubRoots{})
	_, cookies := addedRootFolder(t, fixture)

	recorder := fixture.authed(t, http.MethodPatch, "/api/v1/rootfolders/999",
		`{"read_only":true,"allow_rename":false,"min_free_bytes":0}`, cookies)
	if recorder.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404 for an unknown root folder", recorder.Code)
	}
}

func TestSetRootFolderOnline_TogglesAndRequiresAdministrator(t *testing.T) {
	fixture := newSetupFixture(t, stubRoots{})
	id, cookies := addedRootFolder(t, fixture)

	unauthenticated := fixture.authed(t, http.MethodPatch, "/api/v1/rootfolders/"+itoa(id)+"/online",
		`{"online":false}`, nil)
	if unauthenticated.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401 for an unauthenticated declare", unauthenticated.Code)
	}

	recorder := fixture.authed(t, http.MethodPatch, "/api/v1/rootfolders/"+itoa(id)+"/online",
		`{"online":false}`, cookies)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", recorder.Code, recorder.Body)
	}
	offline, _ := fixture.cache.Snapshot().RootFolder(id)
	if offline.Online {
		t.Error("Online = true after declaring the root offline")
	}

	recorder = fixture.authed(t, http.MethodPatch, "/api/v1/rootfolders/"+itoa(id)+"/online",
		`{"online":true}`, cookies)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", recorder.Code, recorder.Body)
	}
	online, _ := fixture.cache.Snapshot().RootFolder(id)
	if !online.Online {
		t.Error("Online = false after declaring the root online again")
	}
}

func TestSetRootFolderOnline_RefusesAnUnknownRoot(t *testing.T) {
	fixture := newSetupFixture(t, stubRoots{})
	_, cookies := addedRootFolder(t, fixture)

	recorder := fixture.authed(t, http.MethodPatch, "/api/v1/rootfolders/999/online", `{"online":false}`, cookies)
	if recorder.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404 for an unknown root folder", recorder.Code)
	}
}

// A root folder attached to no category can simply be removed -- found live:
// there was no way to undo adding one, root-folder remove (Release checklist).
func TestDeleteRootFolder_RemovesIt(t *testing.T) {
	fixture := newSetupFixture(t, stubRoots{})
	id, cookies := addedRootFolder(t, fixture)

	recorder := fixture.authed(t, http.MethodDelete, "/api/v1/rootfolders/"+itoa(id), "", cookies)
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if _, found := fixture.cache.Snapshot().RootFolder(id); found {
		t.Error("root folder still present in settings.db after delete")
	}
}

func TestDeleteRootFolder_RequiresAdministrator(t *testing.T) {
	fixture := newSetupFixture(t, stubRoots{})
	id, _ := addedRootFolder(t, fixture)

	recorder := fixture.authed(t, http.MethodDelete, "/api/v1/rootfolders/"+itoa(id), "", nil)
	if recorder.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401 for an unauthenticated delete", recorder.Code)
	}
}

func TestDeleteRootFolder_MissingRootAnswers404(t *testing.T) {
	fixture := newSetupFixture(t, stubRoots{})
	_, cookies := addedRootFolder(t, fixture)

	recorder := fixture.authed(t, http.MethodDelete, "/api/v1/rootfolders/999", "", cookies)
	if recorder.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404 for an unknown root folder", recorder.Code)
	}
}

// A root folder a category still attaches must be refused, the same as
// deleting an in-use quality profile or category (settings.ErrInUse).
func TestDeleteRootFolder_RefusedWhileACategoryAttachesIt(t *testing.T) {
	fixture := newSetupFixture(t, stubRoots{})
	id, cookies := addedRootFolder(t, fixture)

	category, err := fixture.cache.CreateCategory(t.Context(), "music", "Music", 1)
	if err != nil {
		t.Fatalf("CreateCategory: %v", err)
	}
	if err := fixture.cache.AttachRootFolder(t.Context(), settings.CategoryRoot{
		CategoryID: category.ID, RootFolderID: id, AcceptsNew: true,
	}); err != nil {
		t.Fatalf("AttachRootFolder: %v", err)
	}

	recorder := fixture.authed(t, http.MethodDelete, "/api/v1/rootfolders/"+itoa(id), "", cookies)
	if recorder.Code != http.StatusConflict {
		t.Errorf("status = %d, want 409 while a category is still attached, body = %s",
			recorder.Code, recorder.Body)
	}
	if _, found := fixture.cache.Snapshot().RootFolder(id); !found {
		t.Error("root folder removed despite the refusal")
	}
}

// Placement refuses a root whose free space is unknown, so adding one records it at once
// rather than leaving an import to fail until the six-hourly sweep runs.
func TestAddRootFolder_RecordsCapacityImmediately(t *testing.T) {
	fixture := newSetupFixture(t, stubRoots{freeBytes: 900 << 30})
	claim := fixture.post(t, "/api/v1/setup/admin", `{"username":"avs","password":"correct horse battery"}`)
	if claim.Code != http.StatusCreated {
		t.Fatalf("claim: %d", claim.Code)
	}

	created := fixture.authed(t, http.MethodPost, "/api/v1/rootfolders", `{"path":"/library"}`, claim.Result().Cookies())
	if created.Code != http.StatusCreated {
		t.Fatalf("add root folder: %d (%s)", created.Code, created.Body)
	}
	var body struct {
		FreeBytes    *int64 `json:"free_bytes"`
		TotalBytes   *int64 `json:"total_bytes"`
		FilesystemID string `json:"filesystem_id"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &body); err != nil {
		t.Fatalf("body: %v", err)
	}
	if body.FreeBytes == nil || *body.FreeBytes != 900<<30 || body.TotalBytes == nil {
		t.Errorf("free/total = %v/%v, want the capacity probed at creation", body.FreeBytes, body.TotalBytes)
	}
	if body.FilesystemID != "mem" {
		t.Errorf("filesystem_id = %q, want the folder's filesystem recorded at creation", body.FilesystemID)
	}
}

func TestAddRootFolder_StartsReadOnlyWhenAsked(t *testing.T) {
	fixture := newSetupFixture(t, stubRoots{freeBytes: 900 << 30})
	claim := fixture.post(t, "/api/v1/setup/admin", `{"username":"admin","password":"correct horse battery"}`)
	for body, want := range map[string]bool{`{"path":"/adopted","read_only":true}`: true, `{"path":"/plain"}`: false} {
		created := fixture.authed(t, http.MethodPost, "/api/v1/rootfolders", body, claim.Result().Cookies())
		var root struct {
			ReadOnly bool `json:"read_only"`
		}
		if err := json.Unmarshal(created.Body.Bytes(), &root); err != nil || created.Code != http.StatusCreated {
			t.Fatalf("add root folder: %d (%s): %v", created.Code, created.Body, err)
		}
		if root.ReadOnly != want {
			t.Errorf("%s: read_only = %v, want %v", body, root.ReadOnly, want)
		}
	}
}

// The same defect one path over: a root folder created by importing a whole
// configuration document had no free space recorded either, so a restored
// install could place nothing at all until the six-hourly sweep ran.
func TestImportSettings_RecordsCapacityForTheRootsItCreates(t *testing.T) {
	fixture := newSetupFixture(t, stubRoots{freeBytes: 900 << 30})
	claim := fixture.post(t, "/api/v1/setup/admin", `{"username":"avs","password":"correct horse battery"}`)
	if claim.Code != http.StatusCreated {
		t.Fatalf("claim: %d", claim.Code)
	}
	cookies := claim.Result().Cookies()

	document := "version: 1\nroot_folders:\n  - path: /library\n    accepts_new: true\n"
	imported := fixture.authed(t, http.MethodPost, "/api/v1/settings/import", document, cookies)
	if imported.Code != http.StatusOK {
		t.Fatalf("import: %d (%s)", imported.Code, imported.Body)
	}

	listed := fixture.authed(t, http.MethodGet, "/api/v1/rootfolders", "", cookies)
	if listed.Code != http.StatusOK {
		t.Fatalf("list: %d (%s)", listed.Code, listed.Body)
	}
	var roots []struct {
		Path       string `json:"path"`
		FreeBytes  *int64 `json:"free_bytes"`
		TotalBytes *int64 `json:"total_bytes"`
	}
	if err := json.Unmarshal(listed.Body.Bytes(), &roots); err != nil {
		t.Fatalf("body: %v", err)
	}
	if len(roots) != 1 {
		t.Fatalf("got %d roots, want 1: %s", len(roots), listed.Body)
	}
	if roots[0].FreeBytes == nil || *roots[0].FreeBytes != 900<<30 || roots[0].TotalBytes == nil {
		t.Errorf("free/total = %v/%v, want the capacity probed during the import",
			roots[0].FreeBytes, roots[0].TotalBytes)
	}
}

// The 2026-09-19 finding: root_folders nested under a category imported with 204 and attached
// nothing. Warn, never refuse (answered 2026-09-24): the rest applies, the key is named.
func TestImportSettings_WarnsAboutKeysItDoesNotKnow(t *testing.T) {
	fixture := newSetupFixture(t, stubRoots{freeBytes: 900 << 30})
	claim := fixture.post(t, "/api/v1/setup/admin", `{"username":"avs","password":"correct horse battery"}`)
	if claim.Code != http.StatusCreated {
		t.Fatalf("claim: %d", claim.Code)
	}
	cookies := claim.Result().Cookies()

	document := "version: 1\nroot_folders:\n  - path: /library\n" +
		"categories:\n  - media_type: music\n    name: Music\n    priority_rank: 1\n" +
		"    root_folders:\n      - path: /library\n"
	imported := fixture.authed(t, http.MethodPost, "/api/v1/settings/import", document, cookies)
	if imported.Code != http.StatusOK {
		t.Fatalf("import: %d (%s)", imported.Code, imported.Body)
	}
	var result struct {
		Warnings []struct {
			Path string `json:"path"`
		} `json:"warnings"`
	}
	if err := json.Unmarshal(imported.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Warnings) != 1 || result.Warnings[0].Path != "categories[0].root_folders" {
		t.Errorf("warnings = %+v, want the nested root_folders named", result.Warnings)
	}
	if len(fixture.cache.Snapshot().Categories()) != 1 {
		t.Error("the known part of the document was not applied")
	}
}

// Through the real handler: a one-key settings block changes that key and nothing else.
func TestImportSettings_AOneKeySettingsBlockKeepsSignIn(t *testing.T) {
	fixture := newSetupFixture(t, stubRoots{freeBytes: 900 << 30})
	claim := fixture.post(t, "/api/v1/setup/admin", `{"username":"avs","password":"correct horse battery"}`)
	if claim.Code != http.StatusCreated {
		t.Fatalf("claim: %d", claim.Code)
	}
	document := "version: 1\nsettings:\n  import_auto_commit_confidence: 0.85\n"
	imported := fixture.authed(t, http.MethodPost, "/api/v1/settings/import", document, claim.Result().Cookies())
	if imported.Code != http.StatusOK {
		t.Fatalf("import: %d (%s)", imported.Code, imported.Body)
	}
	snapshot := fixture.cache.Snapshot()
	if !snapshot.AuthRequired() || snapshot.ImportAutoCommitConfidence() != 0.85 {
		t.Errorf("auth %v confidence %v, want sign-in kept and 0.85", snapshot.AuthRequired(), snapshot.ImportAutoCommitConfidence())
	}
}

// Two claims racing for a fresh install: exactly one becomes the administrator.
func TestCreateFirstAdministrator_ConcurrentClaimsCreateOneAccount(t *testing.T) {
	fixture := newSetupFixture(t, nil)

	const claims = 8
	codes := make(chan int, claims)
	for index := range claims {
		go func() {
			request := httptest.NewRequest(http.MethodPost, "/api/v1/setup/admin",
				strings.NewReader(`{"username":"claimant`+string(rune('a'+index))+`","password":"correct horse battery"}`))
			request.Header.Set("Content-Type", "application/json")
			recorder := httptest.NewRecorder()
			fixture.server.Handler().ServeHTTP(recorder, request)
			codes <- recorder.Code
		}()
	}
	created := 0
	for range claims {
		switch code := <-codes; code {
		case http.StatusCreated:
			created++
		case http.StatusConflict:
		default:
			t.Errorf("a claim answered %d, want 201 or 409", code)
		}
	}
	if created != 1 {
		t.Errorf("%d claims succeeded, want 1", created)
	}
	if users := fixture.cache.Snapshot().Users(); len(users) != 1 {
		t.Errorf("%d accounts exist, want 1", len(users))
	}
}

// A browser on another site cannot act on the instance, even one that asks for no credential.
func TestCrossOriginWritesAreRefused(t *testing.T) {
	fixture := newSetupFixture(t, nil)

	request := httptest.NewRequest(http.MethodPost, "/api/v1/setup/admin",
		strings.NewReader(`{"username":"attacker","password":"correct horse battery"}`))
	request.Header.Set("Content-Type", "text/plain")
	request.Header.Set("Sec-Fetch-Site", "cross-site")
	request.Header.Set("Origin", "https://evil.example")
	recorder := httptest.NewRecorder()
	fixture.server.Handler().ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden {
		t.Errorf("cross-site claim: status = %d, want 403", recorder.Code)
	}
	if users := fixture.cache.Snapshot().Users(); len(users) != 0 {
		t.Errorf("%d accounts exist after a cross-site claim, want 0", len(users))
	}

	request = httptest.NewRequest(http.MethodPost, "/api/v1/setup/admin",
		strings.NewReader(`{"username":"avs","password":"correct horse battery"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Sec-Fetch-Site", "same-origin")
	recorder = httptest.NewRecorder()
	fixture.server.Handler().ServeHTTP(recorder, request)
	if recorder.Code != http.StatusCreated {
		t.Errorf("same-origin claim: status = %d, want 201 (%s)", recorder.Code, recorder.Body)
	}
	if got := recorder.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}
}

func (f setupFixture) postFrom(t *testing.T, remote, body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/setup/admin", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.RemoteAddr = remote
	recorder := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(recorder, request)
	return recorder
}

// SETUP-1: a claim from a public address needs the code printed in the log; one from the machine or the LAN does not.
func TestCreateFirstAdministrator_APublicAddressNeedsTheSetupCodeOnce(t *testing.T) {
	fixture := newSetupFixtureWithCode(t, nil, "abcd-efgh-jkmn")
	const credentials = `"username":"avs","password":"correct horse battery"`

	for _, remote := range []string{"8.8.8.8:5000", "[2606:4700::1]:5000"} {
		without := fixture.postFrom(t, remote, `{`+credentials+`}`)
		wrong := fixture.postFrom(t, remote, `{`+credentials+`,"setup_code":"nope"}`)
		for _, got := range []*httptest.ResponseRecorder{without, wrong} {
			if got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), `"type":"setup-code-required"`) {
				t.Fatalf("%s: status %d (%s), want 403 setup-code-required", remote, got.Code, got.Body)
			}
		}
	}
	if users := fixture.cache.Snapshot().Users(); len(users) != 0 {
		t.Fatalf("%d accounts exist after refused claims", len(users))
	}
	right := fixture.postFrom(t, "8.8.8.8:5000", `{`+credentials+`,"setup_code":"abcd-efgh-jkmn"}`)
	if right.Code != http.StatusCreated {
		t.Fatalf("with the code: status %d (%s), want 201", right.Code, right.Body)
	}
	if again := fixture.postFrom(t, "8.8.8.8:5000", `{`+credentials+`,"setup_code":"abcd-efgh-jkmn"}`); again.Code != http.StatusConflict {
		t.Errorf("a second claim: status %d, want 409", again.Code)
	}
}

func TestCreateFirstAdministrator_ALocalOrPrivateAddressNeedsNoCode(t *testing.T) {
	for _, remote := range []string{"127.0.0.1:5000", "192.168.1.20:5000", "10.0.0.3:5000", "[::1]:5000", "[fd00::5]:5000"} {
		fixture := newSetupFixtureWithCode(t, nil, "abcd-efgh-jkmn")
		got := fixture.postFrom(t, remote, `{"username":"avs","password":"correct horse battery"}`)
		if got.Code != http.StatusCreated {
			t.Errorf("%s: status %d (%s), want 201 without a code", remote, got.Code, got.Body)
		}
	}
}
