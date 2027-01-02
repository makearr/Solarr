package tv_test

import (
	"context"
	"errors"
	"math"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/identify/learned"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/subtitlefile"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media/tv"
	"github.com/makearr/Solarr/internal/metadata/skyhook"
	"github.com/makearr/Solarr/internal/metadata/tvmaze"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

type oneRoot struct{ root settings.RootFolder }

func (o oneRoot) RootFolder(id int64) (settings.RootFolder, bool) { return o.root, id == o.root.ID }
func (oneRoot) RootStrategy(int64) string                         { return settings.RootStrategyMostFreeSpace }
func (o oneRoot) CategoryRoots() []settings.CategoryRoot {
	return []settings.CategoryRoot{{CategoryID: 3, RootFolderID: o.root.ID, AcceptsNew: true}}
}

type memoryAffinity map[string]int64

func (m memoryAffinity) PlacementAffinity(_ context.Context, _ int64, key string) (int64, bool, error) {
	id, ok := m[key]
	return id, ok, nil
}
func (memoryAffinity) PlacementCounts(context.Context, int64) (map[int64]int64, error) {
	return nil, nil
}
func (m memoryAffinity) SetPlacementAffinity(_ context.Context, _ int64, key string, root, _ int64) error {
	m[key] = root
	return nil
}

type acquisitionFor struct{ itemID int64 }

func (a acquisitionFor) Get(context.Context, int64) (library.Acquisition, error) {
	return library.Acquisition{DesiredItemID: &a.itemID}, nil
}

type noAcquisition struct{}

func (noAcquisition) Get(context.Context, int64) (library.Acquisition, error) {
	return library.Acquisition{}, nil
}

func TestImportPlacesAFolderOfEpisodesUnderTheSeriesAndCoversThem(t *testing.T) {
	sky := fixtureSkyhook()
	service, opened := newService(t, searchSkyhook{series: sky}, fakeTVmaze{err: tvmaze.ErrNotFound})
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
		content := []byte("episode " + rel)
		_, _ = file.Write(content)
		_ = file.Close()
		return inspect.File{RelPath: rel, SizeBytes: int64(len(content)), Class: inspect.ClassMedia}
	}
	unit := inspect.Unit{Directory: "Example.Show.S01.1080p.WEB-DL.DDP5.1.H.264-GRP", Media: []inspect.File{
		write("Example.Show.S01.1080p.WEB-DL.DDP5.1.H.264-GRP/Example.Show.S01E01.1080p.WEB-DL.DDP5.1.H.264-GRP.mkv"),
		write("Example.Show.S01.1080p.WEB-DL.DDP5.1.H.264-GRP/Example.Show.S01E02.1080p.WEB-DL.DDP5.1.H.264-GRP.mkv"),
		write("Example.Show.S01.1080p.WEB-DL.DDP5.1.H.264-GRP/sample.mkv"),
	}}

	reader := library.NewSeriesReader(opened)
	importerWith := func(free int64) tv.Importer {
		total := int64(1 << 40)
		return tv.NewImporter(tv.ImporterConfig{
			FS: fsys, Roots: oneRoot{settings.RootFolder{ID: 9, Path: "/library", Online: true, Writable: true, FreeBytes: &free, TotalBytes: &total}},
			Affinity: memoryAffinity{}, Physical: library.NewPhysical(opened), Series: service.Series, Reader: reader,
			Identity: library.NewIdentity(opened), Desired: library.NewDesired(opened), Acquisitions: noAcquisition{},
			Resolver:   tv.Resolver{Service: service, Reader: reader, Clock: fake, DefaultProfileID: 1, Categories: categories{}},
			Categories: categories{}, Clock: fake,
		})
	}
	importer := importerWith(1 << 40)

	// A full root is the library's failure: decided, not placed, the series kept for the retry.
	full, err := importerWith(0).ImportBatch(t.Context(), batch.Request{
		SessionID: 1, CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}, UnitIDs: []int64{76},
	})
	if err != nil {
		t.Fatal(err)
	}
	if d := full.Decisions[0]; d.Decision != library.UnitCommit || d.WorkID != nil || full.Placements[0] != nil {
		t.Fatalf("no room: decision = %+v, want COMMIT and unplaced", d)
	} else if candidates, err := library.UnitCandidates(d.CandidatesJSON); err != nil || len(candidates) != 1 ||
		candidates[0].Strategy != batch.StrategyResolved || candidates[0].WorkID == nil {
		t.Fatalf("no room: candidates = %+v, %v; want the resolved series", candidates, err)
	}

	result, err := importer.ImportBatch(t.Context(), batch.Request{
		SessionID: 1, CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}, UnitIDs: []int64{77},
	})
	if err != nil {
		t.Fatal(err)
	}
	decision := result.Decisions[0]
	if decision.Decision != library.UnitCommit || decision.UnitID != 77 || decision.WorkID == nil {
		t.Fatalf("decision = %+v", decision)
	}
	placement := result.Placements[0]
	if placement == nil || len(placement.MediaObjectIDs) != 2 || len(placement.LibraryPathIDs) != 2 {
		t.Fatalf("placement = %+v: the sample is not an episode and is left alone", placement)
	}
	for _, want := range []string{
		"/library/Example Show/Season 1/Example Show - S01E01 - Episode.mkv",
		"/library/Example Show/Season 1/Example Show - S01E02 - Episode.mkv",
	} {
		if _, err := fsys.Stat(want); err != nil {
			t.Errorf("%s not placed: %v", want, err)
		}
	}
	list, _ := seriesIn(t.Context(), opened, 3)
	if len(list) != 1 || list[0].Counts.Present != 2 {
		t.Errorf("both episodes of the season are on disk: %+v", list)
	}

	again, err := importer.ImportBatch(t.Context(), batch.Request{
		SessionID: 1, CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}, UnitIDs: []int64{78},
	})
	if d := again.Decisions[0]; err != nil || again.Placements[0] != nil || d.Decision != library.UnitSkip || d.Reason != batch.ReasonNothingNew || d.WorkID != nil {
		t.Errorf("a second import of the same episodes places nothing and is skipped: %+v, %v", d, err)
	}

	// A download grabbed for a season below its cutoff brings a second file per episode instead.
	items, err := library.NewDesired(opened).AlbumItemsForWork(t.Context(), *decision.WorkID)
	if err != nil {
		t.Fatal(err)
	}
	var season1 int64
	for _, item := range items {
		if item.MediaRef == "s01" {
			season1 = item.ID
		}
	}
	if err := library.NewDesired(opened).SetAlbumState(t.Context(), season1, tv.ItemStateUpgradable, 2); err != nil {
		t.Fatal(err)
	}
	free := int64(1 << 40)
	upgrading := tv.NewImporter(tv.ImporterConfig{
		FS: fsys, Roots: oneRoot{settings.RootFolder{ID: 9, Path: "/library", Online: true, Writable: true, FreeBytes: &free, TotalBytes: &free}},
		Affinity: memoryAffinity{}, Physical: library.NewPhysical(opened), Series: service.Series, Reader: reader,
		Identity: library.NewIdentity(opened), Desired: library.NewDesired(opened), Acquisitions: acquisitionFor{season1},
		Resolver:   tv.Resolver{Service: service, Reader: reader, Clock: fake, DefaultProfileID: 1, Categories: categories{}},
		Categories: categories{}, Clock: fake,
	})
	acquisitionID := int64(5)
	replaced, err := upgrading.ImportBatch(t.Context(), batch.Request{
		SessionID: 2, CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}, UnitIDs: []int64{79}, AcquisitionID: &acquisitionID,
	})
	if err != nil || replaced.Placements[0] == nil || len(replaced.Placements[0].MediaObjectIDs) != 2 {
		t.Fatalf("an upgrade places its files beside the owned ones: %+v, %v", replaced.Decisions[0], err)
	}
	for _, want := range []string{
		"/library/Example Show/Season 1/Example Show - S01E01 - Episode (1).mkv",
		"/library/Example Show/Season 1/Example Show - S01E01 - Episode.mkv",
	} {
		if _, err := fsys.Stat(want); err != nil {
			t.Errorf("%s: %v", want, err)
		}
	}
}

