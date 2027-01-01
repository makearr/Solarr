package works_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media/works"
)

type listed map[string][]library.Standing

func (l listed) StandingFor(_ context.Context, _ string, _ int64, _, name string) []library.Standing {
	return l[library.AliasKey(name)]
}

func TestAListedNameStandsForItsCandidateOnly(t *testing.T) {
	first := library.Standing{Name: "Song of the Beast", Provider: "cv", ExternalID: "1"}
	cases := []struct {
		name string
		rows []library.Standing
		hits []works.Candidate
		want []int
	}{
		{"by id, not its namesake", []library.Standing{first}, []works.Candidate{
			{IDs: map[string]string{"cv": "2"}, Titles: []string{"Song of the Beast"}},
			{IDs: map[string]string{"cv": "1"}, Titles: []string{"Song of the Beast"}},
		}, []int{1}},
		{"by name where no id of that source is held", []library.Standing{first}, []works.Candidate{
			{IDs: map[string]string{"md": "7"}, Titles: []string{"The Song of the Beast"}},
		}, []int{0}},
		{"a name another candidate is called itself", []library.Standing{first}, []works.Candidate{
			{IDs: map[string]string{"cv": "1"}, Titles: []string{"Song of the Beast"}},
			{IDs: map[string]string{"cv": "3"}, Titles: []string{"Kaiju Uta"}},
		}, nil},
		{"a name two things share", []library.Standing{first, {Name: "Other Song", Provider: "cv", ExternalID: "3"}}, []works.Candidate{
			{IDs: map[string]string{"cv": "1"}, Titles: []string{"Song of the Beast"}},
		}, nil},
		{"two runs of one name are both named", []library.Standing{first, {Name: "Song of the Beast", Provider: "cv", ExternalID: "2"}}, []works.Candidate{
			{IDs: map[string]string{"cv": "1"}, Titles: []string{"Song of the Beast"}},
			{IDs: map[string]string{"cv": "2"}, Titles: []string{"Song of the Beast"}},
		}, []int{0, 1}},
	}
	for _, c := range cases {
		standing := works.ListsSay(t.Context(), listed{library.AliasKey("Kaiju Uta"): c.rows}, "comic", 1, works.ListedWork, "Kaiju Uta", "kaiju uta")
		var got []int
		standing.Mark(len(c.hits), func(i int) works.Candidate { return c.hits[i] }, func(i int, said string) {
			if said != "Kaiju Uta" {
				t.Errorf("%s: said %q", c.name, said)
			}
			got = append(got, i)
		})
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: named %v, want %v", c.name, got, c.want)
		}
	}
	standing := works.ListsSay(t.Context(), listed{library.AliasKey("Kaiju Uta"): {first}}, "comic", 1, works.ListedWork, "Kaiju Uta")
	if got := standing.Names(); !reflect.DeepEqual(got, []string{"Song of the Beast"}) {
		t.Errorf("names to search = %v", got)
	}
	if got := works.ListsSay(t.Context(), nil, "comic", 1, works.ListedWork, "Kaiju Uta").Names(); got != nil {
		t.Errorf("no lists: %v", got)
	}
}

func TestATailCutOffANameStandsLikeAListedName(t *testing.T) {
	hits := []works.Candidate{{Titles: []string{"Harbour Lights"}}, {Titles: []string{"Harbour"}}}
	standing := works.ListsSay(t.Context(), nil, "tv", 1, works.ListedWork, "Harbour Lights German").And("Harbour Lights German", "Harbour Lights")
	var got []int
	standing.Mark(len(hits), func(i int) works.Candidate { return hits[i] }, func(i int, _ string) { got = append(got, i) })
	if !reflect.DeepEqual(got, []int{0}) || !reflect.DeepEqual(standing.Names(), []string{"Harbour Lights"}) {
		t.Errorf("named %v, searched %v", got, standing.Names())
	}
}

func TestAForeignLiteralTitleGivesWayToTheListedOne(t *testing.T) {
	rows := []library.Standing{{Name: "Song of the Beast", Provider: "ol", ExternalID: "1"}}
	standing := works.ListsSay(t.Context(), listed{library.AliasKey("Das Lied"): rows}, "book", 1, works.ListedWork, "Das Lied")
	listedOne := works.Candidate{IDs: map[string]string{"ol": "1"}, Titles: []string{"Song of the Beast"}}
	for name, c := range map[string]struct {
		hits          []works.Candidate
		known, beaten []int
	}{
		"foreign literal":              {[]works.Candidate{listedOne, {Titles: []string{"Das Lied"}, Foreign: true}}, []int{0}, []int{1}},
		"wanted or unknown literal":    {[]works.Candidate{listedOne, {Titles: []string{"Das Lied"}}}, nil, nil},
		"one wanted among two literal": {[]works.Candidate{listedOne, {Titles: []string{"Das Lied"}, Foreign: true}, {Titles: []string{"Das Lied"}}}, nil, nil},
		"nothing listed to win":        {[]works.Candidate{{Titles: []string{"Das Lied"}, Foreign: true}}, nil, nil},
		"the listed one is foreign":    {[]works.Candidate{{IDs: listedOne.IDs, Titles: []string{"Das Lied"}, Foreign: true}}, []int{0}, nil},
	} {
		var known []int
		beaten := standing.Mark(len(c.hits), func(i int) works.Candidate { return c.hits[i] }, func(i int, _ string) { known = append(known, i) })
		if !reflect.DeepEqual(known, c.known) || !reflect.DeepEqual(beaten, c.beaten) {
			t.Errorf("%s: known %v beaten %v", name, known, beaten)
		}
	}
}
