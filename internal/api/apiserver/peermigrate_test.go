package apiserver_test

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/api/auth"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/internal/platform/secrets"
	"github.com/makearr/Solarr/internal/service/federation"
)

const indexerKey, clientSecret = "indexer-key-0123", "client-secret-0123"

func keyFor(t *testing.T, on instance, userID int64, purpose settings.KeyPurpose) secrets.Secret {
	t.Helper()
	key, hash, err := auth.GenerateAPIKey()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := on.cache.CreateAPIKey(t.Context(), clock.NewSystem(), settings.NewAPIKey{
		UserID: userID, Name: fmt.Sprintf("%s %d", purpose, userID), Hash: hash, Key: key, Purpose: purpose,
	}); err != nil {
		t.Fatal(err)
	}
	return key
}

// connect sets up an indexer, a download client and a provider key.
func connect(t *testing.T, on instance) {
	t.Helper()
	if _, err := on.cache.CreateIndexer(t.Context(), settings.IndexerRequest{
		Name: "Indexer A", Impl: "newznab", BaseURL: "https://indexer.example", Enabled: true, QueriesPerHour: 40,
	}, indexerKey, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := on.cache.CreateDownloader(t.Context(), settings.DownloaderRequest{
		Name: "Client A", Impl: "sabnzbd", BaseURL: "http://client.example", Protocol: "usenet", Enabled: true,
	}, clientSecret, 1); err != nil {
		t.Fatal(err)
	}
	if err := on.cache.SetProviderKey(t.Context(), clock.NewSystem(), settings.ProviderKeyProviders()[0], "provider-key"); err != nil {
		t.Fatal(err)
	}
}

// Accounts and connections leave only to a full key of an administrator, encrypted on the way or confirmed (G17).
func TestExportSecretsGuard(t *testing.T) {
	there := newInstance(t, "there")
	connect(t, there)
	full := keyFor(t, there, there.admin.ID, settings.KeyFull)
	ask := func(path string, change func(*http.Request)) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodGet, "/api/v1/federation/export"+path, nil)
		change(request)
		recorded := httptest.NewRecorder()
		there.handler.ServeHTTP(recorded, request)
		return recorded
	}
	with := func(key secrets.Secret) func(*http.Request) {
		return func(request *http.Request) { request.Header.Set("X-Api-Key", key.Reveal()) }
	}
	session := there.login(t, "avs", testPassword).Result().Cookies()
	for name, refused := range map[string]*httptest.ResponseRecorder{
		"a federation key":       ask("?secrets=1&confirm_plain=1", with(there.key)),
		"a key of no admin":      ask("?secrets=1&confirm_plain=1", with(keyFor(t, there, there.housemate.ID, settings.KeyFull))),
		"a signed-in browser":    ask("?secrets=1&confirm_plain=1", func(request *http.Request) { request.AddCookie(session[0]) }),
		"plain and unconfirmed":  ask("?secrets=1", with(full)),
		"no credential":          ask("?secrets=1&confirm_plain=1", func(*http.Request) {}),
		"a forwarded proto lies": ask("?secrets=1", func(request *http.Request) { with(full)(request); request.Header.Set("X-Forwarded-Proto", "https") }),
	} {
		if refused.Code < http.StatusBadRequest || strings.Contains(refused.Body.String(), indexerKey) || strings.Contains(refused.Body.String(), clientSecret) {
			t.Errorf("%s: %d %s", name, refused.Code, refused.Body)
		}
	}
	for name, given := range map[string]*httptest.ResponseRecorder{
		"confirmed": ask("?secrets=1&confirm_plain=1", with(full)),
		"over TLS":  ask("?secrets=1", func(request *http.Request) { with(full)(request); request.TLS = &tls.ConnectionState{} }),
	} {
		if given.Code != http.StatusOK || !strings.Contains(given.Body.String(), indexerKey) || !strings.Contains(given.Body.String(), clientSecret) {
			t.Errorf("%s: %d %s", name, given.Code, given.Body)
		}
	}
	// With authentication off everyone is the administrator, and a key is still held to its purpose.
	if err := there.cache.SetAuthRequired(t.Context(), clock.NewSystem(), false); err != nil {
		t.Fatal(err)
	}
	for name, refused := range map[string]*httptest.ResponseRecorder{
		"open access, a federation key": ask("?secrets=1&confirm_plain=1", with(there.key)),
		"open access, no key":           ask("?secrets=1&confirm_plain=1", func(*http.Request) {}),
	} {
		if refused.Code != http.StatusForbidden {
			t.Errorf("%s: %d %s", name, refused.Code, refused.Body)
		}
	}
}