// A store error after the episodes were registered must take back the placed files and their rows.
func TestImportTakesBackEpisodesAndRowsWhenAttachingThemFails(t *testing.T) {
	service, opened := newService(t, searchSkyhook{series: fixtureSkyhook()}, fakeTVmaze{err: tvmaze.ErrNotFound})
	fake := clock.NewFakeAtEpoch()
	fake.Set(addNow)
	fsys := fsx.NewMem(fake)
	for _, dir := range []string{"/downloads", "/library"} {
		if err := fsys.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	folder := "Example.Show.S01.1080p.WEB-DL.DDP5.1.H.264-GRP"
	unit := inspect.Unit{Directory: folder}
	for _, name := range []string{"S01E01", "S01E02"} {
		rel := folder + "/Example.Show." + name + ".1080p.WEB-DL.DDP5.1.H.264-GRP.mkv"
		_ = fsys.MkdirAll(path.Dir("/downloads/"+rel), 0o755)
		file, err := fsys.Create("/downloads/" + rel)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = file.Write([]byte("episode " + name))
		_ = file.Close()
		unit.Media = append(unit.Media, inspect.File{RelPath: rel, SizeBytes: int64(len("episode " + name)), Class: inspect.ClassMedia})
	}
	if _, err := opened.WriteDB().ExecContext(t.Context(),
		`CREATE TRIGGER refuse_links BEFORE INSERT ON work_file BEGIN SELECT RAISE(ABORT, 'injected'); END`); err != nil {
		t.Fatalf("create trigger: %v", err)
	}
	free := int64(1 << 40)
	reader := library.NewSeriesReader(opened)
	importer := tv.NewImporter(tv.ImporterConfig{
		FS: fsys, Roots: oneRoot{settings.RootFolder{ID: 9, Path: "/library", Online: true, Writable: true, FreeBytes: &free, TotalBytes: &free}},
		Affinity: memoryAffinity{}, Physical: library.NewPhysical(opened), Series: service.Series, Reader: reader,
		Identity: library.NewIdentity(opened), Desired: library.NewDesired(opened), Acquisitions: noAcquisition{},
		Resolver:   tv.Resolver{Service: service, Reader: reader, Clock: fake, DefaultProfileID: 1, Categories: categories{}},
		Categories: categories{}, Clock: fake,
	})

	_, _ = importer.ImportBatch(t.Context(), batch.Request{SessionID: 1, CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}, UnitIDs: []int64{5}})
	for _, table := range []string{"library_path", "media_object"} {
		var rows int
		if err := opened.Read().QueryRowContext(t.Context(), "SELECT COUNT(*) FROM "+table).Scan(&rows); err != nil || rows != 0 {
			t.Errorf("%s rows = %d (%v), want 0 after the take-back", table, rows, err)
		}
	}
	if _, err := fsys.Stat("/library/Example Show/Season 1/Example Show - S01E01 - Episode.mkv"); err == nil {
		t.Error("a placed episode is still on disk after the take-back")
	}
}

func TestPreviewHoldsTheUnitForAPersonWithoutPlacingIt(t *testing.T) {
	service, opened := newService(t, searchSkyhook{series: fixtureSkyhook()}, fakeTVmaze{err: tvmaze.ErrNotFound})
	fake := clock.NewFakeAtEpoch()
	fake.Set(addNow)
	fsys := fsx.NewMem(fake)
	_ = fsys.MkdirAll("/downloads/Example Show", 0o755)
	reader := library.NewSeriesReader(opened)
	importer := tv.NewImporter(tv.ImporterConfig{
		FS: fsys, Roots: oneRoot{}, Affinity: memoryAffinity{}, Physical: library.NewPhysical(opened), Series: service.Series, Reader: reader,
		Identity: library.NewIdentity(opened), Desired: library.NewDesired(opened), Acquisitions: noAcquisition{},
		Resolver:   tv.Resolver{Service: service, Reader: reader, Clock: fake, Categories: categories{}},
		Categories: categories{}, Clock: fake,
	})
	unit := inspect.Unit{Directory: "Example Show", Media: []inspect.File{{RelPath: "Example Show/Example Show S01E01.mkv", SizeBytes: 5, Class: inspect.ClassMedia}}}
	result, err := importer.ImportBatch(t.Context(), batch.Request{CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}, UnitIDs: []int64{1}, Preview: true})
	if err != nil {
		t.Fatal(err)
	}
	if d := result.Decisions[0]; d.Decision != library.UnitQueue || d.Reason != batch.ReasonPreview || result.Placements[0] != nil {
		t.Errorf("decision = %+v", d)
	}
}

