package musicbrainz_test

import (
	"context"
	"net/http"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
)

// directSeriesBody is the shape of a release group answered with inc=series-rels, names invented.
const directSeriesBody = `{
  "id": "f942644a-ab65-421d-88dd-560e55701a8d",
  "relations": [
    {"type": "part of", "target-type": "series", "direction": "forward", "attribute-values": {"number": "2"},
     "series": {"id": "652f7248-37db-4333-89fd-116e451d8685", "name": "Vexmoor Saga Scores", "type": "Release group series"}},
    {"type": "part of", "target-type": "series", "series": {"id": "", "name": "No id"}},
    {"type": "tribute", "target-type": "series", "series": {"id": "2238cf29-b17b-4c99-87e1-a6249a857033", "name": "Not a part"}}
  ]
}`

func TestDirect_ReleaseGroupSeriesKeepsOnlyThePartOfRelations(t *testing.T) {
	transport := &fakeTransport{responses: map[string]fakeResponse{
		"https://musicbrainz.invalid/release-group/" + okComputerRG + "?fmt=json&inc=series-rels": {status: http.StatusOK, body: directSeriesBody},
	}}
	source := musicbrainz.NewDirect(newTestClient(t, transport, musicbrainz.DirectName), "https://musicbrainz.invalid")
	lookup, ok := source.(musicbrainz.SeriesLookup)
	if !ok {
		t.Fatalf("%T does not implement SeriesLookup", source)
	}
	series, err := lookup.ReleaseGroupSeries(t.Context(), okComputerRG)
	if err != nil {
		t.Fatal(err)
	}
	want := []musicbrainz.Series{{MBID: "652f7248-37db-4333-89fd-116e451d8685", Name: "Vexmoor Saga Scores", Type: "Release group series"}}
	if !reflect.DeepEqual(series, want) {
		t.Errorf("series = %+v, want %+v", series, want)
	}
}

type fakeSeriesSource struct {
	fakeSource
	series      []musicbrainz.Series
	seriesCalls int
}

func (f *fakeSeriesSource) ReleaseGroupSeries(context.Context, string) ([]musicbrainz.Series, error) {
	f.seriesCalls++
	return f.series, nil
}

func TestProvider_ReleaseGroupSeriesAsksOnlyACapableSourceOnceAndSaysWhenCached(t *testing.T) {
	proxy := &fakeSource{name: "proxy"}
	direct := &fakeSeriesSource{fakeSource: fakeSource{name: "direct"}, series: []musicbrainz.Series{{MBID: "s1", Name: "Scores"}}}
	provider := newProvider(t, proxy, direct)
	first, cached, err := provider.ReleaseGroupSeries(t.Context(), musicbrainz.PriorityBackfill, "rg1")
	if err != nil || cached || !reflect.DeepEqual(first, direct.series) {
		t.Fatalf("first = %+v cached %v err %v, want the source's answer, not cached", first, cached, err)
	}
	second, cached, err := provider.ReleaseGroupSeries(t.Context(), musicbrainz.PriorityBackfill, "rg1")
	if err != nil || !cached || !reflect.DeepEqual(second, direct.series) {
		t.Errorf("second = %+v cached %v err %v, want the cached answer", second, cached, err)
	}
	if direct.seriesCalls != 1 || proxy.calls != 0 {
		t.Errorf("calls: direct %d proxy %d, want 1 and 0", direct.seriesCalls, proxy.calls)
	}
}

func TestProvider_ReleaseGroupSeriesErrsWhenNoSourceCanLookThemUp(t *testing.T) {
	provider := newProvider(t, &fakeSource{name: "proxy"})
	if _, _, err := provider.ReleaseGroupSeries(t.Context(), musicbrainz.PriorityBackfill, "rg1"); err == nil {
		t.Error("err = nil, want an error: no source can answer")
	}
}
