package apiserver

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/makearr/Solarr/internal/db/settings"
)

// A node key reaches the node protocol only, a federation key that and the federation one, by the matched route.
func TestPurposeAllows_ByTheMatchedRoute(t *testing.T) {
	routes := []string{"/node/poll", "/federation/offer", "/system/status", "/settings/node", "/federation/hello"}
	want := map[settings.KeyPurpose][]bool{
		settings.KeyFull:        {true, true, true, true, true},
		settings.KeyNode:        {true, false, false, false, true},
		settings.KeyFederation:  {true, true, false, false, true},
		settings.KeyPurpose(""): {false, false, false, false, false},
	}
	for purpose, allowed := range want {
		var got []bool
		router := chi.NewRouter()
		router.Route("/base"+APIPrefix, func(api chi.Router) {
			api.Group(func(secured chi.Router) {
				secured.Use(func(next http.Handler) http.Handler {
					return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						got = append(got, purposeAllows(purpose, apiRoute(r)))
						next.ServeHTTP(w, r)
					})
				})
				for _, route := range routes {
					secured.Get(route, func(http.ResponseWriter, *http.Request) {})
				}
			})
		})
		for _, route := range routes {
			router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/base"+APIPrefix+route, nil))
		}
		if len(got) != len(allowed) {
			t.Fatalf("%q: asked %d times, want %d", purpose, len(got), len(allowed))
		}
		for index, route := range routes {
			if got[index] != allowed[index] {
				t.Errorf("a %q key on %s = %t, want %t", purpose, route, got[index], allowed[index])
			}
		}
	}
}
