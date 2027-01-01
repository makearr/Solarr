package comic

import (
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/parsecomic"
	"github.com/makearr/Solarr/internal/metadata/gcd"
)

func TestAFilesShapePicksBetweenSeriesOfOneName(t *testing.T) {
	series := func(id, shape string) Candidate {
		return Candidate{Provider: ProviderGCD, ID: id, Title: "Night Harbor", Publisher: "Acme", Year: 2003, Count: 20, Shape: shape, IDs: map[string]string{ProviderGCD: id}}
	}
	issues, books := series("1", shapeOf("was ongoing series", "saddle-stitched")), series("2", shapeOf("Collected Editions", "softcover"))
	both := []Candidate{books, issues}
	for _, tc := range []struct {
		file  string
		found []Candidate
		want  string
		sure  bool
	}{
		{file: "Night Harbor 001 (2003).cbz", found: both, want: "1", sure: true},
		{file: "Night Harbor v01 (2003).cbz", found: both, want: "2", sure: true},
		{file: "Night Harbor 001 (2003) (TPB).cbz", found: both, want: "2", sure: true},
		{file: "Night Harbor (2003).cbz", found: both, want: "2"},
		{file: "Night Harbor 001 (2003).cbz", found: []Candidate{books}, want: "2", sure: true},
		{file: "Night Harbor 001 (2003).cbz", found: []Candidate{books, series("3", shapeOf("", "squarebound"))}, want: "3", sure: true},
	} {
		ev := EvidenceOf(nil, parsecomic.Parse(tc.file))
		got, confidence, ok := pick(tc.found, ev, nil)
		if !ok || got.ID != tc.want || (confidence >= 0.9) != tc.sure {
			t.Errorf("%s: picked %s at %.2f, want %s, sure %v (evidence %+v)", tc.file, got.ID, confidence, tc.want, tc.sure, ev)
		}
	}
}

func TestAVolumeNumberMeetsTheBookOfACollectedSeries(t *testing.T) {
	var asked []int
	service := serviceOn(comicStore(t), Sources{GCD: fakeGCD{
		series: gcd.Series{ID: 7, Name: "Night Harbor", YearBegan: 2004, Format: "Collected Editions", Binding: "softcover"},
		issues: [][]gcd.Issue{{{ID: 1, Number: "1", Title: "Family Ties"}, {ID: 2, Number: "1", Title: "Family Ties"}, {ID: 3, Number: "2", Title: "Low Tide"}}},
		asked:  &asked,
	}})
	service.ProvidersOf = func(int64) []string { return []string{settings.ComicSourceGCD} }
	added, err := service.Add(t.Context(), AddRequest{IDs: map[string]string{ProviderGCD: "7"}, CategoryID: 1, ProfileID: 1})
	if err != nil {
		t.Fatal(err)
	}
	detail, err := service.Reader.GetOf(t.Context(), MediaType, 1, added.WorkID, service.Clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	var refs []string
	for _, part := range detail.Episodes {
		refs = append(refs, part.MediaRef)
	}
	keys := service.collectedParts(t.Context(), 1, added.WorkID, []parsecomic.Claim{parsecomic.Parse("Night Harbor v02.cbz")})
	if want := []string{"issue:1", "issue:2"}; !slices.Equal(refs, want) || !slices.Equal(keys, []library.PartKey{{MediaRef: "issue:2"}}) {
		t.Fatalf("parts = %v, v02 = %v", refs, keys)
	}
}
