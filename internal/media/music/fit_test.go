package music_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/mediatool"

	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media/music"
)

func TestImporter_Fit(t *testing.T) {
	importer := music.NewImporter(music.ImporterConfig{})
	for name, tc := range map[string]struct {
		files []string
		want  float64
	}{
		"an album":                    {[]string{"A/01.flac", "A/02.mp3"}, batch.FitLikely},
		"an audiobook's own file":     {[]string{"B/book.m4b"}, batch.FitPossible},
		"a video among the sound":     {[]string{"A/01.flac", "A/clip.mkv"}, 0},
		"videos alone":                {[]string{"A/clip.mkv", "A/live.mp4"}, batch.FitFallback},
		"clips below the video floor": {[]string{"A/short.mkv"}, 0},
	} {
		unit := inspect.Unit{}
		for _, file := range tc.files {
			size := int64(inspect.VideoSizeFloorBytes)
			if file == "A/short.mkv" {
				size = 1 << 20
			}
			unit.Media = append(unit.Media, inspect.File{RelPath: file, SizeBytes: size})
		}
		if got := importer.Fit(unit); got != tc.want {
			t.Errorf("%s: fit %v, want %v", name, got, tc.want)
		}
	}
}

// recordingVideoCommitter stands in for the committer of a batch of video.
type recordingVideoCommitter struct {
	music.UnitCommitter
	units []inspect.Unit
}

func (r *recordingVideoCommitter) CommitVideoUnit(_ context.Context, _ string, unit inspect.Unit, _ []mediatool.Probe, _ []*music.VideoIdentity, _ int64, _ []string, _ string) (music.Placed, error) {
	r.units = append(r.units, unit)
	return music.Placed{WorkID: 42, WorkCreated: true}, nil
}

// A unit of video is never matched as an album: when no video is named it waits as a queued unit and is placed nowhere.
func TestImporter_ImportBatch_AVideoUnitIsHeldNotMatchedAsAnAlbum(t *testing.T) {
	committer := &recordingVideoCommitter{}
	importer := music.NewImporter(music.ImporterConfig{Tool: fakeTagTool{}, Committer: committer})
	unit := inspect.Unit{Directory: "Rel", Media: []inspect.File{{RelPath: "Rel/Katupoken - Sesoge.mkv", SizeBytes: 5}}}

	result, err := importer.ImportBatch(t.Context(), batch.Request{
		SourcePath: "/in", CategoryID: 3, Units: []inspect.Unit{unit}, UnitIDs: []int64{9}, Threshold: 0.9,
	})
	if err != nil {
		t.Fatalf("ImportBatch: %v", err)
	}
	wantDecision := library.UnitDecision{UnitID: 9, Decision: library.UnitQueue, Reason: music.ReasonVideoUnit}
	if !reflect.DeepEqual(result.Decisions, []library.UnitDecision{wantDecision}) {
		t.Errorf("decisions = %+v, want %+v", result.Decisions, wantDecision)
	}
	if len(committer.units) != 0 || result.Placements[0] != nil {
		t.Errorf("committed %d units, placements %+v; want nothing placed", len(committer.units), result.Placements)
	}
}

// A music library holds video only with its music videos switched on.
func TestImporter_HoldsVideoByTheLibrarysSwitch(t *testing.T) {
	importer := music.NewImporter(music.ImporterConfig{Categories: fakeCategories{
		1: settings.Category{ID: 1, MusicVideos: true}, 2: settings.Category{ID: 2},
	}})
	for id, want := range map[int64]bool{1: true, 2: false, 3: false} {
		if got := importer.HoldsVideo(id); got != want {
			t.Errorf("HoldsVideo(%d) = %t, want %t", id, got, want)
		}
	}
}
