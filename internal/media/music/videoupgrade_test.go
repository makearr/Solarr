package music_test

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// videoUpgrade is a wanted music video in a library whose own cutoff judges sound, and what commits files for it.
type videoUpgrade struct {
	env       *searchTestEnv
	item      librarydb.DesiredItem
	committer music.Committer
	fsys      *fsx.Mem
}

func newVideoUpgrade(t *testing.T) videoUpgrade {
	t.Helper()
	env := newSearchTestEnv(t)
	item := env.wantVideo(t, "Nosi Zada", "Devokavur Song", 2019, true)
	if err := library.NewIdentity(env.library).LinkExternalIDIfFree(t.Context(), env.clock.Now(), item.WorkID, music.ProviderVideoRecording, "rec-1", 1); err != nil {
		t.Fatal(err)
	}
	if err := env.settings.SetCategoryQuality(t.Context(), item.CategoryID, []int64{item.ProfileID}, &item.ProfileID, nil); err != nil {
		t.Fatal(err)
	}
	if err := env.settings.SetCategoryQualityUpgrades(t.Context(), item.CategoryID, true); err != nil {
		t.Fatal(err)
	}
	fsys := fsx.NewMem(env.clock)
	for _, directory := range []string{commitSourceRoot, commitDestRoot} {
		if err := fsys.MkdirAll(directory, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	free := int64(1 << 30)
	return videoUpgrade{env: env, item: item, fsys: fsys, committer: music.NewCommitter(music.CommitterConfig{
		FS: fsys,
		Roots: &fakePlacementRoots{
			roots:         map[int64]settings.RootFolder{commitDestRootID: {ID: commitDestRootID, Path: commitDestRoot, Online: true, Writable: true, FreeBytes: &free, TotalBytes: &free}},
			categoryRoots: []settings.CategoryRoot{{CategoryID: item.CategoryID, RootFolderID: commitDestRootID, AcceptsNew: true}},
		},
		Affinity: newFakePlacementAffinity(), Physical: library.NewPhysical(env.library), Identity: library.NewIdentity(env.library),
		Desired: &env.desired, Categories: fakeCategories{item.CategoryID: {ID: item.CategoryID, MusicVideos: true}},
		Clock: env.clock, DefaultProfileID: item.ProfileID, Snapshot: env.settings.Snapshot,
		VideoReader: library.NewSeriesReader(env.library), Logger: slog.New(slog.DiscardHandler),
	})}
}

// commit places one file of the video at a resolution and has the probe measure it, answering its media object.
func (u videoUpgrade) commit(t *testing.T, folder, resolution string, width, height int) (int64, error) {
	t.Helper()
	rel := folder + "/clip.mkv"
	writeCommitSourceFile(t, u.fsys, rel, []byte(folder))
	unit := testUnit(folder, []inspect.File{{RelPath: rel, SizeBytes: int64(len(folder))}})
	probes := []mediatool.Probe{{
		Tags:     mediatool.Tags{"artist": "Nosi Zada", "title": "Devokavur Song"},
		Measured: mediatool.Measured{FormatName: "matroska", VideoCodec: "h264", Width: width, Height: height},
	}}
	named := &music.VideoIdentity{Provider: music.ProviderVideoRecording, ExternalID: "rec-1", Title: "Devokavur Song", Confidence: 1}
	placed, err := u.committer.CommitVideoUnit(t.Context(), commitSourceRoot, unit, probes, []*music.VideoIdentity{named}, u.item.CategoryID, nil, "Nosi.Zada-Devokavur.Song."+resolution)
	if err != nil {
		return 0, err
	}
	object := placed.MediaObjectIDs[0]
	if err := library.NewPhysical(u.env.library).RecordMeasured(t.Context(), object, library.AttributeClaim{Resolution: resolution, VideoCodec: "h264", Container: "mkv"},
		library.MeasuredScalars{Width: width, Height: height}, "", 1); err != nil {
		t.Fatal(err)
	}
	return object, nil
}

func (u videoUpgrade) check(t *testing.T, recycled *[]int64) string {
	t.Helper()
	job := music.CutoffJob{
		Desired: u.env.desired, Settings: u.env.settings, Clock: u.env.clock, Logger: slog.New(slog.DiscardHandler),
		Identity: library.NewIdentity(u.env.library), Reader: library.NewSeriesReader(u.env.library),
		Recycle: func(_ context.Context, object, _, _ int64, _ bool) error {
			*recycled = append(*recycled, object)
			return nil
		},
	}
	page, err := job.CutoffPage(t.Context(), u.item.WorkID, 0, 10)
	if err != nil || len(page) != 1 {
		t.Fatalf("page = %+v, %v", page, err)
	}
	outcome, err := job.CheckCutoff(t.Context(), u.env.settings.Snapshot(), page[0])
	if err != nil || !outcome.Decided {
		t.Fatalf("outcome = %+v, %v", outcome, err)
	}
	return outcome.State
}

func TestVideoUpgrade_IsJudgedByThePictureNotTheLibrarysAudioCutoff(t *testing.T) {
	upgrade := newVideoUpgrade(t)
	held, err := upgrade.commit(t, "held", "720p", 1280, 720)
	if err != nil {
		t.Fatal(err)
	}
	var recycled []int64
	if state := upgrade.check(t, &recycled); state != music.ItemStateUpgradable {
		t.Errorf("state with a 720p file = %q, want UPGRADABLE", state)
	}

	var refused *batch.RejectedError
	if _, err := upgrade.commit(t, "worse", "480p", 854, 480); !errors.As(err, &refused) || len(refused.Rejections) != 1 {
		t.Fatalf("a 480p arrival = %v, want it refused", err)
	}

	better, err := upgrade.commit(t, "better", "1080p", 1920, 1080)
	if err != nil {
		t.Fatalf("a 1080p arrival of the same name: %v", err)
	}
	if better == held {
		t.Fatal("the better file took the held one's record")
	}
	if state := upgrade.check(t, &recycled); state != music.ItemStateComplete {
		t.Errorf("state with a 1080p file = %q, want COMPLETE", state)
	}
}

func TestSearchItem_AReleaseOfAnotherLongerTitleIsNotTheVideo(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.wantVideo(t, "Nosi Zada", "Home", 2019, true)
	searcher := &fakeIndexerSearcher{responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
		return []indexer.RawItem{
			rawItem("1", "Nosi.Zada-Home.2019.1080p.WEB.H264-GROUP"),
			rawItem("2", "Nosi.Zada-Home.feat.Some.Guest.2019.1080p.WEB.H264-GROUP"),
			rawItem("3", "Nosi.Zada-Home.Official.Video.2019.1080p.WEB.H264-GROUP"),
			rawItem("4", "Nosi.Zada-Long.Way.Home.2019.1080p.WEB.H264-GROUP"),
			rawItem("5", "Nosi.Zada-Home.Live.2019.1080p.WEB.H264-GROUP"),
		}, nil
	}}
	result, err := env.videoSearch().SearchItem(t.Context(), item.ID, []music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}, env.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, decision := range result.Decisions {
		got[decision.ReleaseCandidate.GUID] = true
	}
	if want := map[string]bool{"1": true, "2": true, "3": true}; !reflect.DeepEqual(got, want) {
		t.Errorf("read as the video: %v, want %v", got, want)
	}
}
