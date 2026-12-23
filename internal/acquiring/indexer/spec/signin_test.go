package spec

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// signInServer is a site whose sign-in counts its posts and accepts only the password "pw".
func signInServer(posts *atomic.Int32) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			_, _ = w.Write([]byte(`<form id="f" action="/do"><input name="username"><input name="password"></form>`))
		case "/do":
			posts.Add(1)
			_ = r.ParseForm()
			if r.Form.Get("password") != "pw" {
				_, _ = w.Write([]byte(`<div class="err">Wrong password</div>`))
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: "ok", Path: "/"})
			http.Redirect(w, r, "/index", http.StatusFound)
		case "/index":
			_, _ = w.Write([]byte(`<a href="/logout">logout</a>`))
		case "/search":
			if c, err := r.Cookie("sid"); err != nil || c.Value != "ok" {
				_, _ = w.Write([]byte(`<div class="needlogin">please sign in</div>`))
				return
			}
			_, _ = w.Write([]byte(htmlResults))
		}
	}))
}

func signInSpec() Spec {
	spec := htmlSpec()
	spec.Login = &Login{
		Method: "form", Path: "/login", Form: "form#f",
		Inputs: map[string]string{"username": "{{ .Config.username }}", "password": "{{ .Config.password }}"},
		Error:  []ErrorSelector{{Selector: "div.err"}},
		Test:   &LoginTest{Path: "/index", Selector: `a[href="/logout"]`},
	}
	spec.Search.Error = []ErrorSelector{{Selector: "div.needlogin"}}
	spec.Settings = []Setting{{Name: "username", Type: "text"}, {Name: "password", Type: "password"}}
	return spec
}

func TestLogin_SearchesRunningTogetherSignInOnce(t *testing.T) {
	var posts atomic.Int32
	server := signInServer(&posts)
	defer server.Close()
	driver := testDriver(t, signInSpec(), server, map[string]string{"username": "me", "password": "pw"})

	var wait sync.WaitGroup
	for range 20 {
		wait.Go(func() {
			if items, err := driver.Search(t.Context(), indexer.SearchRequest{Query: "x"}); err != nil || len(items) != 2 {
				t.Errorf("Search = %d items, %v", len(items), err)
			}
		})
	}
	wait.Wait()
	if got := posts.Load(); got != 1 {
		t.Errorf("%d sign-ins for 20 searches, want one", got)
	}
}

func TestLogin_ARefusedSignInIsNotRepeatedUntilTheMemoryExpiresOrTheSettingsChange(t *testing.T) {
	var posts atomic.Int32
	server := signInServer(&posts)
	defer server.Close()
	driver := testDriver(t, signInSpec(), server, map[string]string{"username": "me", "password": "nope"})
	fake, ok := driver.clock.(*clock.Fake)
	if !ok {
		t.Fatal("test driver clock is not the fake")
	}

	for range 20 {
		if _, err := driver.Search(t.Context(), indexer.SearchRequest{Query: "x"}); err == nil {
			t.Fatal("Search with a wrong password succeeded")
		}
	}
	if got := posts.Load(); got != 1 {
		t.Errorf("%d sign-ins for 20 refused searches, want one", got)
	}

	fake.Advance(16 * time.Minute)
	_, _ = driver.Search(t.Context(), indexer.SearchRequest{Query: "x"})
	if got := posts.Load(); got != 2 {
		t.Errorf("%d sign-ins after 16 minutes, want a second", got)
	}

	fixed := testDriver(t, signInSpec(), server, map[string]string{"username": "me", "password": "pw"})
	if _, err := fixed.Search(t.Context(), indexer.SearchRequest{Query: "x"}); err != nil {
		t.Errorf("Search with new settings = %v, want them tried at once", err)
	}
}

// A site that did not answer has refused nothing: the next search signs in again instead of waiting out the refusal.
func TestLogin_ASiteThatWasDownIsAskedAgain(t *testing.T) {
	down := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if down {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte("<p>welcome</p>"))
	}))
	defer server.Close()
	spec := htmlSpec()
	spec.Login = &Login{Method: "post", Path: "/login"}
	driver := testDriver(t, spec, server, map[string]string{"password": "down-then-up"})
	if err := driver.login(t.Context()); err == nil || errors.Is(err, ErrLoginFailed) {
		t.Errorf("login = %v, want an error that is no refusal", err)
	}
	down = false
	driver.clock.(*clock.Fake).Advance(refusedFor / 3) // past the limiter's own backoff, well within a refusal's
	if err := driver.login(t.Context()); err != nil {
		t.Errorf("login = %v, want the sign-in made once the site is back", err)
	}
}

// An anonymous visit is given a cookie and an empty page: the sign-in comes first, or nothing would ever ask for it.
func TestSearch_SignsInBeforeAnAnonymousVisitGetsACookie(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" {
			http.SetCookie(w, &http.Cookie{Name: "user", Value: "me", Path: "/"})
			return
		}
		if _, err := r.Cookie("user"); err != nil {
			http.SetCookie(w, &http.Cookie{Name: "visitor", Value: "1", Path: "/"})
			_, _ = w.Write([]byte("<p>nothing here</p>"))
			return
		}
		_, _ = w.Write([]byte(htmlResults))
	}))
	defer server.Close()
	spec := htmlSpec()
	spec.Login = &Login{Method: "post", Path: "/login"}
	items, err := testDriver(t, spec, server, map[string]string{"password": "first"}).Search(t.Context(), indexer.SearchRequest{Query: "x"})
	if err != nil || len(items) != 2 {
		t.Errorf("Search = %d items, %v; want the signed-in page's two", len(items), err)
	}
}

// A session the site ended shows a page without the signed-in mark, which is a reason to sign in again.
func TestSearch_AnEndedSessionIsSignedInAgain(t *testing.T) {
	logins := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" {
			logins++
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: strconv.Itoa(logins), Path: "/"})
		}
		if cookie, err := r.Cookie("sid"); r.URL.Path == "/search" && err == nil && cookie.Value == "2" {
			_, _ = w.Write([]byte(htmlResults))
		}
		if r.URL.Path != "/search" {
			_, _ = w.Write([]byte(`<a href="/logout">out</a>`))
			return
		}
		_, _ = w.Write([]byte("<p>please sign in</p>"))
	}))
	defer server.Close()
	spec := htmlSpec()
	spec.Login = &Login{Method: "post", Path: "/login", Test: &LoginTest{Path: "/", Selector: `a[href="/logout"]`}}
	driver := testDriver(t, spec, server, map[string]string{"password": "ended"})
	if err := driver.login(t.Context()); err != nil {
		t.Fatal(err)
	}
	driver.clock.(*clock.Fake).Advance(time.Hour)
	items, err := driver.Search(t.Context(), indexer.SearchRequest{Query: "x"})
	if err != nil || len(items) != 2 || logins != 2 {
		t.Errorf("Search = %d items, %v after %d sign-ins; want the two of the new session", len(items), err, logins)
	}
}

func TestSearch_OnePathFailingKeepsTheOthersReleases(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/broken" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(htmlResults))
	}))
	defer server.Close()
	spec := htmlSpec()
	spec.Search.Paths = []SearchPath{{Path: "/broken"}, {Path: "/search"}}
	items, err := testDriver(t, spec, server, nil).Search(t.Context(), indexer.SearchRequest{Query: "x", Limit: 1})
	if err == nil || len(items) != 2 {
		t.Errorf("Search = %d items, %v; want the second path's two and the first's error", len(items), err)
	}
}