// A preview names the series and says how sure it is, adding nothing; asked above what any match reaches, the series is
// not named and the decision carries the best candidate's confidence.
func TestImportReportsHowSureItIsAndResolvesNothingBelowTheRequestsThreshold(t *testing.T) {
	for _, c := range []struct {
		name      string
		threshold float64
		want      library.UnitDecision
		resolved  bool
	}{
		{"the session's", 0.9, library.UnitDecision{UnitID: 1, Decision: library.UnitQueue, Confidence: 1, Reason: batch.ReasonPreview}, true},
		{"above an exact match", math.Nextafter(1, 2), library.UnitDecision{UnitID: 1, Decision: library.UnitQueue, Confidence: 0.8, Reason: "no suggestion is sure enough"}, false},
	} {
		service, opened := newService(t, searchSkyhook{series: fixtureSkyhook()}, fakeTVmaze{err: tvmaze.ErrNotFound})
		fake := clock.NewFakeAtEpoch()
		fake.Set(addNow)
		fsys := fsx.NewMem(fake)
		_ = fsys.MkdirAll("/downloads/Example Show", 0o755)
		reader := library.NewSeriesReader(opened)
		importer := tv.NewImporter(tv.ImporterConfig{
			FS: fsys, Roots: oneRoot{}, Affinity: memoryAffinity{}, Physical: library.NewPhysical(opened), Series: service.Series, Reader: reader,
			Identity: library.NewIdentity(opened), Desired: library.NewDesired(opened), Acquisitions: noAcquisition{},
			Resolver:   tv.Resolver{Service: service, Reader: reader, Clock: fake, Categories: categories{}},
			Categories: categories{}, Clock: fake,
		})
		unit := inspect.Unit{Directory: "Example Show", Media: []inspect.File{{RelPath: "Example Show/Example Show S01E01.mkv", SizeBytes: 5, Class: inspect.ClassMedia}}}
		result, err := importer.ImportBatch(t.Context(), batch.Request{
			CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}, UnitIDs: []int64{1}, Preview: true, Threshold: c.threshold,
		})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		got := result.Decisions[0]
		resolved := got.WorkID == nil && got.Confidence == 1 && strings.Contains(got.CandidatesJSON, "1234") && strings.Contains(got.CandidatesJSON, `"title":"Example Show"`)
		got.WorkID, got.CandidatesJSON = nil, ""
		if got != c.want || resolved != c.resolved || result.Placements[0] != nil {
			t.Errorf("%s: decision = %+v, resolved %v; want %+v, resolved %v", c.name, result.Decisions[0], resolved, c.want, c.resolved)
		}
		if list, _ := seriesIn(t.Context(), opened, 3); len(list) != 0 {
			t.Errorf("%s: the preview added %d series", c.name, len(list))
		}
	}
}

