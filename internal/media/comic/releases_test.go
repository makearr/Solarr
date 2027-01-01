package comic

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/gcd"
	"github.com/makearr/Solarr/internal/platform/clock"
)

type weekSource struct {
	releases []gcd.Release
	err      error
	asked    int
}

func (s *weekSource) Releases(context.Context, int, int) ([]gcd.Release, error) {
	s.asked++
	return s.releases, s.err
}

func TestAReleasesPublisherIsTheIndiciaNameWithoutItsLegalTailElseTheCoverMark(t *testing.T) {
	for _, test := range []struct {
		indicia, brand, want string
	}{
		{"Acme Worldwide Inc.", "Noir [in a box]", "Acme"},
		{"Acme Studios, LLC", "", "Acme Studios"},
		{"D.C. Northlight & Co., Ltd", "", "D.C. Northlight"},
		{"Northlight Publishing", "", "Northlight Publishing"},
		{"", "Noir [bullet]", "Noir"},
		{"", "", ""},
	} {
		release := gcd.Release{Publisher: test.indicia}
		if test.brand != "" {
			release.Brands = []string{test.brand}
		}
		if got := releasePublisher(release); got != test.want {
			t.Errorf("%q %q = %q, want %q", test.indicia, test.brand, got, test.want)
		}
	}
}

func TestAWeekIsAskedOnceWhileFreshAndTheLastListStandsInForAFailure(t *testing.T) {
	fake, source := clock.NewFakeAtEpoch(), &weekSource{releases: []gcd.Release{{SeriesID: 1}}}
	weekly := &Weekly{Source: source, Clock: fake}
	for range 2 {
		if got, err := weekly.Releases(t.Context(), 2027, 1); err != nil || len(got) != 1 {
			t.Fatal(got, err)
		}
	}
	if source.asked != 1 {
		t.Fatalf("asked %d times", source.asked)
	}
	fake.Advance(13 * time.Hour)
	source.err = gcd.ErrSpent
	if got, err := weekly.Releases(t.Context(), 2027, 1); err != nil || len(got) != 1 || source.asked != 2 {
		t.Fatal(got, err, source.asked)
	}
	if _, err := weekly.Releases(t.Context(), 2027, 2); !errors.Is(err, gcd.ErrSpent) {
		t.Fatalf("a week never read = %v", err)
	}
}

func TestAWeeksListGroupsAPublishersSpellingsAndMarksWhatIsHeld(t *testing.T) {
	opened := comicStore(t)
	var asked []int
	service := serviceOn(opened, Sources{GCD: fakeGCD{series: gcd.Series{ID: 600, Name: "Harbour Lights", Publisher: "Acme", YearBegan: 2027}, issues: [][]gcd.Issue{{}}, asked: &asked}})
	service.ProvidersOf = func(int64) []string { return []string{settings.ComicSourceGCD} }
	added, err := Catalog{Service: service, Categories: inLibrary{}, DefaultProfileID: 1}.AddWork(t.Context(), media.AddRequest{CategoryID: 1, Kind: AddKindSeries, Provider: ProviderGCD, ExternalID: "600"})
	if err != nil {
		t.Fatal(err)
	}
	source := &weekSource{releases: []gcd.Release{
		{SeriesID: 601, SeriesName: "Harbour Lights", Number: "1", OnSale: "2027-01-06", Brands: []string{"Acme [bullet]"}},
		{SeriesID: 600, SeriesName: "Harbour Lights", Number: "4", OnSale: "2027-01-06", Publisher: "Acme Comics"},
		{SeriesID: 600, SeriesName: "Harbour Lights", Number: "4", OnSale: "2027-01-06", Publisher: "Acme Comics"},
		{SeriesID: 602, SeriesName: "Salt Road", Number: "1", OnSale: "2027-01-06"},
	}}
	module := Module{Service: service, Weekly: &Weekly{Source: source, Clock: clock.NewFakeAtEpoch()}}
	got, err := module.ReleasesOfWeek(t.Context(), 1, 2027, 1)
	item := func(publisher, title, number, id string) media.ReleasedItem {
		return media.ReleasedItem{Publisher: publisher, Title: title, Number: number, Date: "2027-01-06", Kind: AddKindSeries, Provider: ProviderGCD, ExternalID: id}
	}
	held, other := item("Acme Comics", "Harbour Lights", "4", "600"), item("Acme Comics", "Harbour Lights", "1", "601")
	held.WorkID, other.SameName = added.WorkID, true
	want := media.ReleaseWeek{Source: "comics.org", Items: []media.ReleasedItem{other, held, item("", "Salt Road", "1", "602")}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("week = %+v, %v", got, err)
	}
}
