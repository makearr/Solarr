package library_test

import (
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

func TestPublisherKinReadsTheListsShortNamesAndImprints(t *testing.T) {
	opened, _ := newLibrary(t)
	entry := func(name, alias, kind string) library.ListAlias {
		return library.ListAlias{MediaType: "comic", Entity: "publisher", Name: name, Alias: alias, Kind: kind, Confidence: 1}
	}
	if err := library.NewListAliases(opened).Replace(t.Context(), 1, 0, []library.ListAlias{
		entry("Acme Comics", "ACM", "alias"), entry("Acme Comics", "Noir Room", library.ListedImprint),
	}); err != nil {
		t.Fatal(err)
	}
	reader := library.NewSeriesReader(opened)
	for name, want := range map[string][2][]string{
		"ACM":         {{"Acme Comics"}, nil},
		"Noir Room":   {nil, {"Acme Comics", "ACM"}},
		"Acme Comics": {{"ACM"}, nil},
	} {
		same, parents, err := reader.PublisherKin(t.Context(), name)
		if err != nil || !slices.Equal(same, want[0]) || !slices.Equal(parents, want[1]) {
			t.Errorf("%s = %v, %v, %v; want %v", name, same, parents, err, want)
		}
	}
}
