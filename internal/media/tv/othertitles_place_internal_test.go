package tv

import (
	"testing"

	"github.com/makearr/Solarr/internal/identify/match"
	"github.com/makearr/Solarr/internal/identify/model"
)

func TestSoleNamesake_ANameInAnotherLanguageIsOneSeriesAlone(t *testing.T) {
	claim := match.Facts{Titles: []string{"Der stille Hafen"}}
	listing := func(i int) match.Facts {
		return match.Facts{Titles: []string{[]string{"The Quiet Harbour", "Der stille Hafen", "Elsewhere"}[i]}}
	}
	found := func(contradiction string, unsure bool) []model.Identification {
		return []model.Identification{{Fit: &model.Fit{Contradiction: contradiction, Unsure: unsure}}, {Fit: &model.Fit{}}, {Fit: &model.Fit{}}}
	}
	without := func(int) match.Facts { return match.Facts{Titles: []string{"Elsewhere"}} }
	for name, test := range map[string]struct {
		found   []model.Identification
		listing func(int) match.Facts
		named   []int
		want    bool
	}{
		"alone":                       {found("", false), without, []int{0}, true},
		"two are called so":           {found("", false), without, []int{0, 2}, false},
		"none is":                     {found("", false), without, nil, false},
		"another lists the name":      {found("", false), listing, []int{0}, false},
		"something speaks against":    {found("year", false), without, []int{0}, false},
		"the title is one of several": {found("", true), without, []int{0}, false},
	} {
		if _, ok := match.SoleNamesake(claim, test.found, test.listing, test.named); ok != test.want {
			t.Errorf("%s: sole %t, want %t", name, ok, test.want)
		}
	}
}
