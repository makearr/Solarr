package match_test

import (
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/identify/match"
	"github.com/makearr/Solarr/internal/identify/model"
)

func TestRefit_AsksTheBestFewForTheirOtherTitles(t *testing.T) {
	claim := match.Facts{Titles: []string{"Der Stille Hafen"}, Date: "2021"}
	listings := []match.Facts{
		{Titles: []string{"Something Else"}, Date: "2021"},
		{Titles: []string{"Stille Hafen Story"}, Date: "2021"},
		{Titles: []string{"Der Hafen"}, Date: "1980"},
		{Titles: []string{"Der Garten"}, Date: "2021"},
		{Titles: []string{"Nothing Alike"}, Date: "2021"},
	}
	found := make([]model.Identification, len(listings))
	for i, listing := range listings {
		found[i].Fit = match.Fit(claim, listing)
	}
	var asked []int
	others := func(i int) []string {
		asked = append(asked, i)
		switch i {
		case 0:
			return []string{"Der Stille Hafen 2"}
		case 1:
			return []string{"Der stille Hafen"}
		}
		return nil
	}
	match.Refit(claim, found, func(i int) match.Facts { return listings[i] }, others, nil)
	slices.Sort(asked)
	if len(asked) != 3 || slices.Contains(asked, 2) {
		t.Errorf("asked %v, want three, none of another year", asked)
	}
	if !slices.Contains(asked, 1) {
		t.Fatalf("asked %v, without the closest hit", asked)
	}
	if found[1].Fit.Score < model.ClearLeadFloor {
		t.Errorf("score with its other title = %v", found[1].Fit.Score)
	}
	if found[0].Fit.Score >= model.ClearLeadFloor {
		t.Errorf("a title only near the name raised the score to %v", found[0].Fit.Score)
	}
	asked = nil
	match.Refit(claim, found, func(i int) match.Facts { return listings[i] }, others, nil)
	if asked != nil {
		t.Errorf("asked %v though one already fits", asked)
	}
}
