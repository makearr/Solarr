package adult

import (
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/parseadult"
)

// "Series - Title" where the words before the dash are another name of the scene's studio is that studio's scene.
func TestAStudiosOtherNameBeforeTheDashNamesTheStudio(t *testing.T) {
	service, opened := newFilmServiceOn(t, &fakeServer{})
	organisations := library.NewOrganisations(opened)
	add := func(name string, aliases ...string) {
		if _, _, err := organisations.Resolve(t.Context(), library.OrganisationLink{Kind: "studio", Name: name, Aliases: aliases}); err != nil {
			t.Fatal(err)
		}
	}
	add("Quay Rooms", "Tide Sessions", "Shared Label")
	add("Dock House", "Shared Label")
	resolver := Resolver{Service: service}
	for head, want := range map[string]string{"Tide Sessions": "Quay Rooms", "Shared Label": "", "Quay Rooms": "", "Nobody": ""} {
		if got := resolver.prefixStudio(t.Context(), head+" - Harbour Lights"); got != want {
			t.Errorf("%q: %q, want %q", head, got, want)
		}
	}

	hits := []Candidate{{IDs: IDs{StashDB: "s1"}, Title: "Harbour Lights", Studio: "Quay Rooms"}, {IDs: IDs{StashDB: "s2"}, Title: "Harbour Lights", Studio: "Dock House"}}
	info := parseadult.Info{Title: "Tide Sessions - Harbour Lights", PrefixStudio: "Quay Rooms"}
	if pick, _, ok := pickCandidate(hits, info); !ok || pick.IDs.StashDB != "s1" {
		t.Errorf("picked %q, %v, want the aliased studio's scene", pick.IDs.StashDB, ok)
	}
	scene := Scene{IDs: IDs{StashDB: "s1"}, Title: "Harbour Lights", Studio: "Quay Rooms"}
	other := Scene{IDs: IDs{StashDB: "s2"}, Title: "Harbour Lights", Studio: "Dock House"}
	_, external, _ := resolver.ResolveKnown(t.Context(), 3, parseadult.Info{Title: "Tide Sessions - Harbour Lights"}, "os", map[string][]Scene{"os": {other, scene}}, nil)
	if external == nil || external.ExternalID != "s1" {
		t.Errorf("placed %+v, want the aliased studio's scene", external)
	}
}
