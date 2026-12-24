package apiserver_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

type metadataSettingsBody struct {
	BrainzMashUserAgent string `json:"brainzmash_user_agent"`
}

func TestGetMetadataSettings_RequiresAuthentication(t *testing.T) {
	fixture := newWorksFixture(t)
	recorder := fixture.do(httptest.NewRequest(http.MethodGet, "/api/v1/metadata/settings", nil))
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", recorder.Code)
	}
}

func TestGetMetadataSettings_DefaultsToTheShippedAgent(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "listener", settings.RoleReadonly)
	cookies := fixture.signIn(t, "listener")

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/metadata/settings"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	var body metadataSettingsBody
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if want := (metadataSettingsBody{BrainzMashUserAgent: "Lidarr/2.9.6.4552"}); body != want {
		t.Errorf("body = %+v, want %+v", body, want)
	}
}

func TestUpdateMetadataSettings_RequiresAdministrator(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "listener", settings.RoleReadonly)
	cookies := fixture.signIn(t, "listener")

	recorder := fixture.do(authedPatch(t, cookies, "/api/v1/metadata/settings", `{"brainzmash_user_agent":"Lidarr/3.0.0"}`))
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", recorder.Code)
	}
}

func TestUpdateMetadataSettings_RoundTrips(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	recorder := fixture.do(authedPatch(t, cookies, "/api/v1/metadata/settings", `{"brainzmash_user_agent":"Lidarr/3.0.0"}`))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	var body metadataSettingsBody
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if want := (metadataSettingsBody{BrainzMashUserAgent: "Lidarr/3.0.0"}); body != want {
		t.Errorf("body = %+v, want %+v", body, want)
	}
}

func TestUpdateMetadataSettings_RefusesAHeaderInjection(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	recorder := fixture.do(authedPatch(t, cookies, "/api/v1/metadata/settings", `{"brainzmash_user_agent":"Lidarr/3.0\r\nX-Injected: 1"}`))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", recorder.Code)
	}
}

// The screen asking for a key needs to know whether one is set; the key itself
// must never come back (Invariant 61).
func TestSetAcoustIDAPIKey_StoresItSealedAndReportsOnlyThatItExists(t *testing.T) {
	fixture := newWorksFixture(t)
	cipher, err := secrets.New(testArrCipherKey())
	if err != nil {
		t.Fatalf("secrets.New: %v", err)
	}
	fixture.cache.EnableSecrets(cipher)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	before := fixture.do(authedGet(t, cookies, "/api/v1/metadata/settings"))
	if got := acoustIDConfigured(t, before); got {
		t.Error("acoustid_api_key.has_value = true before any key was set")
	}

	recorder := fixture.do(authedPut(t, cookies, "/api/v1/metadata/providers/acoustid/apikey",
		`{"api_key":"the-real-key"}`))
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}

	after := fixture.do(authedGet(t, cookies, "/api/v1/metadata/settings"))
	if got := acoustIDConfigured(t, after); !got {
		t.Error("acoustid_api_key.has_value = false after storing one")
	}
	if bytes.Contains(after.Body.Bytes(), []byte("the-real-key")) {
		t.Error("the response carries the raw key -- it must never be returned")
	}

	stored, err := fixture.cache.AcoustIDAPIKey()
	if err != nil {
		t.Fatalf("AcoustIDAPIKey: %v", err)
	}
	if string(stored) != "the-real-key" {
		t.Errorf("stored key = %q, want the one that was sent", string(stored))
	}
}

// An empty key clears it, which disables the rung rather than failing it (D12).
func TestSetAcoustIDAPIKey_AnEmptyKeyClearsIt(t *testing.T) {
	fixture := newWorksFixture(t)
	cipher, err := secrets.New(testArrCipherKey())
	if err != nil {
		t.Fatalf("secrets.New: %v", err)
	}
	fixture.cache.EnableSecrets(cipher)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	fixture.do(authedPut(t, cookies, "/api/v1/metadata/providers/acoustid/apikey", `{"api_key":"a-key"}`))
	recorder := fixture.do(authedPut(t, cookies, "/api/v1/metadata/providers/acoustid/apikey", `{"api_key":"  "}`))
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}

	after := fixture.do(authedGet(t, cookies, "/api/v1/metadata/settings"))
	if got := acoustIDConfigured(t, after); got {
		t.Error("acoustid_api_key.has_value = true after clearing it")
	}
}