// A unit nothing recognised (a folder named by hand) is placed as the series a person names, by Sonarr's Manual Import.
func TestCommitHeldPlacesAUnitAsTheSeriesNamedAndRefusesWhatAddsNothing(t *testing.T) {
	service, opened := newService(t, searchSkyhook{series: fixtureSkyhook()}, fakeTVmaze{err: tvmaze.ErrNotFound})
	fake := clock.NewFakeAtEpoch()
	fake.Set(addNow)
	fsys := fsx.NewMem(fake)
	for _, dir := range []string{"/downloads/keep", "/library"} {
		if err := fsys.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	file, err := fsys.Create("/downloads/keep/S01E02.mkv")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = file.Write([]byte("episode"))
	_ = file.Close()
	unit := inspect.Unit{Directory: "keep", Media: []inspect.File{{RelPath: "keep/S01E02.mkv", SizeBytes: 7, Class: inspect.ClassMedia}}}

	free := int64(1 << 40)
	reader := library.NewSeriesReader(opened)
	importer := tv.NewImporter(tv.ImporterConfig{
		FS: fsys, Roots: oneRoot{settings.RootFolder{ID: 9, Path: "/library", Online: true, Writable: true, FreeBytes: &free, TotalBytes: &free}},
		Affinity: memoryAffinity{}, Physical: library.NewPhysical(opened), Series: service.Series, Reader: reader,
		Identity: library.NewIdentity(opened), Desired: library.NewDesired(opened), Acquisitions: noAcquisition{},
		Resolver:   tv.Resolver{Service: service, Reader: reader, Clock: fake, DefaultProfileID: 1, Categories: categories{}},
		Categories: categories{}, Clock: fake,
	})
	held := batch.HeldRequest{SessionID: 1, CategoryID: 3, SourcePath: "/downloads", Unit: unit}

	_, unresolved := importer.CommitHeld(t.Context(), held)
	named := held
	named.As = &batch.Named{Provider: tv.ProviderTVDB, ExternalID: "not-a-number"}
	_, notAnID := importer.CommitHeld(t.Context(), named)
	if !errors.Is(unresolved, batch.ErrUnresolved) || !errors.Is(notAnID, tv.ErrNotASeriesID) {
		t.Fatalf("unresolved = %v, bad id = %v; want batch.ErrUnresolved and tv.ErrNotASeriesID", unresolved, notAnID)
	}

	named.As = &batch.Named{Provider: tv.ProviderTVDB, ExternalID: "1234"}
	placement, err := importer.CommitHeld(t.Context(), named)
	if err != nil || placement.WorkID == 0 || len(placement.MediaObjectIDs) != 1 {
		t.Fatalf("placement = %+v, %v; want the one episode placed in the series added for it", placement, err)
	}
	if !placement.WorkCreated {
		t.Errorf("placement = %+v, want WorkCreated: the commit added the series", placement)
	}
	if _, err := fsys.Stat("/library/Example Show/Season 1/Example Show - S01E02 - Episode.mkv"); err != nil {
		t.Errorf("the episode was not placed under the series: %v", err)
	}

	// The same unit again resolves to the series it now belongs to, and brings nothing new.
	held.WorkID = placement.WorkID
	if _, err := importer.CommitHeld(t.Context(), held); !errors.Is(err, batch.ErrNothingToPlace) {
		t.Errorf("a second commit: %v, want batch.ErrNothingToPlace", err)
	}
}

// Sonarr's "import extra files": a subtitle named after an episode comes along under the episode's new name.
func TestImportBringsAlongTheSubtitlesNamedAfterAnEpisode(t *testing.T) {
	english, forced := "Example Show/Season 1/Example Show - S01E01 - Episode.en.srt", "Example Show/Season 1/Example Show - S01E01 - Episode.de.forced.srt"
	importsSubtitles(t, subtitlefile.Policy{}, []string{forced, english})
	importsSubtitles(t, subtitlefile.Policy{DropForced: true}, []string{english})
}

// importsSubtitles imports an episode with four files beside it under a subtitle policy and expects exactly want placed.
func importsSubtitles(t *testing.T, policy subtitlefile.Policy, want []string) {
	t.Helper()
	service, opened := newService(t, searchSkyhook{series: fixtureSkyhook()}, fakeTVmaze{err: tvmaze.ErrNotFound})
	fake := clock.NewFakeAtEpoch()
	fake.Set(addNow)
	fsys := fsx.NewMem(fake)
	write := func(rel string, class inspect.Class) inspect.File {
		abs := path.Join("/downloads", rel)
		_ = fsys.MkdirAll(path.Dir(abs), 0o755)
		file, err := fsys.Create(abs)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = file.Write([]byte(rel))
		_ = file.Close()
		return inspect.File{RelPath: rel, SizeBytes: int64(len(rel)), Class: class}
	}
	_ = fsys.MkdirAll("/library", 0o755)
	unit := inspect.Unit{
		Directory: "Example.Show.S01",
		Media: []inspect.File{
			write("Example.Show.S01/Example.Show.S01E01.720p.mkv", inspect.ClassMedia),
			write("Example.Show.S01/Example.Show.S01E01E02.720p.mkv", inspect.ClassMedia),
		},
		Other: []inspect.File{
			write("Example.Show.S01/Example.Show.S01E01.720p.en.srt", inspect.ClassSubtitle),
			write("Example.Show.S01/Example.Show.S01E01.720p.de.forced.srt", inspect.ClassSubtitle),
			write("Example.Show.S01/Example.Show.S01E01.720p.nfo", inspect.ClassSidecar),
			write("Example.Show.S01/notes.srt", inspect.ClassSubtitle),
		},
	}
	free := int64(1 << 40)
	reader := library.NewSeriesReader(opened)
	importer := tv.NewImporter(tv.ImporterConfig{
		FS: fsys, Roots: oneRoot{settings.RootFolder{ID: 9, Path: "/library", Online: true, Writable: true, FreeBytes: &free, TotalBytes: &free}},
		Affinity: memoryAffinity{}, Physical: library.NewPhysical(opened), Series: service.Series, Reader: reader,
		Identity: library.NewIdentity(opened), Desired: library.NewDesired(opened), Acquisitions: noAcquisition{},
		Resolver:   tv.Resolver{Service: service, Reader: reader, Clock: fake, DefaultProfileID: 1, Categories: categories{}},
		Categories: categories{}, Clock: fake, ExtraFiles: func(int64) []string { return []string{"srt"} },
		SubtitlePolicy: func(context.Context, int64, int64) (subtitlefile.Policy, error) { return policy, nil },
	})
	result, err := importer.ImportBatch(t.Context(), batch.Request{SessionID: 1, CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}, UnitIDs: []int64{1}})
	if err != nil || result.Placements[0] == nil {
		t.Fatalf("import: %+v, %v", result.Decisions, err)
	}
	var extras []string
	for _, extra := range result.Placements[0].Extras {
		extras = append(extras, extra.RelPath)
	}
	slices.Sort(extras)
	if !slices.Equal(extras, want) {
		t.Fatalf("extras = %v, want %v: the nfo is not a listed kind and notes.srt belongs to no episode", extras, want)
	}
	for _, rel := range want {
		if _, err := fsys.Stat(path.Join("/library", rel)); err != nil {
			t.Errorf("%s was not placed: %v", rel, err)
		}
	}
}

func TestImportTakesTheSeriesFromATvshowNfoInTheDownload(t *testing.T) {
	service, opened := newService(t, searchSkyhook{series: fixtureSkyhook()}, fakeTVmaze{err: tvmaze.ErrNotFound})
	fake := clock.NewFakeAtEpoch()
	fake.Set(addNow)
	fsys := fsx.NewMem(fake)
	write := func(rel, content string) inspect.File {
		abs := path.Join("/downloads", rel)
		_ = fsys.MkdirAll(path.Dir(abs), 0o755)
		file, err := fsys.Create(abs)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = file.Write([]byte(content))
		_ = file.Close()
		return inspect.File{RelPath: rel, SizeBytes: int64(len(content)), Class: inspect.ClassMedia}
	}
	_ = fsys.MkdirAll("/library", 0o755)
	unit := inspect.Unit{Directory: "zzqx", Media: []inspect.File{write("zzqx/S01E01.mkv", "episode")}}
	write("zzqx/tvshow.nfo", `<tvshow><uniqueid type="tvdb">1234</uniqueid></tvshow>`)
	free := int64(1 << 40)
	reader := library.NewSeriesReader(opened)
	importer := tv.NewImporter(tv.ImporterConfig{
		FS: fsys, Roots: oneRoot{settings.RootFolder{ID: 9, Path: "/library", Online: true, Writable: true, FreeBytes: &free, TotalBytes: &free}},
		Affinity: memoryAffinity{}, Physical: library.NewPhysical(opened), Series: service.Series, Reader: reader,
		Identity: library.NewIdentity(opened), Desired: library.NewDesired(opened), Acquisitions: noAcquisition{},
		Resolver:   tv.Resolver{Service: service, Reader: reader, Clock: fake, DefaultProfileID: 1, Categories: categories{}},
		Categories: categories{}, Clock: fake,
	})
	result, err := importer.ImportBatch(t.Context(), batch.Request{SessionID: 1, CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}, UnitIDs: []int64{1}})
	if err != nil || result.Placements[0] == nil {
		t.Fatalf("import with the nfo: %+v, %v", result.Decisions, err)
	}
}