// A migration creates what is not there: libraries with their choices, accounts without a password, connections
// switched off with their keys, and starts the account of the libraries being taken over.
func TestMigratePeer(t *testing.T) {
	catalog := func(paired *federation.Config, _ *apiserver.Config) { paired.Catalog = fakeCatalog{} }
	// The keys the dialled clients were given, to see where an administrator's key goes.
	var dialled []secrets.Secret
	recording := func(paired *federation.Config, _ *apiserver.Config) {
		dial := paired.Dial
		paired.Dial = func(dialing federation.Dialing) (federation.Remote, error) {
			dialled = append(dialled, dialing.Key)
			return dial(dialing)
		}
	}
	here, there := newInstance(t, "here", catalog, recording), newInstance(t, "there", catalog)
	connect(t, there)
	films, err := there.cache.CreateCategory(t.Context(), "movie", "Films", 20)
	if err != nil {
		t.Fatal(err)
	}
	naming := settings.NamingProfile{ReplaceIllegalCharacters: true, ColonReplacement: "delete"}
	for _, id := range []int64{films.ID, there.music.ID} {
		if err := there.cache.SetCategoryNaming(t.Context(), id, naming); err != nil {
			t.Fatal(err)
		}
	}
	theirUser, err := there.cache.CreateUser(t.Context(), clock.NewSystem(), "visitor", "a-hash", settings.RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	if err := there.cache.SetCategoryAccess(t.Context(), theirUser.ID, films.ID, settings.PermissionRequest); err != nil {
		t.Fatal(err)
	}
	if _, err := here.service.Add(t.Context(), there.url, there.key, here.url, here.admin.ID); err != nil {
		t.Fatal(err)
	}
	if err := there.service.Approve(t.Context(), there.peer(t).ID); err != nil {
		t.Fatal(err)
	}
	here.service.Presence(t.Context())
	cookies := here.login(t, "avs", testPassword).Result().Cookies()
	path := fmt.Sprintf("/api/v1/peers/%d/migrate", here.peer(t).ID)
	do := func(request *http.Request) *httptest.ResponseRecorder {
		recorded := httptest.NewRecorder()
		here.handler.ServeHTTP(recorded, request)
		return recorded
	}
	migrate := func(rest string) *httptest.ResponseRecorder {
		body := fmt.Sprintf(`{"settings":true,"libraries":[{"library_id":%d,"category_id":%d},{"library_id":%d,"category_id":0}]%s}`,
			there.music.ID, here.music.ID, films.ID, rest)
		return do(authedPost(t, cookies, path, body))
	}
	full := keyFor(t, there, there.admin.ID, settings.KeyFull)
	if refused := migrate(`,"connections":true,"api_key":"` + full.Reveal() + `"`); refused.Code != http.StatusBadRequest || slices.Contains(dialled, full) {
		t.Errorf("unconfirmed: %d, key dialled %v", refused.Code, slices.Contains(dialled, full))
	}
	for name, rest := range map[string]string{
		"no key":     `,"users":true`,
		"a peer key": `,"users":true,"confirm_plain":true,"api_key":"` + there.key.Reveal() + `"`,
	} {
		if refused := migrate(rest); refused.Code < http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, refused.Code, refused.Body)
		}
	}
	if len(here.cache.Snapshot().Categories()) != 2 || len(here.cache.Snapshot().PeerLibraries()) != 0 {
		t.Fatalf("a refused migration made something: %+v", here.cache.Snapshot().Categories())
	}

	answer := migrate(`,"users":true,"connections":true,"confirm_plain":true,"api_key":"` + full.Reveal() + `"`)
	var started struct {
		Users, Indexers int
		DownloadClients int `json:"download_clients"`
		ProviderKeys    int `json:"provider_keys"`
	}
	if err := json.Unmarshal(answer.Body.Bytes(), &started); err != nil || answer.Code != http.StatusAccepted {
		t.Fatalf("%d %s", answer.Code, answer.Body)
	}
	if started.Users != 1 || started.Indexers != 1 || started.DownloadClients != 1 || started.ProviderKeys != 1 {
		t.Errorf("made %+v: %s", started, answer.Body)
	}
	snapshot := here.cache.Snapshot()
	at := slices.IndexFunc(snapshot.Categories(), func(category settings.Category) bool { return category.Name == "Films" })
	if at < 0 || len(snapshot.PeerLibraries()) != 2 {
		t.Fatalf("libraries %+v, links %+v", snapshot.Categories(), snapshot.PeerLibraries())
	}
	mine := snapshot.Categories()[at]
	for _, entry := range here.cache.Export().Categories {
		if entry.Name != "Adult" && (entry.Naming == nil || entry.Naming.ColonReplacement != "delete") {
			t.Errorf("naming of %s = %+v", entry.Name, entry.Naming)
		}
	}
	users := snapshot.Users()
	visitor := users[slices.IndexFunc(users, func(user settings.User) bool { return user.Username == "visitor" })]
	if visitor.HasPassword || visitor.Role != settings.RoleUser || snapshot.Permission(visitor.ID, mine.ID) != settings.PermissionRequest ||
		snapshot.Permission(visitor.ID, here.music.ID) != settings.PermissionNone {
		t.Errorf("visitor = %+v, films %s, music %s", visitor, snapshot.Permission(visitor.ID, mine.ID), snapshot.Permission(visitor.ID, here.music.ID))
	}
	indexers, err := here.cache.Indexers(t.Context())
	if err != nil || len(indexers) != 1 || indexers[0].Enabled || indexers[0].QueriesPerHour() != 40 {
		t.Fatalf("indexers %+v, %v", indexers, err)
	}
	if key, err := here.cache.DecryptedIndexerAPIKey(t.Context(), indexers[0].ID); err != nil || key != indexerKey {
		t.Errorf("indexer key %v, %v", key.Reveal(), err)
	}
	downloaders, err := here.cache.Downloaders(t.Context())
	if err != nil || len(downloaders) != 1 || downloaders[0].Enabled {
		t.Fatalf("download clients %+v, %v", downloaders, err)
	}
	if credential, err := here.cache.DecryptedDownloaderCredentials(t.Context(), downloaders[0].ID); err != nil || credential != clientSecret {
		t.Errorf("credential %v, %v", credential.Reveal(), err)
	}

	state := do(authedRequest(t, cookies, http.MethodGet, path))
	var progress struct {
		Libraries []struct {
			Name, State string
			Files       int64
		}
	}
	if err := json.Unmarshal(state.Body.Bytes(), &progress); err != nil || state.Code != http.StatusOK {
		t.Fatalf("%d %s", state.Code, state.Body)
	}
	if len(progress.Libraries) != 2 || progress.Libraries[0].State != string(instancelink.MigrationWaiting) || progress.Libraries[1].Name != "Films" || progress.Libraries[1].Files != 4 {
		t.Errorf("progress %+v", progress.Libraries)
	}
	// A second run takes nothing twice.
	again := do(authedPost(t, cookies, path, fmt.Sprintf(`{"settings":false,"users":true,"connections":true,"confirm_plain":true,"api_key":%q,"libraries":[{"library_id":%d,"category_id":%d}]}`,
		full.Reveal(), films.ID, mine.ID)))
	var second struct {
		Users, Indexers int
		DownloadClients int `json:"download_clients"`
		ProviderKeys    int `json:"provider_keys"`
	}
	if err := json.Unmarshal(again.Body.Bytes(), &second); err != nil || again.Code != http.StatusAccepted || !reflect.ValueOf(second).IsZero() {
		t.Errorf("again: %d %s", again.Code, again.Body)
	}
}

