package comic

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/metadata/gcd"
)

func TestSpellings(t *testing.T) {
	for query, want := range map[string][]string{
		"The Amazing Lampman":      {"The Amazing Lamp-man", "The Amazing Lamp man", "The AmazingLampman"},
		"Lamp Woman":               {"Lamp-Woman", "LampWoman"},
		"Lamp-Post":                {"LampPost", "Lamp Post"},
		"LampPost":                 {"Lamp Post", "Lamp-Post"},
		"Night Harbor":             {"NightHarbor", "Night-Harbor"},
		"The Lamp of Ash":          nil,
		"Lampshade":                nil,
		"Harbor 1999":              nil,
		"Night Harbor Watch Tales": {"Night Harbor WatchTales", "Night Harbor Watch-Tales", "Night HarborWatch Tales"},
	} {
		if got := spellings(query); !slices.Equal(got, want) {
			t.Errorf("%q: %q, want %q", query, got, want)
		}
	}
}

type spelledGCD struct {
	GCDSource
	asked *[]string
}

func (s spelledGCD) SearchSeries(_ context.Context, name string, _ int) ([]gcd.Series, bool, error) {
	*s.asked = append(*s.asked, name)
	if !strings.Contains(name, "-") {
		return nil, false, nil
	}
	return []gcd.Series{{ID: 9, Name: "The Amazing Lamp-Man", YearBegan: 1963}}, false, nil
}

func TestSearch_AsksTheHyphenatedSpellingWhenNothingIsFound(t *testing.T) {
	asked := []string{}
	service := Service{Sources: Sources{GCD: spelledGCD{asked: &asked}}, ProvidersOf: func(int64) []string { return []string{settings.ComicSourceGCD} }}
	found, err := service.Search(t.Context(), 1, "Amazing Lampman", 5)
	if err != nil || len(found) != 1 || !sameSeriesTitle(found[0].Title, "The Amazing Lampman") || !slices.Equal(asked, []string{"Amazing Lampman", "Amazing Lamp-man"}) {
		t.Errorf("%+v, %v, asked %q", found, err, asked)
	}
}

func (spelledGCD) RankedSeries(context.Context, string, int) ([]gcd.Series, bool, error) {
	return nil, false, gcd.ErrSpent
}

type namedWikidata struct {
	WikidataSource
}

func (namedWikidata) NamesSpelt(context.Context, string) ([]string, error) {
	return []string{"Lamp-Man"}, nil
}

func TestSearch_AsksTheNameWikidataKnowsTheWordBy(t *testing.T) {
	asked := []string{}
	service := Service{Sources: Sources{GCD: spelledGCD{asked: &asked}, Wikidata: namedWikidata{}}, ProvidersOf: func(int64) []string { return []string{settings.ComicSourceGCD} }}
	found, err := service.Search(t.Context(), 1, "Lmpmn", 5)
	if err != nil || len(found) != 1 || !slices.Equal(asked, []string{"Lmpmn", "Lamp-Man"}) {
		t.Errorf("%+v, %v, asked %q", found, err, asked)
	}
}
