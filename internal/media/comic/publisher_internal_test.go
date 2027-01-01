package comic

import (
	"context"
	"math"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/metadata/comicvine"
)

func TestAPublisherAgreesByItsShortNameAndItsImprintButNotASiblingImprint(t *testing.T) {
	candidate := func(publisher string, parents ...string) Candidate {
		c := Candidate{Publisher: publisher, house: house{names: houseKeys(publisher)}}
		for _, parent := range parents {
			c.house.parents = append(c.house.parents, houseKeys(parent)...)
		}
		return c
	}
	noir := candidate("Acme Noir", "Acme Comics")
	for name, test := range map[string]struct {
		ev   Evidence
		c    Candidate
		want bool
	}{
		"closing word":             {Evidence{Publisher: "Acme"}, Candidate{Publisher: "Acme Comics"}, true},
		"another house":            {Evidence{Publisher: "Northlight"}, Candidate{Publisher: "Acme Comics"}, false},
		"the parent of an imprint": {Evidence{Publisher: "Acme"}, noir, true},
		"imprint beside publisher": {Evidence{Publisher: "Northlight", Imprint: "Acme Noir"}, noir, true},
		"a sibling imprint":        {Evidence{Publisher: "Acme Dawn", house: house{names: houseKeys("Acme Dawn"), parents: houseKeys("Acme Comics")}}, noir, false},
		"nothing said":             {Evidence{}, Candidate{Publisher: "Acme Comics"}, false},
	} {
		if got := test.ev.publisherAgrees(test.c); got != test.want {
			t.Errorf("%s: agrees = %v, want %v", name, got, test.want)
		}
	}
}

func TestAShortPublisherNameLiftsThePick(t *testing.T) {
	found := []Candidate{{Provider: ProviderComicVine, ID: "1", Title: "Harbour Lights", Publisher: "Acme Comics"}}
	_, confidence, ok := pick(found, Evidence{Series: "Harbour Lights", Publisher: "Acme"}, nil)
	if !ok || math.Abs(confidence-titleOnlyConfidence-publisherBonus) > 1e-9 {
		t.Fatalf("confidence = %v", confidence)
	}
}

type imprinted struct{ fakeComicVine }

func (imprinted) SearchSeries(context.Context, string, int) ([]comicvine.Series, error) {
	return []comicvine.Series{{ID: 1, Name: "Harbour Lights", Publisher: "Acme Noir", StartYear: 2019}}, nil
}

func TestResolveReadsTheListsImprintsBeforeItPicks(t *testing.T) {
	opened := comicStore(t)
	if err := library.NewListAliases(opened).Replace(t.Context(), 1, 0, []library.ListAlias{
		{MediaType: "comic", Entity: "publisher", Name: "Acme Comics", Alias: "Acme Noir", Kind: library.ListedImprint, Confidence: 1},
	}); err != nil {
		t.Fatal(err)
	}
	resolver := Resolver{Service: serviceOn(opened, Sources{ComicVine: imprinted{}}), Categories: inLibrary{}, DefaultProfileID: 1,
		Threshold: func() float64 { return titleOnlyConfidence + publisherBonus/2 }}
	for publisher, placed := range map[string]bool{"Northlight": false, "Acme": true} {
		id, external, _, _ := resolver.Resolve(t.Context(), 3, Evidence{Series: "Harbour Lights", Publisher: publisher})
		if (id != 0 || external != nil) != placed {
			t.Errorf("%s: placed = %v, want %v", publisher, id != 0 || external != nil, placed)
		}
	}
}

func TestAFolderOrBracketWordNarrowsSeriesOfOneTitleAndNeverExcludesTheOnlyOne(t *testing.T) {
	series := func(id, publisher string) Candidate {
		return Candidate{Provider: ProviderComicVine, ID: id, Title: "Harbour Lights", Year: 2019, Publisher: publisher}
	}
	both := []Candidate{series("1", "Northlight"), series("2", "Acme Comics")}
	for name, test := range map[string]struct {
		rel    string
		found  []Candidate
		want   string
		commit bool
	}{
		"publisher folder":       {"Acme/Harbour Lights (2019)/Harbour Lights 001.cbz", both, "2", true},
		"bracket word":           {"Harbour Lights (2019)/Harbour Lights 001 (Acme Comics).cbz", both, "2", true},
		"nothing said":           {"Harbour Lights (2019)/Harbour Lights 001.cbz", both, "1", false},
		"a word none carries":    {"Northwind/Harbour Lights (2019)/Harbour Lights 001.cbz", both, "1", false},
		"wrong word, one series": {"Northlight/Harbour Lights (2019)/Harbour Lights 001.cbz", both[1:], "2", true},
	} {
		picked, confidence, ok := pick(test.found, evidenceOfPath(test.rel, Facts{}), nil)
		if !ok || picked.ID != test.want || (confidence >= titleOnlyConfidence) != test.commit {
			t.Errorf("%s: picked %s at %v, want %s", name, picked.ID, confidence, test.want)
		}
	}
}
