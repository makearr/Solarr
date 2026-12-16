package arrimport_test

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/importing/arrimport"
)

func TestSonarrReadsASeriesTagsAndTheLabelsTheyStandFor(t *testing.T) {
	transport := &recordingTransport{responses: map[string]string{
		"/api/v3/series": `[{"id":4,"title":"Example Show","tvdbId":77,"monitored":true,"tags":[1,3]}]`,
		"/api/v3/tag":    `[{"id":1,"label":"weekend"},{"id":3,"label":"kids"}]`,
	}, puts: map[string]string{}}
	client := arrimport.NewLidarrClient(newTestClient(t, transport), "http://sonarr.local", "key").Sonarr()
	series, err := client.Series(t.Context())
	if err != nil || len(series) != 1 || !reflect.DeepEqual(series[0].Tags, []int64{1, 3}) {
		t.Fatalf("series = %+v, %v", series, err)
	}
	tags, err := client.Tags(t.Context())
	if want := []arrimport.SonarrTag{{ID: 1, Label: "weekend"}, {ID: 3, Label: "kids"}}; err != nil || !reflect.DeepEqual(tags, want) {
		t.Errorf("tags = %+v, %v; want %+v", tags, err, want)
	}
}
