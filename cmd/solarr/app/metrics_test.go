package app

import (
	"reflect"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/statistics"
	"github.com/makearr/Solarr/internal/platform/measure"
)

func TestDiskGroupFiguresAddUpTheFoldersOfOneDisk(t *testing.T) {
	var figures diskGroupFigures
	figures.add(measure.Stat{OpsPerMin: 10, BytesPerSec: 100, Degradation: 1.5, Recent: 10 * time.Millisecond})
	figures.add(measure.Stat{OpsPerMin: 5, BytesPerSec: 50, Degradation: 3, Recent: 30 * time.Millisecond})
	figures.add(measure.Stat{OpsPerMin: 1})
	if figures.calls != 16 || figures.bytesPerSec != 150 || figures.degradation != 3 || figures.meanLatencyMs() != 20 {
		t.Errorf("figures = %+v, latency %v; want 16 calls, 150 B/s, worst degradation 3, mean 20 ms of the timed folders", figures, figures.meanLatencyMs())
	}
}

func TestLookupSamples_AreTheChangeSinceTheLastMinute(t *testing.T) {
	seen := map[string][2]int64{}
	lookupSamples(seen, "images", 10, 10)
	got := lookupSamples(seen, "images", 13, 11)
	want := []statistics.MetricSample{
		{Series: "cache.hits_per_min", Scope: "images", Value: 3},
		{Series: "cache.misses_per_min", Scope: "images", Value: 1},
		{Series: "cache.hit_percent", Scope: "images", Value: 75},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("samples = %+v, want %+v", got, want)
	}
	if quiet := lookupSamples(seen, "images", 13, 11); len(quiet) != 2 {
		t.Errorf("a minute with no lookups records %+v, want the two counts and no ratio", quiet)
	}
}
