package tv_test

import (
	"context"
	"database/sql"
	"path"
	"sync"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media/tv"
	"github.com/makearr/Solarr/internal/metadata/skyhook"
	"github.com/makearr/Solarr/internal/metadata/tvmaze"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// A release whose picture is the file the series holds for the episode it is named as replaces that file only when the
// library's cutoff lets it, and is skipped as a duplicate otherwise. A picture of another episode renames nothing:
// episodes sharing an opening and a length hash alike.
func TestImportJudgesACopyByItsPictureOnlyForTheEpisodeItIsNamedAs(t *testing.T) {
	service, opened := newService(t, searchSkyhook{series: fixtureSkyhook()}, fakeTVmaze{err: tvmaze.ErrNotFound})
	fake := clock.NewFakeAtEpoch()
	fake.Set(addNow)
	fsys := fsx.NewMem(fake)
	for _, dir := range []string{"/downloads", "/library"} {
		if err := fsys.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(rel string) inspect.File {
		abs := path.Join("/downloads", rel)
		_ = fsys.MkdirAll(path.Dir(abs), 0o755)
		file, err := fsys.Create(abs)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = file.Write([]byte("video " + rel))
		_ = file.Close()
		return inspect.File{RelPath: rel, SizeBytes: int64(len("video " + rel)), Class: inspect.ClassMedia}
	}
	reader := library.NewSeriesReader(opened)
	free := int64(1 << 40)
	var refuse func(context.Context, int64, int64, mediatool.Measured, string, string, library.EpisodeFile) (*model.Rejection, error)
	importer := func(below bool, same func(context.Context, int64, uint64, int64) ([]int64, error)) tv.Importer {
		return tv.NewImporter(tv.ImporterConfig{
			FS: fsys, Roots: oneRoot{settings.RootFolder{ID: 9, Path: "/library", Online: true, Writable: true, FreeBytes: &free, TotalBytes: &free}},
			Affinity: memoryAffinity{}, Physical: library.NewPhysical(opened), Series: service.Series, Reader: reader,
			Identity: library.NewIdentity(opened), Desired: library.NewDesired(opened), Acquisitions: noAcquisition{},
			Resolver:   tv.Resolver{Service: service, Reader: reader, Clock: fake, DefaultProfileID: 1, Categories: categories{}},
			Categories: categories{}, Clock: fake,
			BelowCutoff: func(int64, library.EpisodeFile) bool { return below }, RefuseWorse: refuse,
			Probe: func(context.Context, string) (mediatool.Measured, bool) {
				return mediatool.Measured{Duration: 45 * time.Minute, VideoCodec: "h264", AudioCodec: "aac"}, true
			},
			Fingerprint: func(context.Context, string) (uint64, int64, bool) {
				return 1, 1_500_000, true
			},
			SameVideos: same,
		})
	}
	none := func(context.Context, int64, uint64, int64) ([]int64, error) { return nil, nil }
	run := func(imp tv.Importer, id int64, rel string) batch.Result {
		unit := inspect.Unit{Directory: "Example.Show.S01.GRP", Media: []inspect.File{write("Example.Show.S01.GRP/" + rel)}}
		result, err := imp.ImportBatch(t.Context(), batch.Request{SessionID: id, CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}, UnitIDs: []int64{id}})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}

	first := run(importer(true, none), 1, "Example.Show.S01E01.1080p.WEB-DL.H.264-GRP.mkv")
	if first.Placements[0] == nil {
		t.Fatalf("first episode not placed: %+v", first.Decisions[0])
	}
	held := first.Placements[0].MediaObjectIDs[0]
	sameAsHeld := func(context.Context, int64, uint64, int64) ([]int64, error) { return []int64{held}, nil }

	other := run(importer(false, sameAsHeld), 2, "Example.Show.S01E02.1080p.WEB-DL.H.264-GRP.mkv")
	if other.Placements[0] == nil {
		t.Fatalf("an episode whose picture matches another episode is placed as the episode it is named as: %+v", other.Decisions[0])
	}
	if _, err := fsys.Stat("/library/Example Show/Season 1/Example Show - S01E02 - Episode.mkv"); err != nil {
		t.Errorf("the file was filed under the episode its release named: %v", err)
	}

	skipped := run(importer(false, sameAsHeld), 3, "Example.Show.S01E01.1080p.WEB-DL.H.265-GRP.mkv")
	if d := skipped.Decisions[0]; skipped.Placements[0] != nil || d.Decision != library.UnitSkip || d.Reason != batch.ReasonDuplicate {
		t.Fatalf("a copy of a file at its cutoff is skipped as a duplicate: %+v", d)
	}

	identical := run(importer(true, sameAsHeld), 4, "Example.Show.S01E01.1080p.WEB-DL.H.264-GRP.mkv")
	if d := identical.Decisions[0]; identical.Placements[0] != nil || d.Decision != library.UnitSkip || d.Reason != batch.ReasonDuplicate {
		t.Fatalf("a copy of the same size as the held file is skipped even below the cutoff: %+v", d)
	}

	refuse = func(context.Context, int64, int64, mediatool.Measured, string, string, library.EpisodeFile) (*model.Rejection, error) {
		return &model.Rejection{Rule: "not_an_upgrade"}, nil
	}
	worse := run(importer(true, sameAsHeld), 5, "Example.Show.S01E01.720p.WEB-DL.H.264-GRP.mkv")
	if worse.Placements[0] != nil {
		t.Fatalf("a file that does not beat the owned one is refused before it is placed: %+v", worse.Decisions[0])
	}
	refuse = nil
	replacing := run(importer(true, sameAsHeld), 6, "Example.Show.S01E01.1080p.WEB-DL.H.264.PROPER-GRP.mkv")
	if replacing.Placements[0] == nil {
		t.Fatalf("a copy of a file below its cutoff is placed beside it: %+v", replacing.Decisions[0])
	}
	if _, err := fsys.Stat("/library/Example Show/Season 1/Example Show - S01E01 - Episode [upgrade].mkv"); err != nil {
		t.Errorf("the copy was filed beside the episode it is: %v", err)
	}

	if err := opened.Write(t.Context(), store.PrioNormal, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE library_path SET missing_since = 1")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := fsys.Remove("/library/Example Show/Season 1/Example Show - S01E01 - Episode.mkv"); err != nil {
		t.Fatal(err)
	}
	gone := run(importer(false, sameAsHeld), 7, "Example.Show.S01E01.1080p.WEB-DL.H.264.REPACK-GRP.mkv")
	if gone.Placements[0] == nil {
		t.Fatalf("a copy of a file that is gone from the library is placed: %+v", gone.Decisions[0])
	}
}

type seasonAcquisition struct{ itemID int64 }

func (s seasonAcquisition) Get(context.Context, int64) (library.Acquisition, error) {
	return library.Acquisition{DesiredItemID: &s.itemID}, nil
}

// A download grabbed for a season whose item the cutoff job has not yet marked upgradable still replaces an episode
// that is below the cutoff, the way an interactive Send from the Cutoff unmet list needs.
func TestImportReplacesABelowCutoffEpisodeOfACompleteSeason(t *testing.T) {
	service, opened := newService(t, searchSkyhook{series: fixtureSkyhook()}, fakeTVmaze{err: tvmaze.ErrNotFound})
	fake := clock.NewFakeAtEpoch()
	fake.Set(addNow)
	fsys := fsx.NewMem(fake)
	for _, dir := range []string{"/downloads", "/library"} {
		if err := fsys.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	reader := library.NewSeriesReader(opened)
	free := int64(1 << 40)
	importer := func(acquisitions tv.AcquisitionSource) tv.Importer {
		return tv.NewImporter(tv.ImporterConfig{
			FS: fsys, Roots: oneRoot{settings.RootFolder{ID: 9, Path: "/library", Online: true, Writable: true, FreeBytes: &free, TotalBytes: &free}},
			Affinity: memoryAffinity{}, Physical: library.NewPhysical(opened), Series: service.Series, Reader: reader,
			Identity: library.NewIdentity(opened), Desired: library.NewDesired(opened), Acquisitions: acquisitions,
			Resolver:   tv.Resolver{Service: service, Reader: reader, Clock: fake, DefaultProfileID: 1, Categories: categories{}},
			Categories: categories{}, Clock: fake,
			BelowCutoff: func(int64, library.EpisodeFile) bool { return true },
		})
	}
	run := func(imp tv.Importer, id int64, files ...string) batch.Result {
		var media []inspect.File
		for _, rel := range files {
			abs := path.Join("/downloads/Example.Show.S01.GRP", rel)
			_ = fsys.MkdirAll(path.Dir(abs), 0o755)
			file, err := fsys.Create(abs)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = file.Write([]byte("video " + rel))
			_ = file.Close()
			media = append(media, inspect.File{RelPath: "Example.Show.S01.GRP/" + rel, SizeBytes: int64(len("video " + rel)), Class: inspect.ClassMedia})
		}
		unit := inspect.Unit{Directory: "Example.Show.S01.GRP", Media: media}
		result, err := imp.ImportBatch(t.Context(), batch.Request{SessionID: id, CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}, UnitIDs: []int64{id}, AcquisitionID: ptr(id)})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}

	first := run(importer(noAcquisition{}), 1, "Example.Show.S01E01.720p.WEB-DL.H.264-GRP.mkv", "Example.Show.S01E02.720p.WEB-DL.H.264-GRP.mkv")
	if first.Placements[0] == nil {
		t.Fatalf("season not placed: %+v", first.Decisions[0])
	}
	detail, err := reader.GetOf(t.Context(), tv.MediaType, 3, *first.Decisions[0].WorkID, fake.Now())
	if err != nil {
		t.Fatal(err)
	}
	item := seasonAcquisition{itemID: detail.Summary.Seasons[0].DesiredItemID}
	if err := opened.Write(t.Context(), store.PrioNormal, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE desired_item SET state = 'COMPLETE' WHERE id = ?", item.itemID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	upgrade := run(importer(item), 2, "Example.Show.S01E01.1080p.WEB-DL.H.264-GRP.mkv")
	if upgrade.Placements[0] == nil {
		t.Fatalf("a below-cutoff episode of a complete season is replaced: %+v", upgrade.Decisions[0])
	}
}

func ptr[T any](v T) *T { return &v }

// A season pack is fingerprinted in parallel and asks the series' held hashes once, not once per file.
func TestImportOfAPackReadsTheSeriesHashesOnce(t *testing.T) {
	service, opened := newService(t, searchSkyhook{series: fixtureSkyhook()}, fakeTVmaze{err: tvmaze.ErrNotFound})
	fake := clock.NewFakeAtEpoch()
	fake.Set(addNow)
	fsys := fsx.NewMem(fake)
	for _, dir := range []string{"/downloads/Example.Show.S01.GRP", "/library"} {
		if err := fsys.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	var media []inspect.File
	for _, rel := range []string{"Example.Show.S01E01.1080p.WEB-DL.H.264-GRP.mkv", "Example.Show.S01E02.1080p.WEB-DL.H.264-GRP.mkv"} {
		file, err := fsys.Create("/downloads/Example.Show.S01.GRP/" + rel)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = file.Write([]byte("video " + rel))
		_ = file.Close()
		media = append(media, inspect.File{RelPath: "Example.Show.S01.GRP/" + rel, SizeBytes: int64(len("video " + rel)), Class: inspect.ClassMedia})
	}
	var mu sync.Mutex
	fingerprints, loads, perFile := 0, 0, 0
	reader := library.NewSeriesReader(opened)
	free := int64(1 << 40)
	importer := tv.NewImporter(tv.ImporterConfig{
		FS: fsys, Roots: oneRoot{settings.RootFolder{ID: 9, Path: "/library", Online: true, Writable: true, FreeBytes: &free, TotalBytes: &free}},
		Affinity: memoryAffinity{}, Physical: library.NewPhysical(opened), Series: service.Series, Reader: reader,
		Identity: library.NewIdentity(opened), Desired: library.NewDesired(opened), Acquisitions: noAcquisition{},
		Resolver:   tv.Resolver{Service: service, Reader: reader, Clock: fake, DefaultProfileID: 1, Categories: categories{}},
		Categories: categories{}, Clock: fake,
		Fingerprint: func(context.Context, string) (uint64, int64, bool) {
			mu.Lock()
			fingerprints++
			mu.Unlock()
			return 1, 1_500_000, true
		},
		SameVideos: func(context.Context, int64, uint64, int64) ([]int64, error) { perFile++; return nil, nil },
		SeriesVideos: func(context.Context, int64) (func(uint64, int64) []int64, error) {
			loads++
			return func(uint64, int64) []int64 { return nil }, nil
		},
		ParallelFiles: func() int { return 2 },
	})
	unit := inspect.Unit{Directory: "Example.Show.S01.GRP", Media: media}
	result, err := importer.ImportBatch(t.Context(), batch.Request{SessionID: 1, CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}, UnitIDs: []int64{1}})
	if err != nil || result.Placements[0] == nil {
		t.Fatalf("pack not placed: %v %+v", err, result.Decisions[0])
	}
	if fingerprints != 2 || loads != 1 || perFile != 0 {
		t.Errorf("fingerprints %d, series loads %d, per-file asks %d; want 2, 1, 0", fingerprints, loads, perFile)
	}
}

type packAcquisition struct{ parts []string }

func (p packAcquisition) Get(context.Context, int64) (library.Acquisition, error) {
	return library.Acquisition{Parts: p.parts}, nil
}

// A pack grabbed for several seasons places each file under its own season; nothing is refused as "not in the release".
func TestImportOfAPackClosingSeveralSeasonsPlacesEachFileInItsSeason(t *testing.T) {
	service, opened := newService(t, searchSkyhook{series: fixtureSkyhook()}, fakeTVmaze{err: tvmaze.ErrNotFound})
	fake := clock.NewFakeAtEpoch()
	fake.Set(addNow)
	fsys := fsx.NewMem(fake)
	for _, dir := range []string{"/downloads/Example.Show.S01-S02.GRP", "/library"} {
		if err := fsys.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	var media []inspect.File
	for _, rel := range []string{"Example.Show.S01E01.1080p.WEB-DL.H.264-GRP.mkv", "Example.Show.S02E01.1080p.WEB-DL.H.264-GRP.mkv"} {
		abs := path.Join("/downloads/Example.Show.S01-S02.GRP", rel)
		file, err := fsys.Create(abs)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = file.Write([]byte("video " + rel))
		_ = file.Close()
		media = append(media, inspect.File{RelPath: "Example.Show.S01-S02.GRP/" + rel, SizeBytes: int64(len("video " + rel)), Class: inspect.ClassMedia})
	}
	reader := library.NewSeriesReader(opened)
	free := int64(1 << 40)
	imp := tv.NewImporter(tv.ImporterConfig{
		FS: fsys, Roots: oneRoot{settings.RootFolder{ID: 9, Path: "/library", Online: true, Writable: true, FreeBytes: &free, TotalBytes: &free}},
		Affinity: memoryAffinity{}, Physical: library.NewPhysical(opened), Series: service.Series, Reader: reader,
		Identity: library.NewIdentity(opened), Desired: library.NewDesired(opened),
		Acquisitions: packAcquisition{parts: []string{tv.MediaRef(1, 1), tv.MediaRef(2, 1)}},
		Resolver:     tv.Resolver{Service: service, Reader: reader, Clock: fake, DefaultProfileID: 1, Categories: categories{}},
		Categories:   categories{}, Clock: fake,
	})
	unit := inspect.Unit{Directory: "Example.Show.S01-S02.GRP", Media: media}
	result, err := imp.ImportBatch(t.Context(), batch.Request{SessionID: 1, CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}, UnitIDs: []int64{1}, AcquisitionID: ptr(int64(1))})
	if err != nil {
		t.Fatal(err)
	}
	if result.Placements[0] == nil || len(result.Placements[0].MediaObjectIDs) != 2 {
		t.Fatalf("both seasons' files are placed: %+v", result.Decisions[0])
	}
	for _, want := range []string{"/library/Example Show/Season 1/Example Show - S01E01 - Episode.mkv", "/library/Example Show/Season 2/Example Show - S02E01 - Episode.mkv"} {
		if _, err := fsys.Stat(want); err != nil {
			t.Errorf("%s: %v", want, err)
		}
	}
}

// An anime batch named by absolute numbers across two seasons lands each file on its season's episode, and both seasons'
// items are filled by the one import.
func TestImportOfAnAnimeBatchByAbsoluteNumbersFillsEverySeasonItItCovers(t *testing.T) {
	absolute := func(n int) *int { return &n }
	series := skyhook.Series{
		TVDBID: 1234, Title: "Example Show", FirstAired: "2020-01-05", Status: "Ended", OriginalLanguage: "jpn", AniListIDs: []int64{9},
		Episodes: []skyhook.Episode{
			{TVDBID: 1, SeasonNumber: 1, EpisodeNumber: 1, AbsoluteEpisodeNumber: absolute(1), Title: "One", AirDate: "2020-01-05"},
			{TVDBID: 2, SeasonNumber: 1, EpisodeNumber: 2, AbsoluteEpisodeNumber: absolute(2), Title: "Two", AirDate: "2020-01-12"},
			{TVDBID: 3, SeasonNumber: 2, EpisodeNumber: 1, AbsoluteEpisodeNumber: absolute(3), Title: "Three", AirDate: "2020-07-05"},
			{TVDBID: 4, SeasonNumber: 2, EpisodeNumber: 2, AbsoluteEpisodeNumber: absolute(4), Title: "Four", AirDate: "2020-07-12"},
		},
	}
	service, opened := newService(t, searchSkyhook{series: series}, fakeTVmaze{err: tvmaze.ErrNotFound})
	service.Reader = library.NewSeriesReader(opened)
	added, err := service.Add(t.Context(), tv.AddRequest{IDs: tv.IDs{TVDB: 1234}, CategoryID: 3, ProfileID: 1, Monitor: tv.MonitorAll})
	if err != nil {
		t.Fatal(err)
	}
	fake := clock.NewFakeAtEpoch()
	fake.Set(addNow)
	fsys := fsx.NewMem(fake)
	const folder = "[SubGroup] Example Show (01-04) [1080p]"
	for _, dir := range []string{"/downloads/" + folder, "/library"} {
		if err := fsys.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	var media []inspect.File
	for _, number := range []string{"01", "02", "03", "04"} {
		rel := "[SubGroup] Example Show - " + number + " (1080p) [ABCD1234].mkv"
		file, err := fsys.Create(path.Join("/downloads", folder, rel))
		if err != nil {
			t.Fatal(err)
		}
		_, _ = file.Write([]byte("video " + number))
		_ = file.Close()
		media = append(media, inspect.File{RelPath: folder + "/" + rel, SizeBytes: int64(len("video " + number)), Class: inspect.ClassMedia})
	}
	reader := library.NewSeriesReader(opened)
	free := int64(1 << 40)
	imp := tv.NewImporter(tv.ImporterConfig{
		FS: fsys, Roots: oneRoot{settings.RootFolder{ID: 9, Path: "/library", Online: true, Writable: true, FreeBytes: &free, TotalBytes: &free}},
		Affinity: memoryAffinity{}, Physical: library.NewPhysical(opened), Series: service.Series, Reader: reader,
		Identity: library.NewIdentity(opened), Desired: library.NewDesired(opened),
		Acquisitions: packAcquisition{parts: []string{tv.MediaRef(1, 1), tv.MediaRef(1, 2), tv.MediaRef(2, 1), tv.MediaRef(2, 2)}},
		Resolver:     tv.Resolver{Service: service, Reader: reader, Clock: fake, DefaultProfileID: 1, Categories: categories{}},
		Categories:   categories{}, Clock: fake,
	})
	result, err := imp.ImportBatch(t.Context(), batch.Request{
		SessionID: 1, CategoryID: 3, SourcePath: "/downloads", UnitIDs: []int64{1}, AcquisitionID: ptr(int64(1)),
		Units: []inspect.Unit{{Directory: folder, Media: media}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Placements[0] == nil || len(result.Placements[0].MediaObjectIDs) != 4 {
		t.Fatalf("all four files are placed: %+v", result.Decisions[0])
	}
	if result.Placements[0].WorkCreated {
		t.Errorf("the series was held before the import, so a revert must keep it: %+v", result.Placements[0])
	}
	for _, want := range []string{"S01E01", "S01E02", "S02E01", "S02E02"} {
		season := "Season " + want[2:3]
		if _, err := fsys.Stat("/library/Example Show/" + season + "/Example Show - " + want + " - " + map[string]string{"S01E01": "One", "S01E02": "Two", "S02E01": "Three", "S02E02": "Four"}[want] + ".mkv"); err != nil {
			t.Errorf("%s: %v", want, err)
		}
	}
	items, err := library.NewDesired(opened).AlbumItemsForWork(t.Context(), added.WorkID)
	if err != nil {
		t.Fatal(err)
	}
	seasons := map[string]string{}
	for _, item := range items {
		seasons[item.MediaRef] = item.State
	}
	if seasons["s01"] != "COMPLETE" || seasons["s02"] != "COMPLETE" {
		t.Errorf("season items = %v, want both COMPLETE after the one import", seasons)
	}
}
