package comic

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/gcd"
	"github.com/makearr/Solarr/internal/platform/clock"
)

type namedPublisher string

func (n namedPublisher) Get(context.Context, int64, []int64) (library.OrganisationProfile, error) {
	return library.OrganisationProfile{Name: string(n)}, nil
}

// weeksAsked remembers which weeks were read and answers the same releases for each.
type weeksAsked struct {
	weeks    []int
	releases []gcd.Release
}

func (s *weeksAsked) Releases(_ context.Context, _, week int) ([]gcd.Release, error) {
	s.weeks = append(s.weeks, week)
	return s.releases, nil
}

func TestAPublishersFollowTakesFirstIssuesOfItAndItsImprintsSinceItBegan(t *testing.T) {
	opened := comicStore(t)
	if err := library.NewListAliases(opened).Replace(t.Context(), 1, 0, []library.ListAlias{
		{MediaType: "comic", Entity: "publisher", Name: "Acme Comics", Alias: "Acme Noir", Kind: library.ListedImprint, Confidence: 1},
	}); err != nil {
		t.Fatal(err)
	}
	source := &weeksAsked{releases: []gcd.Release{
		{SeriesID: 1, SeriesName: "Harbour Lights", Number: "1", OnSale: "2027-03-10", Publisher: "Acme Worldwide Inc."},
		{SeriesID: 2, SeriesName: "Salt Road", Number: "1", OnSale: "2027-03-10", Publisher: "Acme Comics", Brands: []string{"Acme Noir [bullet]"}},
		{SeriesID: 3, SeriesName: "Long Runner", Number: "7", OnSale: "2027-03-10", Publisher: "Acme Comics"},
		{SeriesID: 4, SeriesName: "Elsewhere", Number: "1", OnSale: "2027-03-10", Publisher: "Northlight"},
	}}
	now := time.Date(2027, time.March, 10, 0, 0, 0, 0, time.UTC)
	fake := clock.NewFake(now)
	following := Following{Catalog: Catalog{Service: serviceOn(opened, Sources{})}, Organisations: namedPublisher("Acme"), Weekly: &Weekly{Source: source, Clock: fake}}
	titles := func(follow media.Follow) []string {
		follow.SubjectType = "organisation"
		found, err := following.FollowCandidates(t.Context(), follow)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, candidate := range found {
			out = append(out, candidate.Title)
		}
		return out
	}
	if got := titles(media.Follow{CreatedAt: now.Unix()}); !slices.Equal(got, []string{"Harbour Lights", "Salt Road"}) {
		t.Errorf("followed = %q", got)
	}
	// From the week ahead back to the one a week before the follow.
	if !slices.Equal(source.weeks, []int{11, 10, 9}) {
		t.Errorf("weeks = %v", source.weeks)
	}
	if got := titles(media.Follow{CreatedAt: now.Unix(), FiltersJSON: `{"imprints":"leave_out"}`}); !slices.Equal(got, []string{"Harbour Lights"}) {
		t.Errorf("without imprints = %q", got)
	}
	source.weeks = nil
	fake.Advance(13 * time.Hour)
	titles(media.Follow{CreatedAt: now.Unix(), BackCatalogue: true})
	if len(source.weeks) != followWeeks+2 {
		t.Errorf("back catalogue read %v", source.weeks)
	}
}
