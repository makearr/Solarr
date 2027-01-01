package comic

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/metadata/gcd"
)

func TestHyphenated(t *testing.T) {
	for query, want := range map[string][]string{
		"The Amazing Lampman": {"The Amazing Lamp-man"},
		"Lamp Woman":          {"Lamp-Woman"},
		"Lamp-Man":            nil,
		"Man of Lamps":        nil,
		"Night Harbor":        nil,
	} {
		if got := hyphenated(query); !slices.Equal(got, want) {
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