func authedRequest(t *testing.T, cookies []*http.Cookie, method, target string) *http.Request {
	t.Helper()
	request := httptest.NewRequest(method, target, nil)
	for _, cookie := range cookies {
		request.AddCookie(cookie)
	}
	return request
}

// The passed-over titles of a linked library are listed, and one removed here can be asked for again; a library that is
// not linked has neither.
func TestPeerSkipped(t *testing.T) {
	catalog := func(paired *federation.Config, _ *apiserver.Config) { paired.Catalog = fakeCatalog{} }
	here, there := newInstance(t, "here", catalog), newInstance(t, "there", catalog)
	if _, err := here.service.Add(t.Context(), there.url, there.key, here.url, here.admin.ID); err != nil {
		t.Fatal(err)
	}
	peerID := here.peer(t).ID
	if err := here.cache.SetPeerLibrary(t.Context(), settings.PeerLibrary{
		PeerID: peerID, CategoryID: here.music.ID, PeerCategoryID: 1, Direction: settings.PeerDirectionPull, Files: settings.PeerFilesNone,
		Acquire: settings.PeerAcquireEither,
	}); err != nil {
		t.Fatal(err)
	}
	cookies := here.login(t, "avs", testPassword).Result().Cookies()
	path := fmt.Sprintf("/api/v1/peers/%d/skipped", peerID)
	do := func(request *http.Request) *httptest.ResponseRecorder {
		recorded := httptest.NewRecorder()
		here.handler.ServeHTTP(recorded, request)
		return recorded
	}
	listed := do(authedRequest(t, cookies, http.MethodGet, fmt.Sprintf("%s?category_id=%d&after_title=x+&after_id=6", path, here.music.ID)))
	var page struct {
		Titles []struct {
			ID     int64 `json:"peer_work_id"`
			Title  string
			Reason string
		}
		Declined     int
		FilesPending int `json:"files_pending"`
	}
	if err := json.Unmarshal(listed.Body.Bytes(), &page); err != nil || listed.Code != http.StatusOK {
		t.Fatalf("%d %s", listed.Code, listed.Body)
	}
	if len(page.Titles) != 1 || page.Titles[0].ID != 7 || page.Titles[0].Title != "x a title" || page.Titles[0].Reason != "declined" || page.Declined != 1 || page.FilesPending != 2 {
		t.Errorf("page %+v", page)
	}
	if got := do(authedRequest(t, cookies, http.MethodGet, fmt.Sprintf("%s?category_id=%d", path, here.adult.ID))); got.Code != http.StatusNotFound {
		t.Errorf("an unlinked library = %d", got.Code)
	}
	for body, status := range map[string]int{
		fmt.Sprintf(`{"category_id":%d,"peer_work_id":7}`, here.music.ID): http.StatusAccepted,
		fmt.Sprintf(`{"category_id":%d,"peer_work_id":8}`, here.music.ID): http.StatusNotFound,
		fmt.Sprintf(`{"category_id":%d,"peer_work_id":7}`, here.adult.ID): http.StatusNotFound,
	} {
		if got := do(authedPost(t, cookies, path, body)); got.Code != status {
			t.Errorf("%s = %d %s", body, got.Code, got.Body)
		}
	}
}