func TestSetAcoustIDAPIKey_RequiresAdministrator(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "listener", settings.RoleReadonly)
	cookies := fixture.signIn(t, "listener")

	recorder := fixture.do(authedPut(t, cookies, "/api/v1/metadata/providers/acoustid/apikey", `{"api_key":"a-key"}`))
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", recorder.Code)
	}
}

// With no encryption key decoded the key cannot be sealed, and storing it in
// the clear is not an option (ADR-14).
func TestSetAcoustIDAPIKey_RefusesWithoutSecretsConfigured(t *testing.T) {
	fixture := newWorksFixture(t)
	// EnableSecrets deliberately not called.
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	recorder := fixture.do(authedPut(t, cookies, "/api/v1/metadata/providers/acoustid/apikey", `{"api_key":"a-key"}`))
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 with no cipher configured", recorder.Code)
	}
}

func acoustIDConfigured(t *testing.T, recorder *httptest.ResponseRecorder) bool {
	t.Helper()
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	var body struct {
		AcoustIDAPIKey struct {
			HasValue bool `json:"has_value"`
		} `json:"acoustid_api_key"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return body.AcoustIDAPIKey.HasValue
}

// fakeFingerprintRetrier records whether a key arriving asked for the files an
// absent one had skipped.
type fakeFingerprintRetrier struct {
	calls int
	err   error
}

func (f *fakeFingerprintRetrier) RetryFingerprintSkipped(context.Context) (int, error) {
	f.calls++
	return 0, f.err
}

// D12: a key arriving is what re-runs the files its absence made the
// fingerprint pass skip. It must fire exactly once, when there was no key
// before -- not on an unrelated re-save, and not when the key is being cleared.
func TestSetAcoustIDAPIKey_RetriesWhatAMissingKeySkipped(t *testing.T) {
	fixture := newWorksFixture(t)
	cipher, err := secrets.New(testArrCipherKey())
	if err != nil {
		t.Fatalf("secrets.New: %v", err)
	}
	fixture.cache.EnableSecrets(cipher)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	post := func(body string) {
		t.Helper()
		if recorder := fixture.do(authedPut(t, cookies,
			"/api/v1/metadata/providers/acoustid/apikey", body)); recorder.Code != http.StatusNoContent {
			t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
		}
	}

	post(`{"api_key":"the-first-key"}`)
	if fixture.fingerprintRetrier.calls != 1 {
		t.Fatalf("retried %d times after the first key, want 1", fixture.fingerprintRetrier.calls)
	}

	// Replacing a key changes nothing about what was skipped: the rung was
	// already running.
	post(`{"api_key":"a-replacement-key"}`)
	if fixture.fingerprintRetrier.calls != 1 {
		t.Errorf("retried %d times after replacing the key, want still 1", fixture.fingerprintRetrier.calls)
	}

	post(`{"api_key":""}`)
	if fixture.fingerprintRetrier.calls != 1 {
		t.Errorf("retried %d times after clearing the key, want still 1", fixture.fingerprintRetrier.calls)
	}
}

// The key is what the caller asked to store; a retry that cannot run is worth a
// log line, never a failed write.
func TestSetAcoustIDAPIKey_StoresTheKeyEvenIfTheRetryFails(t *testing.T) {
	fixture := newWorksFixture(t)
	cipher, err := secrets.New(testArrCipherKey())
	if err != nil {
		t.Fatalf("secrets.New: %v", err)
	}
	fixture.cache.EnableSecrets(cipher)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")
	fixture.fingerprintRetrier.err = errors.New("the queue is unreachable")

	recorder := fixture.do(authedPut(t, cookies, "/api/v1/metadata/providers/acoustid/apikey", `{"api_key":"a-key"}`))
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	stored, err := fixture.cache.AcoustIDAPIKey()
	if err != nil || string(stored) != "a-key" {
		t.Errorf("stored key = %q (err %v), want it stored despite the retry failing", string(stored), err)
	}
}

// A TV provider key is sealed like AcoustID's: the page learns that one exists, never what it is (Invariant 61).
func TestSetTMDBAndTVDBKeys_AreSealedAndReportedAsPresenceOnly(t *testing.T) {
	fixture := newWorksFixture(t)
	cipher, err := secrets.New(testArrCipherKey())
	if err != nil {
		t.Fatalf("secrets.New: %v", err)
	}
	fixture.cache.EnableSecrets(cipher)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	for path, secret := range map[string]string{"/api/v1/metadata/providers/tmdb/apikey": "tmdb-secret", "/api/v1/metadata/providers/tvdb/apikey": "tvdb-secret"} {
		if recorder := fixture.do(authedPut(t, cookies, path, `{"api_key":"`+secret+`"}`)); recorder.Code != http.StatusNoContent {
			t.Fatalf("%s: status = %d, body = %s", path, recorder.Code, recorder.Body)
		}
	}
	view := fixture.do(authedGet(t, cookies, "/api/v1/metadata/settings"))
	var body struct {
		TMDB struct {
			HasValue bool `json:"has_value"`
		} `json:"tmdb_api_key"`
		TVDB struct {
			HasValue bool `json:"has_value"`
		} `json:"tvdb_api_key"`
	}
	if err := json.Unmarshal(view.Body.Bytes(), &body); err != nil || !body.TMDB.HasValue || !body.TVDB.HasValue {
		t.Errorf("settings = %s, err = %v", view.Body, err)
	}
	if bytes.Contains(view.Body.Bytes(), []byte("tmdb-secret")) || bytes.Contains(view.Body.Bytes(), []byte("tvdb-secret")) {
		t.Error("the response carries a raw key")
	}
	if stored, err := fixture.cache.TMDBAPIKey(); err != nil || string(stored) != "tmdb-secret" {
		t.Errorf("stored TMDB key = %q, err = %v", stored, err)
	}

	fixture.do(authedPut(t, cookies, "/api/v1/metadata/providers/tmdb/apikey", `{"api_key":""}`))
	if stored, err := fixture.cache.TMDBAPIKey(); err != nil || stored != "" {
		t.Errorf("TMDB key after clearing = %q, err = %v", stored, err)
	}
}

func TestTVProviderKeysAndTestsRequireAnAdministrator(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "listener", settings.RoleReadonly)
	cookies := fixture.signIn(t, "listener")
	for _, path := range []string{"/api/v1/metadata/providers/tmdb/apikey", "/api/v1/metadata/providers/acoustid/apikey"} {
		if recorder := fixture.do(authedPut(t, cookies, path, `{"api_key":"k"}`)); recorder.Code != http.StatusForbidden {
			t.Errorf("%s: status = %d, want 403", path, recorder.Code)
		}
	}
	if recorder := fixture.do(authedPost(t, cookies, "/api/v1/metadata/tv/providers/tvmaze/test", "")); recorder.Code != http.StatusForbidden {
		t.Errorf("test: status = %d, want 403", recorder.Code)
	}
}

func TestSetAcoustidUserKey_StoresItSealedForAnAdministratorOnly(t *testing.T) {
	fixture := newWorksFixture(t)
	cipher, err := secrets.New(testArrCipherKey())
	if err != nil {
		t.Fatalf("secrets.New: %v", err)
	}
	fixture.cache.EnableSecrets(cipher)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	fixture.createUser(t, "listener", settings.RoleReadonly)
	const path = "/api/v1/metadata/providers/acoustid/userkey"
	if recorder := fixture.do(authedPut(t, fixture.signIn(t, "listener"), path, `{"api_key":"k"}`)); recorder.Code != http.StatusForbidden {
		t.Errorf("listener: status = %d, want 403", recorder.Code)
	}
	cookies := fixture.signIn(t, "admin")
	if recorder := fixture.do(authedPut(t, cookies, path, `{"api_key":"the-user-key"}`)); recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	after := fixture.do(authedGet(t, cookies, "/api/v1/metadata/settings"))
	if !strings.Contains(after.Body.String(), `"acoustid_user_key":{"has_value":true}`) || strings.Contains(after.Body.String(), "the-user-key") {
		t.Errorf("settings = %s", after.Body)
	}
	if stored, err := fixture.cache.AcoustIDUserKey(); err != nil || string(stored) != "the-user-key" {
		t.Errorf("stored = %q, %v", string(stored), err)
	}
}
