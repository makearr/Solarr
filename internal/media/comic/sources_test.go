package comic

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/metadata/gcd"
)

type fakeGCD struct {
	series gcd.Series
	issues [][]gcd.Issue
	asked  *[]int
}

func (fakeGCD) SearchSeries(context.Context, string, int) ([]gcd.Series, bool, error) {
	return nil, false, nil
}
func (fakeGCD) RankedSeries(context.Context, string, int) ([]gcd.Series, bool, error) {
	return nil, false, gcd.ErrSpent
}
func (fakeGCD) Issue(context.Context, int) (gcd.Issue, error)     { return gcd.Issue{}, gcd.ErrNotFound }
func (f fakeGCD) Series(context.Context, int) (gcd.Series, error) { return f.series, nil }
func (f fakeGCD) Issues(_ context.Context, _, page int) ([]gcd.Issue, bool, error) {
	*f.asked = append(*f.asked, page)
	return f.issues[page-1], page < len(f.issues), nil
}

func TestAGCDOnlySeriesGetsItsIssuesWithoutVariantsAndWithTidyDates(t *testing.T) {
	var asked []int
	source := Sources{GCD: fakeGCD{
		series: gcd.Series{ID: 7, Name: "Lantern Wardens", Publisher: "Acme Press", YearBegan: 1963},
		issues: [][]gcd.Issue{
			{{ID: 1, Number: "1", Title: "Pilot", KeyDate: "1963-03-00", OnSaleDate: "1963-02-14", Pages: 32}, {ID: 2, Number: "1", VariantOfID: 1}},
			{{ID: 3, Number: "2 Annual", KeyDate: "1964-00-00"}},
		},
		asked: &asked,
	}}
	series := &Series{IDs: map[string]string{ProviderGCD: "7"}}
	source.askGCD(t.Context(), series, Hint{})
	want := []Part{
		{Kind: PartIssue, Number: "1", Title: "Pilot", CoverDate: "1963-03", Store: "1963-02-14", Pages: 32, IDs: map[string]string{ProviderGCD: "1"}},
		{Kind: PartAnnual, Number: "2 Annual", CoverDate: "1964", IDs: map[string]string{ProviderGCD: "3"}},
	}
	if !reflect.DeepEqual(series.Parts, want) {
		t.Fatalf("parts = %+v\nwant %+v", series.Parts, want)
	}
	if series.Publisher != "Acme Press" || series.Overview != "" {
		t.Errorf("publisher %q, overview %q", series.Publisher, series.Overview)
	}
	// Another source's list is never replaced by GCD's.
	other := &Series{IDs: map[string]string{ProviderGCD: "7"}, Parts: []Part{{Kind: PartIssue, Number: "9"}}}
	asked = nil
	source.askGCD(t.Context(), other, Hint{})
	if len(asked) != 0 {
		t.Fatalf("issues read although a list was held: %v", asked)
	}
}

// pagedGCD lists a name search over several pages and records which pages were read.
type pagedGCD struct {
	pages [][]gcd.Series
	read  *[]int
}

func (p pagedGCD) SearchSeries(_ context.Context, _ string, page int) ([]gcd.Series, bool, error) {
	*p.read = append(*p.read, page)
	if page > len(p.pages) {
		return nil, false, nil
	}
	return p.pages[page-1], page < len(p.pages), nil
}
func (pagedGCD) RankedSeries(context.Context, string, int) ([]gcd.Series, bool, error) {
	return nil, false, gcd.ErrSpent
}
func (pagedGCD) Issue(context.Context, int) (gcd.Issue, error) { return gcd.Issue{}, gcd.ErrNotFound }
func (p pagedGCD) Series(_ context.Context, id int) (gcd.Series, error) {
	return gcd.Series{ID: id, Name: "Wanted Tales", YearBegan: 1990}, nil
}
func (p pagedGCD) Issues(context.Context, int, int) ([]gcd.Issue, bool, error) {
	return nil, false, nil
}

func TestAGCDNameSearchReadsLaterPagesUntilTheSeriesIsFound(t *testing.T) {
	var read []int
	source := Sources{GCD: pagedGCD{read: &read, pages: [][]gcd.Series{
		{{ID: 1, Name: "Wanted Tales Annual", YearBegan: 1990}},
		{{ID: 2, Name: "Wanted Tales", YearBegan: 1990}},
		{{ID: 3, Name: "Wanted Tales", YearBegan: 1990}},
	}}}
	series := &Series{IDs: map[string]string{}}
	source.askGCD(t.Context(), series, Hint{Title: "Wanted Tales", Year: 1990})
	if series.IDs[ProviderGCD] != "2" || !slices.Equal(read, []int{1, 2}) {
		t.Errorf("id %q after pages %v; want series 2 found on page 2 and page 3 never read", series.IDs[ProviderGCD], read)
	}
}

func TestAGCDNameSearchStopsAtThePageBound(t *testing.T) {
	var read []int
	pages := make([][]gcd.Series, 6)
	for i := range pages {
		pages[i] = []gcd.Series{{ID: i + 1, Name: "Other", YearBegan: 1990}}
	}
	found, err := (Sources{GCD: pagedGCD{read: &read, pages: pages}}).searchGCD(t.Context(), "x", func() func(gcd.Series) bool { return nil }, func(gcd.Series) bool { return false })
	if err != nil || len(found) != 3 || !slices.Equal(read, []int{1, 2, 3}) {
		t.Errorf("found %d, pages %v, error %v; want 3 results from pages 1 to 3", len(found), read, err)
	}
}

func TestAGCDSeriesIsFoundByAYearItWasPublishingIn(t *testing.T) {
	for name, tc := range map[string]struct {
		series gcd.Series
		year   int
		want   string
	}{
		"ongoing, later year":   {gcd.Series{ID: 4, Name: "Wanted Tales", YearBegan: 2020}, 2024, "4"},
		"ended before the year": {gcd.Series{ID: 4, Name: "Wanted Tales", YearBegan: 2010, YearEnded: 2015}, 2024, ""},
		"not begun yet":         {gcd.Series{ID: 4, Name: "Wanted Tales", YearBegan: 2030}, 2024, ""},
		"no year in the name":   {gcd.Series{ID: 4, Name: "Wanted Tales", YearBegan: 2030}, 0, "4"},
	} {
		var read []int
		source := Sources{GCD: pagedGCD{read: &read, pages: [][]gcd.Series{{tc.series}}}}
		series := &Series{IDs: map[string]string{}}
		source.askGCD(t.Context(), series, Hint{Title: "Wanted Tales", Year: tc.year})
		if series.IDs[ProviderGCD] != tc.want {
			t.Errorf("%s: id %q, want %q", name, series.IDs[ProviderGCD], tc.want)
		}
	}
}
