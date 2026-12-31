package music_test

import (
	"context"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// An album's discs staged under a number, with no artist or album in any name or tag, are matched to the item they were brought for.
func TestImporter_ImportBatch_FilesOfAKnownItemNeedNoNames(t *testing.T) {
	probes := map[string]mediatool.Probe{}
	unit := inspect.Unit{Directory: "."}
	for i, track := range traumaTracks {
		rel := fmt.Sprintf("CD%d/%02d.flac", 1+i/3, i+1)
		probes["/in/7/"+rel] = mediatool.Probe{Path: "/in/7/" + rel, Tags: mediatool.Tags{"title": track.title, "track": strconv.Itoa(i + 1)},
			Measured: mediatool.Measured{Duration: time.Duration(track.seconds) * time.Second}}
		unit.Media = append(unit.Media, inspect.File{RelPath: rel, Class: inspect.ClassMedia})
	}
	item := int64(7)
	var told batch.Wanted
	importer := music.NewImporter(music.ImporterConfig{
		Tool: fakeTagTool{byPath: probes}, Albums: compilationLookup("Kafu Hits", "Ixu Band", len(traumaTracks)), Committer: &matchedCommitter{},
		Provenance: func(_ context.Context, wanted batch.Wanted) ([]string, error) {
			told = wanted
			return []string{"rg-comp"}, nil
		},
	})
	result, err := importer.ImportBatch(t.Context(), batch.Request{
		SourcePath: "/in/7", Loose: true, ItemID: &item, CategoryID: 3, Units: []inspect.Unit{unit}, UnitIDs: []int64{9}, Threshold: 0.9,
	})
	if err != nil {
		t.Fatal(err)
	}
	if told.ItemID == nil || *told.ItemID != item {
		t.Errorf("provenance told %+v", told)
	}
	if got := result.Decisions[0]; got.Decision != library.UnitCommit || result.Placements[0] == nil {
		t.Errorf("decision %q %q", got.Decision, got.Reason)
	}
}
