package comic

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/metadata/gcd"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

// twoSearches answers the plain and the ranked name search and records what was asked.
type twoSearches struct {
	GCDSource
	plain, ranked [][]gcd.Series
	refuse        error
	asked         *[]string
}

func nthPage(pages [][]gcd.Series, page int) ([]gcd.Series, bool) {
	if page > len(pages) {
		return nil, false
	}
	return pages[page-1], page < len(pages)
}

func (t twoSearches) SearchSeries(_ context.Context, _ string, at int) ([]gcd.Series, bool, error) {
	*t.asked = append(*t.asked, "plain")
	found, more := nthPage(t.plain, at)
	return found, more, nil
}

func (t twoSearches) RankedSeries(_ context.Context, _ string, at int) ([]gcd.Series, bool, error) {
	*t.asked = append(*t.asked, "ranked")
	if t.refuse != nil {
		return nil, false, t.refuse
	}
	found, more := nthPage(t.ranked, at)
	return found, more, nil
}

func named(id int, name string) gcd.Series { return gcd.Series{ID: id, Name: name, YearBegan: 1990} }

func TestWhichGCDSearchAnswers(t *testing.T) {
	exact, long, other := named(1, "Lantern"), named(2, "A Lantern Story"), named(3, "Green Lantern")
	endless := [][]gcd.Series{{long}, {other}, {other}, {other}}
	for name, tc := range map[string]struct {
		person        bool
		refuse        error
		plain, ranked [][]gcd.Series
		asked         []string
		titles        []string
	}{
		"a person asks the ranked one":    {person: true, ranked: [][]gcd.Series{{exact}}, asked: []string{"ranked"}, titles: []string{"Lantern"}},
		"refused, the plain one answers":  {person: true, refuse: gcd.ErrSpent, plain: [][]gcd.Series{{long}}, asked: []string{"ranked", "plain"}, titles: []string{"A Lantern Story"}},
		"a scan reads the plain one":      {plain: [][]gcd.Series{{long}}, asked: []string{"plain"}, titles: []string{"A Lantern Story"}},
		"cut off with the name":           {plain: [][]gcd.Series{{long}, {long}, {exact}, {other}}, asked: []string{"plain", "plain", "plain"}, titles: []string{"A Lantern Story", "Lantern"}},
		"cut off without the name":        {plain: endless, ranked: [][]gcd.Series{{exact}, {exact}}, asked: []string{"plain", "plain", "plain", "ranked"}, titles: []string{"Lantern", "A Lantern Story", "Green Lantern"}},
		"cut off and nothing ranked left": {plain: endless, refuse: gcd.ErrSpent, asked: []string{"plain", "plain", "plain", "ranked"}, titles: []string{"A Lantern Story", "Green Lantern"}},
	} {
		var asked []string
		service := Service{
			Sources:     Sources{GCD: twoSearches{plain: tc.plain, ranked: tc.ranked, refuse: tc.refuse, asked: &asked}},
			ProvidersOf: func(int64) []string { return []string{settings.ComicSourceGCD} },
		}
		ctx := t.Context()
		if tc.person {
			ctx = httpx.WithPriority(ctx, httpx.PriorityUser)
		}
		found, err := service.Search(ctx, 1, "Lantern", 0)
		var titles []string
		for _, one := range found {
			if !slices.Contains(titles, one.Title) {
				titles = append(titles, one.Title)
			}
		}
		if err != nil || !slices.Equal(asked, tc.asked) || !slices.Equal(titles, tc.titles) {
			t.Errorf("%s: asked %q, found %q, %v; want %q and %q", name, asked, titles, err, tc.asked, tc.titles)
		}
	}
}

// singly has no bulk requests left after bulk pages: issues are read one by one.
type singly struct {
	GCDSource
	bulk  [][]gcd.Issue
	asked *[]int
}

func (s singly) Issues(_ context.Context, _, at int) ([]gcd.Issue, bool, error) {
	if at > len(s.bulk) {
		return nil, false, gcd.ErrSpent
	}
	return s.bulk[at-1], true, nil
}