// An obfuscated download keeps its release name in the job folder and in the title it was grabbed as; the file name says nothing.
func TestImportNamesAnObfuscatedFileFromItsFolderOrItsReleaseTitle(t *testing.T) {
	for _, test := range []struct {
		name         string
		folder       string
		releaseTitle string
		wantDecision string
		wantPlaced   bool
	}{
		{"the job folder names the episode", "Example.Show.S01E01.1080p.WEB-DL.DDP5.1.H.264-GRP", "", library.UnitCommit, true},
		{"the release title names the episode", "Example Show", "Example.Show.S01E01.1080p.WEB-DL.DDP5.1.H.264-GRP", library.UnitCommit, true},
		{"nothing names the episode and it is held for a person", "Example Show", "", library.UnitQueue, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			service, opened := newService(t, searchSkyhook{series: fixtureSkyhook()}, fakeTVmaze{err: tvmaze.ErrNotFound})
			fake := clock.NewFakeAtEpoch()
			fake.Set(addNow)
			fsys := fsx.NewMem(fake)
			source := path.Join("/downloads", test.folder)
			for _, dir := range []string{source, "/library"} {
				if err := fsys.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			file, err := fsys.Create(path.Join(source, "a8f3e9c1d2.mkv"))
			if err != nil {
				t.Fatal(err)
			}
			_, _ = file.Write([]byte("episode"))
			_ = file.Close()
			unit := inspect.Unit{Media: []inspect.File{{RelPath: "a8f3e9c1d2.mkv", SizeBytes: 7, Class: inspect.ClassMedia}}}

			free, total := int64(1<<40), int64(1<<40)
			reader := library.NewSeriesReader(opened)
			importer := tv.NewImporter(tv.ImporterConfig{
				FS: fsys, Roots: oneRoot{settings.RootFolder{ID: 9, Path: "/library", Online: true, Writable: true, FreeBytes: &free, TotalBytes: &total}},
				Affinity: memoryAffinity{}, Physical: library.NewPhysical(opened), Series: service.Series, Reader: reader,
				Identity: library.NewIdentity(opened), Desired: library.NewDesired(opened), Acquisitions: noAcquisition{},
				Resolver:   tv.Resolver{Service: service, Reader: reader, Clock: fake, DefaultProfileID: 1, Categories: categories{}},
				Categories: categories{}, Clock: fake,
			})
			result, err := importer.ImportBatch(t.Context(), batch.Request{
				SessionID: 1, CategoryID: 3, SourcePath: source, ReleaseTitle: test.releaseTitle,
				Units: []inspect.Unit{unit}, UnitIDs: []int64{1},
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := result.Decisions[0].Decision; got != test.wantDecision || (result.Placements[0] != nil) != test.wantPlaced {
				t.Errorf("decision %q placed %v (%+v), want %q placed %v", got, result.Placements[0] != nil, result.Decisions[0], test.wantDecision, test.wantPlaced)
			}
			if !test.wantPlaced && result.Decisions[0].WorkID == nil {
				t.Error("the held unit lost its series")
			}
		})
	}
}

// searchCountingSkyhook counts the searches a resolution makes.
type searchCountingSkyhook struct {
	searchSkyhook
	searches *int
}

func (s searchCountingSkyhook) Search(ctx context.Context, term string) ([]skyhook.Series, error) {
	*s.searches++
	return s.searchSkyhook.Search(ctx, term)
}

// A download grabbed for a series is never looked up by its folder names: the provider is not asked.
func TestImportOfAGrabbedDownloadMakesNoProviderLookup(t *testing.T) {
	var searches int
	service, opened := newService(t, searchCountingSkyhook{searchSkyhook: searchSkyhook{series: fixtureSkyhook()}, searches: &searches}, fakeTVmaze{err: tvmaze.ErrNotFound})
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
		content := []byte("episode " + rel)
		_, _ = file.Write(content)
		_ = file.Close()
		return inspect.File{RelPath: rel, SizeBytes: int64(len(content)), Class: inspect.ClassMedia}
	}
	reader := library.NewSeriesReader(opened)
	free, total := int64(1<<40), int64(1<<40)
	var itemID int64
	importer := tv.NewImporter(tv.ImporterConfig{
		FS: fsys, Roots: oneRoot{settings.RootFolder{ID: 9, Path: "/library", Online: true, Writable: true, FreeBytes: &free, TotalBytes: &total}},
		Affinity: memoryAffinity{}, Physical: library.NewPhysical(opened), Series: service.Series, Reader: reader,
		Identity: library.NewIdentity(opened), Desired: library.NewDesired(opened), Acquisitions: acquisitionLate{&itemID},
		Resolver:   tv.Resolver{Service: service, Reader: reader, Clock: fake, DefaultProfileID: 1, Categories: categories{}},
		Categories: categories{}, Clock: fake,
	})
	first, err := importer.ImportBatch(t.Context(), batch.Request{SessionID: 1, CategoryID: 3, SourcePath: "/downloads", UnitIDs: []int64{1},
		Units: []inspect.Unit{{Directory: "Example.Show.S01", Media: []inspect.File{write("Example.Show.S01/Example.Show.S01E01.mkv")}}}})
	if err != nil || first.Decisions[0].WorkID == nil || searches == 0 {
		t.Fatalf("first import = %+v, %v, searches %d; want the series found by a search", first.Decisions, err, searches)
	}
	items, err := library.NewDesired(opened).AlbumItemsForWork(t.Context(), *first.Decisions[0].WorkID)
	if err != nil || len(items) == 0 {
		t.Fatalf("items = %+v, %v", items, err)
	}
	itemID = items[0].ID
	before, acquisitionID := searches, int64(1)
	if _, err := importer.ImportBatch(t.Context(), batch.Request{SessionID: 2, CategoryID: 3, SourcePath: "/downloads", UnitIDs: []int64{2}, AcquisitionID: &acquisitionID,
		Units: []inspect.Unit{{Directory: "holiday", Media: []inspect.File{write("holiday/Example.Show.S01E02.mkv")}}}}); err != nil {
		t.Fatal(err)
	}
	if searches != before {
		t.Errorf("provider searches for a grabbed download = %d, want 0", searches-before)
	}
}

// acquisitionLate is a download grabbed for an item known only after the first import.
type acquisitionLate struct{ itemID *int64 }

func (a acquisitionLate) Get(context.Context, int64) (library.Acquisition, error) {
	if *a.itemID == 0 {
		return library.Acquisition{}, nil
	}
	return library.Acquisition{DesiredItemID: a.itemID}, nil
}

// RES-1: a specials folder is placed on the series its season folder was placed on, by the memory of their shared parent.
func TestImportPlacesASpecialsFolderOnTheSeriesItsSeasonFolderWasPlacedOn(t *testing.T) {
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
		_, _ = file.Write([]byte("episode " + rel))
		_ = file.Close()
		return inspect.File{RelPath: rel, SizeBytes: int64(len("episode " + rel)), Class: inspect.ClassMedia}
	}
	season := inspect.Unit{Directory: "Example Show", Media: []inspect.File{write("Example Show/Season 1/Example Show - S01E01 - Episode.mkv")}}
	specials := inspect.Unit{Directory: "Example Show/Specials", Media: []inspect.File{write("Example Show/Specials/x - S00E01.mkv")}}

	reader := library.NewSeriesReader(opened)
	free, total := int64(1<<40), int64(1<<40)
	importer := tv.NewImporter(tv.ImporterConfig{
		FS: fsys, Roots: oneRoot{settings.RootFolder{ID: 9, Path: "/library", Online: true, Writable: true, FreeBytes: &free, TotalBytes: &total}},
		Affinity: memoryAffinity{}, Physical: library.NewPhysical(opened), Series: service.Series, Reader: reader,
		Identity: library.NewIdentity(opened), Desired: library.NewDesired(opened), Acquisitions: noAcquisition{},
		Resolver:   tv.Resolver{Service: service, Reader: reader, Clock: fake, DefaultProfileID: 1, Categories: categories{}, Resolved: &tv.FolderMemory{}},
		Categories: categories{}, Clock: fake,
	})
	var placed []int64
	for index, unit := range []inspect.Unit{season, specials} {
		result, err := importer.ImportBatch(t.Context(), batch.Request{
			SessionID: 1, CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}, UnitIDs: []int64{int64(80 + index)},
		})
		if err != nil {
			t.Fatal(err)
		}
		if result.Decisions[0].WorkID == nil {
			t.Fatalf("unit %d was not placed on a series: %+v", index, result.Decisions[0])
		}
		placed = append(placed, *result.Decisions[0].WorkID)
	}
	if placed[0] != placed[1] {
		t.Errorf("series = %v, want the specials on the season folder's series", placed)
	}
}

