package app

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/tmdb"
)

func TestTopBilledCast_TheFirstFiveByBillingOrder(t *testing.T) {
	cast := []tmdb.MovieCast{{ID: 6, Name: "F", Order: 5}, {ID: 2, Name: "B", Order: 1}, {ID: 1, Name: "A", Order: 0}, {ID: 3, Name: "C", Order: 2}, {ID: 4, Name: "D", Order: 3}, {ID: 5, Name: "E", Order: 4}}
	want := []media.Credit{
		{Provider: "tmdb", ExternalID: "1", Name: "A"}, {Provider: "tmdb", ExternalID: "2", Name: "B"}, {Provider: "tmdb", ExternalID: "3", Name: "C"},
		{Provider: "tmdb", ExternalID: "4", Name: "D"}, {Provider: "tmdb", ExternalID: "5", Name: "E"},
	}
	if got := topBilledCast(cast); !reflect.DeepEqual(got, want) {
		t.Errorf("credits = %+v, want %+v", got, want)
	}
}
