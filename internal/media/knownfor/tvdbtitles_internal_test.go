package knownfor

import (
	"context"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/tmdb"
	"github.com/makearr/Solarr/internal/metadata/tvdb"
)

type fakeCredits []tvdb.PersonCredit

func (f fakeCredits) PersonCredits(context.Context, tvdb.PersonRef) ([]tvdb.PersonCredit, error) {
	return f, nil
}

func TestTheTVDBsSeriesJoinTMDBsOnlyWhereTMDBLacksThemAndTheLibraryDoesNotHoldThem(t *testing.T) {
	profiling := Profiling{Reader: library.NewSeriesReader(openLibrary(t)), TVDB: fakeCredits{
		{SeriesID: 1, Title: "Listed At Both", Year: 2010, Role: "Actor"},
		{SeriesID: 2, Title: "Only At TheTVDB", Year: 2012, Role: "Guest Star"},
		{SeriesID: 2, Title: "Only At TheTVDB", Year: 2012, Role: "Director"},
	}}
	tvYears := map[string][]int64{titleKey("Listed At Both"): {2011}}
	got := profiling.tvdbTitles(t.Context(), tmdb.Person{}, tvYears, nil)
	want := []media.KnownFor{{Provider: "tvdb", ExternalID: "2", Kind: "tv", Title: "Only At TheTVDB", Year: 2012, Role: "Guest Star"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("titles = %+v, want %+v", got, want)
	}
}
