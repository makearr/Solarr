package match_test

import (
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/identify/match"
)

func TestFit(t *testing.T) {
	title := func(name, date string) match.Facts { return match.Facts{Titles: []string{name}, Date: date} }
	for name, test := range map[string]struct {
		claim, listing match.Facts
		score          float64
		contradiction  string
	}{
		"exact title":              {title("The Lantern", ""), title("The Lantern", "1999"), 0.8, ""},
		"exact title and day":      {title("The Lantern", "1999-03-02"), title("The Lantern", "1999-03-02"), 0.95, ""},
		"a bare year is partial":   {title("The Lantern", "1999"), title("The Lantern", "1999-05-01"), 0.88, ""},
		"a month is partial":       {title("The Lantern", "1999-05"), title("The Lantern", "1999-05-09"), 0.88, ""},
		"a year off by one":        {title("The Lantern", "1999"), title("The Lantern", "2000"), 0.85, ""},
		"another year":             {title("The Lantern", "1999"), title("The Lantern", "2004"), 0.8, "year"},
		"another number":           {title("The Lantern 2", ""), title("The Lantern 3", ""), -1, "number"},
		"another maker":            {match.Facts{Titles: []string{"Harbour"}, Maker: "Nimbus"}, match.Facts{Titles: []string{"Harbour"}, Maker: "Quarry Lane"}, 0.8, "maker"},
		"the maker on that day":    {match.Facts{Titles: []string{"Harbour"}, Maker: "Nimbus", Date: "2024-03-05"}, match.Facts{Titles: []string{"Quiet Pier Evening"}, Maker: "Nimbus", Date: "2024-03-05"}, -1, ""},
		"another length":           {match.Facts{Titles: []string{"Harbour"}, Seconds: 600}, match.Facts{Titles: []string{"Harbour"}, Seconds: 5400}, 0.8, "length"},
		"a longer title falls off": {title("Lantern", ""), title("Lantern Keeper of the North", ""), -1, ""},
	} {
		got := match.Fit(test.claim, test.listing)
		if got.Contradiction != test.contradiction || test.score >= 0 && math.Abs(got.Score-test.score) > 0.001 {
			t.Errorf("%s: fit = %.3f %q, want %.3f %q", name, got.Score, got.Contradiction, test.score, test.contradiction)
		}
	}
	if day := match.Fit(match.Facts{Titles: []string{"Harbour"}, Maker: "Nimbus", Date: "2024-03-05"}, match.Facts{Titles: []string{"Quiet Pier"}, Maker: "Nimbus", Date: "2024-03-05"}); day.Score < 0.95 {
		t.Errorf("the maker on that day = %.3f, want it placed by its day whatever the title", day.Score)
	}
	if longer := match.Fit(title("Lantern", ""), title("Lantern Keeper of the North", "")); longer.Score >= 0.75 {
		t.Errorf("a longer title = %.3f, want under the floor", longer.Score)
	}
}

func TestFitSaysWhatItCompared(t *testing.T) {
	fit := match.Fit(match.Facts{Titles: []string{"Blue Harbor"}, Date: "1999"}, match.Facts{Titles: []string{"Blue Harbor"}, Date: "2004"})
	var got []string
	for _, share := range fit.Shares {
		got = append(got, fmt.Sprintf("%s %.1f", share.Kind, share.Agreement))
	}
	if want := []string{"title 1.0", "date 0.0"}; !slices.Equal(got, want) {
		t.Fatalf("compared = %q, want %q", got, want)
	}
}

func TestFit_QualityWordsAreNotSharedTitleWords(t *testing.T) {
	claim := match.Facts{Titles: []string{"Harbour Singer The Farewell Season 1080p HDTV x264"}}
	with := match.Fit(claim, match.Facts{Titles: []string{"Quite Another Thing 1080P - Bo Singer"}})
	without := match.Fit(match.Facts{Titles: []string{"Harbour Singer The Farewell Season"}}, match.Facts{Titles: []string{"Quite Another Thing - Bo Singer"}})
	if with.Score != without.Score {
		t.Errorf("score with quality words %v, without %v", with.Score, without.Score)
	}
}