// A download whose name title puts it on an episode the series already holds is kept beside the held file, as a scan keeps it,
// instead of being skipped as nothing new.
func TestImportKeepsAFileItsTitlePutsOnAHeldEpisodeBesideTheHeldOne(t *testing.T) {
	series := secondLookSeries()
	service, opened := newService(t, searchSkyhook{series: series}, fakeTVmaze{err: tvmaze.ErrNotFound})
	fake := clock.NewFakeAtEpoch()
	fake.Set(addNow)
	fsys := fsx.NewMem(fake)
	for _, dir := range []string{"/downloads", "/library"} {
		if err := fsys.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(rel, content string) inspect.File {
		abs := path.Join("/downloads", rel)
		_ = fsys.MkdirAll(path.Dir(abs), 0o755)
		file, err := fsys.Create(abs)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = file.Write([]byte(content))
		_ = file.Close()
		return inspect.File{RelPath: rel, SizeBytes: int64(len(content)), Class: inspect.ClassMedia}
	}
	reader := library.NewSeriesReader(opened)
	free, total := int64(1<<40), int64(1<<40)
	importer := tv.NewImporter(tv.ImporterConfig{
		FS: fsys, Roots: oneRoot{settings.RootFolder{ID: 9, Path: "/library", Online: true, Writable: true, FreeBytes: &free, TotalBytes: &total}},
		Affinity: memoryAffinity{}, Physical: library.NewPhysical(opened), Series: service.Series, Reader: reader,
		Identity: library.NewIdentity(opened), Desired: library.NewDesired(opened), Acquisitions: noAcquisition{},
		Resolver:   tv.Resolver{Service: service, Reader: reader, Clock: fake, DefaultProfileID: 1, Categories: categories{}},
		Categories: categories{}, Clock: fake,
	})
	run := func(unitID int64, directory, name, content string) batch.Result {
		unit := inspect.Unit{Directory: directory, Media: []inspect.File{write(directory+"/"+name, content)}}
		result, err := importer.ImportBatch(t.Context(), batch.Request{
			SessionID: 1, CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}, UnitIDs: []int64{unitID},
		})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	title := series.Title
	first := run(1, title+" S01", title+" - S01E02 - Cold Harbour.mkv", "the held copy")
	if first.Placements[0] == nil {
		t.Fatalf("the first file was not placed: %+v", first.Decisions[0])
	}
	// Numbered as the first episode, titled as the second, which is held: placed beside it, nothing new for the first.
	second := run(2, title+" S01 again", title+" - S01E01 - Cold Harbour.mkv", "another copy of it")
	if d := second.Decisions[0]; d.Decision != library.UnitCommit || second.Placements[0] == nil || len(second.Placements[0].MediaObjectIDs) != 1 {
		t.Fatalf("second file: decision %+v, placement %+v; want it placed beside the held one", d, second.Placements[0])
	}
	list, err := seriesIn(t.Context(), opened, 3)
	if err != nil || len(list) != 1 || list[0].Counts.Present != 1 {
		t.Errorf("episodes present = %+v, %v; want the one titled episode only, the first stays empty", list, err)
	}
}

// A unit named like a film (title and the year the series first aired, no episode) is the series when its title is
// exact, so the second opinion for a film-shaped unit finds it; a year that is not the series' is not enough.
func TestAFilmShapedUnitNamedByAnExactSeriesTitleAndItsFirstYearIsThatSeries(t *testing.T) {
	for _, c := range []struct {
		name, file string
		resolved   bool
	}{
		{"first-aired year", "Example Show (2025)/Example Show (2025).mkv", true},
		{"another year", "Example Show (1992)/Example Show (1992).mkv", false},
	} {
		service, opened := newService(t, searchSkyhook{series: fixtureSkyhook()}, fakeTVmaze{err: tvmaze.ErrNotFound})
		fake := clock.NewFakeAtEpoch()
		fake.Set(addNow)
		fsys := fsx.NewMem(fake)
		reader := library.NewSeriesReader(opened)
		importer := tv.NewImporter(tv.ImporterConfig{
			FS: fsys, Roots: oneRoot{}, Affinity: memoryAffinity{}, Physical: library.NewPhysical(opened), Series: service.Series, Reader: reader,
			Identity: library.NewIdentity(opened), Desired: library.NewDesired(opened), Acquisitions: noAcquisition{},
			Resolver:   tv.Resolver{Service: service, Reader: reader, Clock: fake, Categories: categories{}},
			Categories: categories{}, Clock: fake,
		})
		folder, _, _ := strings.Cut(c.file, "/")
		unit := inspect.Unit{Directory: folder, Media: []inspect.File{{RelPath: c.file, SizeBytes: 5, Class: inspect.ClassMedia}}}
		result, err := importer.ImportBatch(t.Context(), batch.Request{
			CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}, UnitIDs: []int64{1}, Preview: true, Threshold: 0.9,
		})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		got := result.Decisions[0]
		if resolved := got.WorkID == nil && strings.Contains(got.CandidatesJSON, "1234") && got.Confidence > model.FolderLooseMatch; resolved != c.resolved {
			t.Errorf("%s: decision = %+v, resolved %v; want %v", c.name, got, resolved, c.resolved)
		}
	}
}