func (s singly) Issue(_ context.Context, id int) (gcd.Issue, error) {
	*s.asked = append(*s.asked, id)
	switch id {
	case 98:
		return gcd.Issue{}, gcd.ErrNotFound
	case 99:
		return gcd.Issue{}, errors.New("down")
	}
	return gcd.Issue{ID: id, Number: string(rune('0' + id%10))}, nil
}

func TestIssuesWithoutBulkRequestsAreReadOneByOne(t *testing.T) {
	var asked []int
	source := Sources{GCD: singly{asked: &asked, bulk: [][]gcd.Issue{{{ID: 1, Number: "1"}}}}}
	series := gcd.Series{ID: 7, Issues: []gcd.IssueRef{{ID: 11, Number: "1"}, {ID: 2, Number: "2"}, {ID: 3, Number: "3"}, {ID: 13, Number: "3"}, {ID: 98, Number: "5"}, {ID: 4}, {ID: 99, Number: "6"}, {ID: 7, Number: "7"}}}
	got := source.gcdIssues(t.Context(), series, map[string]bool{"issue:2": true})
	var numbers []string
	for _, part := range got {
		numbers = append(numbers, part.Number)
	}
	// 1 came in bulk, 2 is held, 13 is a variant of 3 and the source stops answering at 99.
	if !slices.Equal(asked, []int{3, 98, 4, 99}) || !reflect.DeepEqual(numbers, []string{"1", "3", "4"}) {
		t.Errorf("asked %v, parts %q", asked, numbers)
	}
}

func TestIssuesReadOneByOneAreBoundedAndALaterReadGoesOn(t *testing.T) {
	var asked []int
	series := gcd.Series{ID: 7}
	held := map[string]bool{}
	for id := range 100 {
		series.Issues = append(series.Issues, gcd.IssueRef{ID: 100 + id, Number: "n" + string(rune('A'+id/26)) + string(rune('A'+id%26))})
	}
	source := Sources{GCD: singly{asked: &asked}}
	source.gcdIssues(t.Context(), series, held)
	if len(asked) != maxGCDSingleIssues || asked[0] != 100 {
		t.Fatalf("asked %d issues from %d", len(asked), asked[0])
	}
	for _, ref := range series.Issues[:maxGCDSingleIssues] {
		held[Part{Kind: partKind(ref.Number), Number: ref.Number}.Ref()] = true
	}
	asked = nil
	source.gcdIssues(t.Context(), series, held)
	if len(asked) != 40 || asked[0] != 100+maxGCDSingleIssues {
		t.Errorf("a later read asked %d issues, first %v", len(asked), asked)
	}
}

// growing is a series only GCD knows, whose issues are read one by one.
type growing struct {
	singly
	series *gcd.Series
}

func (g growing) Series(context.Context, int) (gcd.Series, error) { return *g.series, nil }

func TestARefreshAsksOnlyTheIssuesTheLibraryLacks(t *testing.T) {
	var asked []int
	series := gcd.Series{ID: 7, Name: "Lantern Wardens", YearBegan: 1963, Issues: []gcd.IssueRef{{ID: 1, Number: "1"}}}
	service := comicService(t, Sources{GCD: growing{singly{asked: &asked}, &series}})
	service.ProvidersOf = func(int64) []string { return []string{settings.ComicSourceGCD} }
	added, err := service.Add(t.Context(), AddRequest{IDs: map[string]string{ProviderGCD: "7"}, CategoryID: 1, ProfileID: 1})
	if err != nil {
		t.Fatal(err)
	}
	series.Issues = append(series.Issues, gcd.IssueRef{ID: 2, Number: "2"})
	asked = nil
	if _, err := service.Refresh(t.Context(), 1, added.WorkID); err != nil {
		t.Fatal(err)
	}
	parts, err := service.Desired.AllParts(t.Context(), added.WorkID)
	if err != nil || len(parts) != 2 || !slices.Equal(asked, []int{2}) {
		t.Errorf("%d parts after asking %v, %v; want both after asking issue 2 only", len(parts), asked, err)
	}
}
