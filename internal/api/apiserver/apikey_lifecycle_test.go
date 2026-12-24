package apiserver_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver"
)

type keyAnswer struct {
	ID        int64   `json:"id"`
	Key       string  `json:"key"`
	Name      string  `json:"name"`
	State     string  `json:"state"`
	Purpose   string  `json:"purpose"`
	CreatedBy int64   `json:"created_by"`
	ExpiresAt *string `json:"expires_at"`
}

func keyCall(t *testing.T, fixture authFixture, cookie *http.Cookie, method, path, body string) (int, keyAnswer) {
	t.Helper()
	request := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
	request.AddCookie(cookie)
	recorder := fixture.do(t, request)
	var answer keyAnswer
	if recorder.Code < http.StatusBadRequest && recorder.Body.Len() > 0 {
		if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
			t.Fatalf("decode %s: %v", recorder.Body, err)
		}
	}
	return recorder.Code, answer
}

func keyStatus(t *testing.T, fixture authFixture, key, path string) int {
	t.Helper()
	// A deadline, so a key let into the event stream fails the test instead of hanging it.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	request := httptest.NewRequest(http.MethodGet, "/api/v1"+path, nil).WithContext(ctx)
	request.Header.Set(apiserver.APIKeyHeader, key)
	code := fixture.do(t, request).Code
	fixture.cache.FlushTouches()
	return code
}

// Deactivate refuses the key and keeps the row, reactivate is for a deactivated key only, and an edit moves the expiry.
func TestAPIKey_DeactivateReactivateAndEdit(t *testing.T) {
	fixture := newAuthFixture(t, apiserver.AuthLocal)
	cookie := fixture.login(t, "housemate", testPassword).Result().Cookies()[0]
	code, key := keyCall(t, fixture, cookie, http.MethodPost, "/me/apikeys", `{"name":"script"}`)
	if code != http.StatusCreated || key.State != "active" || key.Purpose != "full" || key.CreatedBy != 0 {
		t.Fatalf("created = %d %+v, want an active full key of one's own", code, key)
	}
	one := fmt.Sprintf("/me/apikeys/%d", key.ID)

	if code, _ := keyCall(t, fixture, cookie, http.MethodPost, one+"/reactivate", ""); code != http.StatusConflict {
		t.Errorf("reactivating an active key = %d, want 409", code)
	}
	if code, got := keyCall(t, fixture, cookie, http.MethodPost, one+"/deactivate", ""); code != http.StatusOK || got.State != "disabled" {
		t.Fatalf("deactivate = %d %+v", code, got)
	}
	if code := keyStatus(t, fixture, key.Key, "/me"); code != http.StatusUnauthorized {
		t.Errorf("a deactivated key = %d, want 401", code)
	}
	if code, got := keyCall(t, fixture, cookie, http.MethodPost, one+"/reactivate", ""); code != http.StatusOK || got.State != "active" {
		t.Fatalf("reactivate = %d %+v", code, got)
	}
	if code := keyStatus(t, fixture, key.Key, "/me"); code != http.StatusOK {
		t.Errorf("a reactivated key = %d, want 200", code)
	}

	past := fixture.clock.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	if code, got := keyCall(t, fixture, cookie, http.MethodPatch, one, `{"expires_at":"`+past+`"}`); code != http.StatusOK || got.State != "expired" || got.Name != "script" {
		t.Fatalf("expiry in the past = %d %+v, want expired under the same name", code, got)
	}
	if code := keyStatus(t, fixture, key.Key, "/me"); code != http.StatusUnauthorized {
		t.Errorf("an expired key = %d, want 401", code)
	}
	if code, got := keyCall(t, fixture, cookie, http.MethodPatch, one, `{"name":"renamed"}`); code != http.StatusOK || got.State != "expired" || got.ExpiresAt == nil {
		t.Errorf("a rename alone = %d %+v, want the expiry kept", code, got)
	}
	if code, got := keyCall(t, fixture, cookie, http.MethodPatch, one, `{"expires_at":null}`); code != http.StatusOK || got.State != "active" || got.ExpiresAt != nil || got.Name != "renamed" {
		t.Errorf("never = %d %+v, want active without expiry", code, got)
	}
}