// importFixture is an importer over files in memory, with one online root.
type importFixture struct {
	importer tv.Importer
	fsys     *fsx.Mem
	opened   *store.Store
}

func newImportFixture(t *testing.T, series skyhook.Series, recall ...batch.Recall) importFixture {
	t.Helper()
	service, opened := newService(t, searchSkyhook{series: series}, fakeTVmaze{err: tvmaze.ErrNotFound})
	fake := clock.NewFakeAtEpoch()
	fake.Set(addNow)
	fsys := fsx.NewMem(fake)
	if err := fsys.MkdirAll("/library", 0o755); err != nil {
		t.Fatal(err)
	}
	free := int64(1 << 40)
	reader := library.NewSeriesReader(opened)
	importer := tv.NewImporter(tv.ImporterConfig{
		FS: fsys, Roots: oneRoot{settings.RootFolder{ID: 9, Path: "/library", Online: true, Writable: true, FreeBytes: &free, TotalBytes: &free}},
		Affinity: memoryAffinity{}, Physical: library.NewPhysical(opened), Series: service.Series, Reader: reader,
		Identity: library.NewIdentity(opened), Desired: library.NewDesired(opened), Acquisitions: noAcquisition{},
		Resolver:   tv.Resolver{Service: service, Reader: reader, Clock: fake, DefaultProfileID: 1, Categories: categories{}},
		Categories: categories{}, Clock: fake, Recall: append(recall, batch.Recall{})[0],
	})
	return importFixture{importer: importer, fsys: fsys, opened: opened}
}

func (f importFixture) download(t *testing.T, rel, content string) inspect.File {
	t.Helper()
	writeFile(t, f.fsys, path.Join("/downloads", rel), content)
	return inspect.File{RelPath: rel, SizeBytes: int64(len(content)), Class: inspect.ClassMedia}
}

func TestImportTakesTheSeriesFromATvshowNfoAboveTheSeasonFolder(t *testing.T) {
	fixture := newImportFixture(t, fixtureSkyhook())
	unit := inspect.Unit{Directory: "zzqx/Season 1", Media: []inspect.File{fixture.download(t, "zzqx/Season 1/S01E01.mkv", "episode")}}
	fixture.download(t, "zzqx/tvshow.nfo", `<tvshow><uniqueid type="tvdb">1234</uniqueid></tvshow>`)
	result, err := fixture.importer.ImportBatch(t.Context(), batch.Request{SessionID: 1, CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}, UnitIDs: []int64{1}})
	if err != nil || result.Placements[0] == nil {
		t.Fatalf("import with the nfo above: %+v, %v", result.Decisions, err)
	}
}

