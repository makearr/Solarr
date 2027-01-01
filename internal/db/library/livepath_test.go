package library_test

import (
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
)

// A file known under several paths is shown by one that is there, not by the one it was first found at.
func TestAFileIsShownByAPathThatExists(t *testing.T) {
	opened, _ := newLibrary(t)
	series := library.NewSeries(opened)
	write := sampleSeries()
	write.Parts = []library.SeriesPartWrite{{MediaRef: "s01:e01", SortKey: "s01:e01", MonitoredIfNew: true}}
	result, err := series.Upsert(t.Context(), seriesAt, write)
	if err != nil {
		t.Fatal(err)
	}
	_, err = library.NewDesired(opened).EnsureSeasonItem(t.Context(), library.SeasonRequest{WorkID: result.WorkID, MediaRef: "s01", CategoryID: 1, ProfileID: 1, Monitored: true})
	if err != nil {
		t.Fatal(err)
	}
	physical := library.NewPhysical(opened)
	const old, moved = "Show/Season 1/old name.mkv", "Show/Season 1/new name.mkv"
	var object int64
	for _, rel := range []string{old, moved} {
		registered, err := physical.RegisterBatch(t.Context(), 1, []library.PhysicalFile{{RelPath: rel, SizeBytes: 10, QuickHash: "same bytes", FirstSeenAt: seriesAt}})
		if err != nil {
			t.Fatal(err)
		}
		object = registered[0].MediaObjectID
	}
	if _, err := series.AttachFiles(t.Context(), seriesAt, result.WorkID, 1, []library.SeriesFileLink{{MediaObjectID: object, Parts: []library.PartKey{{MediaRef: "s01:e01"}}}}); err != nil {
		t.Fatal(err)
	}
	// Only the second path is seen by the next full sweep.
	later := seriesAt.Add(time.Hour)
	if _, err := physical.RegisterBatch(t.Context(), 1, []library.PhysicalFile{{RelPath: moved, SizeBytes: 10, QuickHash: "same bytes", FirstSeenAt: later}}); err != nil {
		t.Fatal(err)
	}
	if marked, err := physical.MarkMissing(t.Context(), 1, later); err != nil || marked != 1 {
		t.Fatalf("marked %d, %v; want the old path", marked, err)
	}

	paths, err := physical.PathsForObject(t.Context(), object)
	if err != nil || len(paths) != 2 || paths[0].RelPath != moved {
		t.Errorf("paths = %+v, %v; want the one that is there first", paths, err)
	}
	got, err := library.NewSeriesReader(opened).GetOf(t.Context(), write.Work.MediaType, 1, result.WorkID, later)
	if err != nil {
		t.Fatal(err)
	}
	shown := map[string]string{}
	for _, part := range got.Episodes {
		if part.File != nil {
			shown[part.MediaRef] = part.File.RelPath
		}
	}
	if shown["s01:e01"] != moved {
		t.Errorf("the series page shows %q, want %q", shown["s01:e01"], moved)
	}
	detail, err := library.NewWorks(opened).Detail(t.Context(), result.WorkID)
	if err != nil {
		t.Fatal(err)
	}
	found := ""
	for _, part := range detail.Parts {
		if part.Part.MediaRef == "s01:e01" && part.File != nil {
			found = part.File.RelPath
		}
	}
	if found != moved {
		t.Errorf("the work page shows %q, want %q", found, moved)
	}
}
