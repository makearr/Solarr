package tv

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
)

type threeEpisodes struct{ RenameSeries }

func (threeEpisodes) GetOf(context.Context, string, int64, int64, time.Time) (library.SeriesDetailRow, error) {
	return library.SeriesDetailRow{Episodes: []library.SeriesEpisode{
		{Season: 1, Number: 1, MediaRef: "s01:e01", Title: "One"}, {Season: 1, Number: 2, MediaRef: "s01:e02", Title: "Two"},
		{Season: 1, Number: 3, MediaRef: "s01:e03", Title: "Three"},
	}}, nil
}

// Two episodes trading places must not move twice, and one set aside has no name to take.
func TestTheSeriesAsItWillBeNumbered(t *testing.T) {
	series := renumberedSeries{RenameSeries: threeEpisodes{}, refs: map[string]string{
		"s01:e01": "s01:e02", "s01:e02": "s01:e01", "s01:e03": library.UnplacedRef + "9",
	}}
	got, err := series.GetOf(t.Context(), MediaType, 1, 1, time.Time{})
	want := []library.SeriesEpisode{{Season: 1, Number: 2, MediaRef: "s01:e02", Title: "One"}, {Season: 1, Number: 1, MediaRef: "s01:e01", Title: "Two"}}
	if err != nil || !reflect.DeepEqual(got.Episodes, want) {
		t.Errorf("episodes = %+v, %v; want %+v", got.Episodes, err, want)
	}
}