func TestCommitHeldKeepsBothFilesOfOneEpisode(t *testing.T) {
	fixture := newImportFixture(t, fixtureSkyhook())
	unit := inspect.Unit{Directory: "keep", Media: []inspect.File{
		fixture.download(t, "keep/a/S01E02.mkv", "one cut"), fixture.download(t, "keep/b/S01E02.mkv", "another cut"),
	}}
	placement, err := fixture.importer.CommitHeld(t.Context(), batch.HeldRequest{
		SessionID: 1, CategoryID: 3, SourcePath: "/downloads", Unit: unit, As: &batch.Named{Provider: tv.ProviderTVDB, ExternalID: "1234"},
	})
	if err != nil || len(placement.MediaObjectIDs) != 2 {
		t.Fatalf("placement = %+v, %v; want both files placed", placement, err)
	}
	for _, name := range []string{"Example Show - S01E02 - Episode.mkv", "Example Show - S01E02 - Episode (1).mkv"} {
		if _, err := fixture.fsys.Stat("/library/Example Show/Season 1/" + name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestCommitHeldRefusesTheIDOfAnotherProvider(t *testing.T) {
	fixture := newImportFixture(t, fixtureSkyhook())
	unit := inspect.Unit{Directory: "keep", Media: []inspect.File{fixture.download(t, "keep/S01E02.mkv", "episode")}}
	_, err := fixture.importer.CommitHeld(t.Context(), batch.HeldRequest{
		SessionID: 1, CategoryID: 3, SourcePath: "/downloads", Unit: unit, As: &batch.Named{Provider: tv.ProviderAniList, ExternalID: "1234"},
	})
	if !errors.Is(err, tv.ErrNotASeriesID) {
		t.Errorf("err = %v, want ErrNotASeriesID: the number is not TheTVDB's", err)
	}
}

// refusing refuses one file name of whatever work it is asked about first.
type refusing struct{ name string }

func (r refusing) Lookup(_ context.Context, _ int64, keys []string) ([]learned.Rule, error) {
	if len(keys) == 1 && keys[0] == r.name {
		return []learned.Rule{{ID: 1, Kind: learned.KindName, Key: r.name, WorkID: 1, Refuses: true}}, nil
	}
	return nil, nil
}

func (refusing) Applied(context.Context, time.Time, []int64) error { return nil }

func TestImportLeavesOutTheFileAPersonTookOffTheSeries(t *testing.T) {
	recall := batch.Recall{Rules: refusing{name: "show s01e01"}, Clock: clock.NewFakeAtEpoch()}
	fixture := newImportFixture(t, fixtureSkyhook(), recall)
	unit := inspect.Unit{Directory: "Example Show S01", Media: []inspect.File{
		fixture.download(t, "Example Show S01/show.s01e01.mkv", "one"), fixture.download(t, "Example Show S01/show.s01e02.mkv", "two"),
	}}
	result, err := fixture.importer.ImportBatch(t.Context(), batch.Request{
		SessionID: 1, CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}, UnitIDs: []int64{1},
	})
	if err != nil || result.Placements[0] == nil || len(result.Placements[0].MediaObjectIDs) != 1 {
		t.Fatalf("placement = %+v of %+v, %v; want the second episode only", result.Placements[0], result.Decisions, err)
	}
}

// A video of a unit that is not brought in is named on the unit, as a left subtitle is; a sample is not.
func TestImportNamesTheEpisodesItLeftInTheSource(t *testing.T) {
	service, opened := newService(t, searchSkyhook{series: fixtureSkyhook()}, fakeTVmaze{err: tvmaze.ErrNotFound})
	fake := clock.NewFakeAtEpoch()
	fake.Set(addNow)
	fsys := fsx.NewMem(fake)
	write := func(rel string) inspect.File {
		abs := path.Join("/downloads", rel)
		_ = fsys.MkdirAll(path.Dir(abs), 0o755)
		file, err := fsys.Create(abs)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = file.Write([]byte(rel))
		_ = file.Close()
		return inspect.File{RelPath: rel, SizeBytes: int64(len(rel)), Class: inspect.ClassMedia}
	}
	_ = fsys.MkdirAll("/library", 0o755)
	unit := inspect.Unit{Directory: "Example.Show.S01", Media: []inspect.File{
		write("Example.Show.S01/Example.Show.S01E01.720p.mkv"),
		write("Example.Show.S01/Example.Show.S01E77.720p.mkv"),
		write("Example.Show.S01/sample.mkv"),
	}}
	free := int64(1 << 40)
	reader := library.NewSeriesReader(opened)
	importer := tv.NewImporter(tv.ImporterConfig{
		FS: fsys, Roots: oneRoot{settings.RootFolder{ID: 9, Path: "/library", Online: true, Writable: true, FreeBytes: &free, TotalBytes: &free}},
		Affinity: memoryAffinity{}, Physical: library.NewPhysical(opened), Series: service.Series, Reader: reader,
		Identity: library.NewIdentity(opened), Desired: library.NewDesired(opened), Acquisitions: noAcquisition{},
		Resolver:   tv.Resolver{Service: service, Reader: reader, Clock: fake, DefaultProfileID: 1, Categories: categories{}},
		Categories: categories{}, Clock: fake,
	})
	result, err := importer.ImportBatch(t.Context(), batch.Request{SessionID: 1, CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}, UnitIDs: []int64{1}})
	if err != nil || result.Placements[0] == nil {
		t.Fatalf("import: %+v, %v", result.Decisions, err)
	}
	want := []library.LeftFile{{RelPath: "Example.Show.S01/Example.Show.S01E77.720p.mkv", Reason: "not_listed"}}
	if got := result.Placements[0].Left; !slices.Equal(got, want) {
		t.Errorf("left = %+v, want %+v", got, want)
	}
}

// A file the library does not know holds the episode's name: the arriving one is numbered beside it, never refused or placed over.
func TestImportNumbersAnEpisodeWhoseNameAnUnknownFileHolds(t *testing.T) {
	service, opened := newService(t, searchSkyhook{series: fixtureSkyhook()}, fakeTVmaze{err: tvmaze.ErrNotFound})
	fake := clock.NewFakeAtEpoch()
	fake.Set(addNow)
	fsys := fsx.NewMem(fake)
	const held = "/library/Example Show/Season 1/Example Show - S01E01 - Episode.mkv"
	rel := "Example.Show.S01E01.1080p.WEB-DL.DDP5.1.H.264-GRP/Example.Show.S01E01.1080p.WEB-DL.DDP5.1.H.264-GRP.mkv"
	for abs, content := range map[string]string{path.Join("/downloads", rel): "the arriving episode", held: "something else"} {
		if err := fsys.MkdirAll(path.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		file, err := fsys.Create(abs)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = file.Write([]byte(content))
		_ = file.Close()
	}
	reader, free := library.NewSeriesReader(opened), int64(1<<40)
	importer := tv.NewImporter(tv.ImporterConfig{
		FS: fsys, Roots: oneRoot{settings.RootFolder{ID: 9, Path: "/library", Online: true, Writable: true, FreeBytes: &free, TotalBytes: &free}},
		Affinity: memoryAffinity{}, Physical: library.NewPhysical(opened), Series: service.Series, Reader: reader,
		Identity: library.NewIdentity(opened), Desired: library.NewDesired(opened), Acquisitions: noAcquisition{},
		Resolver:   tv.Resolver{Service: service, Reader: reader, Clock: fake, DefaultProfileID: 1, Categories: categories{}},
		Categories: categories{}, Clock: fake,
	})
	unit := inspect.Unit{Directory: path.Dir(rel), Media: []inspect.File{{RelPath: rel, SizeBytes: 20, Class: inspect.ClassMedia}}}
	result, err := importer.ImportBatch(t.Context(), batch.Request{SessionID: 1, CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}, UnitIDs: []int64{1}})
	if err != nil || result.Placements[0] == nil {
		t.Fatalf("ImportBatch = %+v, %v, want it placed", result.Decisions, err)
	}
	for _, want := range []string{held, "/library/Example Show/Season 1/Example Show - S01E01 - Episode (1).mkv"} {
		if _, err := fsys.Stat(want); err != nil {
			t.Errorf("%s: %v", want, err)
		}
	}
}
