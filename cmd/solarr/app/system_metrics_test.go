package app

import (
	"reflect"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/statistics"
	"github.com/makearr/Solarr/internal/jobs"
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

func TestArtworkJobsAfter_AskForEveryHeldTypeExceptMusicAfterIdentifyingWork(t *testing.T) {
	held := []string{"tv", "music", "movie"}
	ownsMusic := func(mediaType string) bool { return mediaType == "music" }
	if got := artworkJobsAfter(jobs.PoolScan, "scan.root", held, ownsMusic); !reflect.DeepEqual(got, []jobs.Type{"tv.artwork", "movie.artwork"}) {
		t.Errorf("after a scan = %v, want the tv and movie sweeps", got)
	}
	if got := artworkJobsAfter(jobs.PoolMetadata, "tv.artwork", held, ownsMusic); !reflect.DeepEqual(got, []jobs.Type(nil)) {
		t.Errorf("after a sweep = %v, want nothing, or sweeps would queue each other", got)
	}
	if got := artworkJobsAfter(jobs.PoolTranscode, "transcode.run", held, ownsMusic); got != nil {
		t.Errorf("after a conversion = %v, want nothing", got)
	}
}

func TestTranscodeSamples_SumKindsPerLibraryAndKeepTheOverallTotal(t *testing.T) {
	perLibrary := []statistics.TranscodeTotal{
		{CategoryID: 2, Kind: "video", Files: 3, OriginalBytes: 900, ResultBytes: 400, EncodeSeconds: 60},
		{CategoryID: 2, Kind: "audio", Files: 1, OriginalBytes: 100, ResultBytes: 50, EncodeSeconds: 5},
	}
	all := statistics.TranscodeTotal{Files: 4, OriginalBytes: 1000, ResultBytes: 450, EncodeSeconds: 65}
	got := transcodeSamples(perLibrary, all)
	want := []statistics.MetricSample{
		{Series: "transcode.files", Scope: "", Value: 4}, {Series: "transcode.saved_bytes", Scope: "", Value: 550}, {Series: "transcode.encode_seconds", Scope: "", Value: 65},
		{Series: "transcode.files", Scope: "2", Value: 4}, {Series: "transcode.saved_bytes", Scope: "2", Value: 550}, {Series: "transcode.encode_seconds", Scope: "2", Value: 65},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("samples = %+v, want %+v", got, want)
	}
}
