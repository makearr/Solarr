package apiserver_test

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/settings"
)

// fakeArtworkChoices knows person 7's picture came from an address and person 8's is of unknown origin.
type fakeArtworkChoices struct{}

func (fakeArtworkChoices) WorkOptions(context.Context, int64) ([]apiserver.ImageOptionRow, error) {
	return nil, nil
}

func (fakeArtworkChoices) PersonOptions(context.Context, int64) ([]apiserver.ImageOptionRow, error) {
	return []apiserver.ImageOptionRow{
		{URL: "https://img.example/a.jpg", ThumbURL: "https://img.example/a.jpg", Source: "S", Label: "Front"},
		{URL: "https://img.example/b.jpg", Source: "S", Label: "Logo"},
		{URL: "https://img.example/c.jpg", Source: "S", Label: "Photo"},
		{URL: "https://img.example/d.jpg", Source: "S", Label: "Background"},
	}, nil
}
func (fakeArtworkChoices) OrganisationOptions(context.Context, int64) ([]apiserver.ImageOptionRow, string, error) {
	return []apiserver.ImageOptionRow{{URL: "https://img.example/logo.png", Source: "S", Label: "Logo"}}, "https://img.example/logo.png", nil
}
func (fakeArtworkChoices) PickOrganisation(context.Context, int64, string) error { return nil }
func (fakeArtworkChoices) PickWork(context.Context, int64, string) error         { return nil }
func (fakeArtworkChoices) PickPerson(context.Context, int64, string) error       { return nil }
func (fakeArtworkChoices) CurrentWork(context.Context, int64) string             { return "" }
func (fakeArtworkChoices) CurrentPerson(_ context.Context, id int64) string {
	if id == 7 {
		return "https://img.example/performer.jpg"
	}
	return ""
}

func TestArtworkOptions_NameTheAddressOfThePictureInUseWhenItIsKnown(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")
	for id, want := range map[string]string{"7": "https://img.example/performer.jpg", "8": ""} {
		recorder := fixture.do(authedGet(t, cookies, "/api/v1/people/"+id+"/artwork/options"))
		var options gen.ImageOptions
		if recorder.Code != http.StatusOK || json.Unmarshal(recorder.Body.Bytes(), &options) != nil {
			t.Fatalf("person %s options = %d %s", id, recorder.Code, recorder.Body)
		}
		got := ""
		if options.CurrentUrl != nil {
			got = *options.CurrentUrl
		}
		if got != want || len(options.Options) != 4 {
			t.Errorf("person %s: current_url = %q with %d options, want %q and 4", id, got, len(options.Options), want)
		}
		var kinds []string
		for _, option := range options.Options {
			kind := ""
			if option.Kind != nil {
				kind = string(*option.Kind)
			}
			kinds = append(kinds, kind)
		}
		if !reflect.DeepEqual(kinds, []string{"", "logo", "portrait", "backdrop"}) {
			t.Errorf("person %s: kinds = %q, want none for a front cover, then logo, portrait, backdrop", id, kinds)
		}
	}
}

func TestOrganisationArtworkOptions_AreForAdministratorsAndNameTheLogoInUse(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	fixture.createUser(t, "listener", settings.RoleReadonly)
	if recorder := fixture.do(authedGet(t, fixture.signIn(t, "listener"), "/api/v1/organisations/3/artwork/options")); recorder.Code != http.StatusForbidden {
		t.Errorf("listener: status %d, want 403", recorder.Code)
	}
	recorder := fixture.do(authedGet(t, fixture.signIn(t, "admin"), "/api/v1/organisations/3/artwork/options"))
	var options gen.ImageOptions
	if recorder.Code != http.StatusOK || json.Unmarshal(recorder.Body.Bytes(), &options) != nil || options.CurrentUrl == nil || *options.CurrentUrl != "https://img.example/logo.png" || len(options.Options) != 1 {
		t.Errorf("admin: %d %s, want the one logo named as in use", recorder.Code, recorder.Body)
	}
}
