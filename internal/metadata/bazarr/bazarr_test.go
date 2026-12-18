package bazarr

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

type plain struct{}

func (plain) Do(_ context.Context, request *http.Request) (*http.Response, error) {
	return http.DefaultClient.Do(request)
}

func TestRead_ProfilesAndEnabledProvidersFromTwoGetRequests(t *testing.T) {
	var methods, keys []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods, keys = append(methods, r.Method), append(keys, r.Header.Get("X-API-KEY"))
		switch r.URL.Path {
		case "/api/system/languages/profiles":
			_, _ = io.WriteString(w, `[{"profileId":3,"name":"Invented","mustContain":["x"],"mustNotContain":[],"items":[{"id":1,"language":"en","hi":"False","forced":"False"},{"id":2,"language":"DE","hi":"True","forced":"True"}]}]`)
		case "/api/system/settings":
			_, _ = io.WriteString(w, `{"general":{"enabled_providers":["opensubtitlescom","subdl","podnapisi"]},"subdl":{"api_key":"k1"},"opensubtitlescom":{"username":"u"}}`)
		}
	}))
	defer server.Close()
	got, err := Read(t.Context(), plain{}, server.URL+"/", "secret")
	if err != nil {
		t.Fatal(err)
	}
	want := Settings{
		Profiles:  []Profile{{ID: 3, Name: "Invented", MustContain: []string{"x"}, MustNotContain: []string{}, Languages: []Language{{Code: "en"}, {Code: "de", Forced: true, HearingImpaired: true}}}},
		Providers: []Provider{{Key: "opensubtitles"}, {Key: "subdl", APIKey: "k1"}, {Key: "podnapisi"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("settings = %+v\nwant %+v", got, want)
	}
	if !reflect.DeepEqual(methods, []string{"GET", "GET"}) || keys[0] != "secret" {
		t.Errorf("methods %v keys %v", methods, keys)
	}
}

func TestRead_ANonBazarrAnswerNamesTheAddress(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "<html></html>") }))
	defer server.Close()
	if _, err := Read(t.Context(), plain{}, server.URL, "k"); err == nil {
		t.Error("an HTML answer must be an error")
	}
}