// Another account's key is not there, and only an administrator makes or switches it, without ever reading it.
func TestAPIKey_OtherAccountsKeys(t *testing.T) {
	fixture := newAuthFixture(t, apiserver.AuthLocal)
	admin := fixture.login(t, "avs", testPassword).Result().Cookies()[0]
	housemate := fixture.login(t, "housemate", testPassword).Result().Cookies()[0]
	_, adminsKey := keyCall(t, fixture, admin, http.MethodPost, "/me/apikeys", `{"name":"admin"}`)
	mine := fmt.Sprintf("/me/apikeys/%d", adminsKey.ID)
	for _, attempt := range []struct{ method, path, body string }{
		{http.MethodPatch, mine, `{"name":"taken"}`},
		{http.MethodPost, mine + "/deactivate", ""},
		{http.MethodPost, mine + "/reactivate", ""},
		{http.MethodDelete, mine, ""},
		{http.MethodGet, mine + "/key", ""},
	} {
		if code, _ := keyCall(t, fixture, housemate, attempt.method, attempt.path, attempt.body); code != http.StatusNotFound {
			t.Errorf("%s %s by another account = %d, want 404", attempt.method, attempt.path, code)
		}
	}
	other := fmt.Sprintf("/users/%d/apikeys/%d", fixture.admin.ID, adminsKey.ID)
	if code, _ := keyCall(t, fixture, housemate, http.MethodPost, other+"/deactivate", ""); code != http.StatusForbidden {
		t.Errorf("a non-administrator on the administrator path = %d, want 403", code)
	}

	theirs := fmt.Sprintf("/users/%d/apikeys", fixture.housemate.ID)
	code, made := keyCall(t, fixture, admin, http.MethodPost, theirs, `{"name":"for them","purpose":"node"}`)
	if code != http.StatusCreated || made.CreatedBy != fixture.admin.ID || made.Purpose != "node" {
		t.Fatalf("made for another account = %d %+v", code, made)
	}
	if code, _ := keyCall(t, fixture, admin, http.MethodGet, fmt.Sprintf("/me/apikeys/%d/key", made.ID), ""); code != http.StatusNotFound {
		t.Errorf("an administrator reading another account's key = %d, want 404", code)
	}
	wrongAccount := fmt.Sprintf("/users/%d/apikeys/%d/deactivate", fixture.admin.ID, made.ID)
	if code, _ := keyCall(t, fixture, admin, http.MethodPost, wrongAccount, ""); code != http.StatusNotFound {
		t.Errorf("a key under the wrong account = %d, want 404", code)
	}
	if code, got := keyCall(t, fixture, admin, http.MethodPost, fmt.Sprintf("%s/%d/deactivate", theirs, made.ID), ""); code != http.StatusOK || got.State != "disabled" {
		t.Errorf("administrator deactivate = %d %+v", code, got)
	}
	if code, _ := keyCall(t, fixture, housemate, http.MethodPost, "/me/apikeys", `{"name":"n","purpose":"node"}`); code != http.StatusForbidden {
		t.Errorf("a non-administrator making a node key = %d, want 403", code)
	}
	if code, _ := keyCall(t, fixture, admin, http.MethodPost, "/me/apikeys", `{"name":"n","purpose":"root"}`); code != http.StatusBadRequest {
		t.Errorf("an unknown purpose = %d, want 400", code)
	}
}

// A node or federation key is told why it may not go elsewhere, on every way in.
func TestAPIKey_APurposeKeyReachesNothingElse(t *testing.T) {
	fixture := newAuthFixture(t, apiserver.AuthLocal)
	admin := fixture.login(t, "avs", testPassword).Result().Cookies()[0]
	for _, purpose := range []string{"node", "federation"} {
		_, key := keyCall(t, fixture, admin, http.MethodPost, "/me/apikeys", `{"name":"`+purpose+`","purpose":"`+purpose+`"}`)
		for _, path := range []string{"/system/health", "/me", "/me/apikeys", "/users", "/events"} {
			if code := keyStatus(t, fixture, key.Key, path); code != http.StatusForbidden {
				t.Errorf("a %s key on %s = %d, want 403", purpose, path, code)
			}
		}
		request := httptest.NewRequest(http.MethodPut, "/api/v1/settings/auth", strings.NewReader(`{"auth_required":false}`))
		request.Header.Set(apiserver.APIKeyHeader, key.Key)
		if code := fixture.do(t, request).Code; code != http.StatusForbidden {
			t.Errorf("a %s key changing how access works = %d, want 403", purpose, code)
		}
	}
}
