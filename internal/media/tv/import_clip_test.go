package tv_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media/tv"
	"github.com/makearr/Solarr/internal/metadata/tvmaze"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// A clip under the size floor beside the real episode neither lands as a second copy of it nor holds the download up,
// whether it runs long enough to pass the sample check or not; a small file that names an episode of its own is still
// judged by its running time.
func TestImport_ASmallClipBesideTheEpisodeIsLeftAlone(t *testing.T) {
	const folder = "Example.Show.S01E01.1080p.WEB-DL-GRP"
	for name, one := range map[string]struct {
		files map[string]time.Duration // true length; a name starting "small/" is under the floor
		want  int
	}{
		"a long clip":                   {map[string]time.Duration{"Example.Show.S01E01.1080p.mkv": 30 * time.Minute, "small/featurette.mkv": 8 * time.Minute}, 1},
		"a short clip":                  {map[string]time.Duration{"Example.Show.S01E01.1080p.mkv": 30 * time.Minute, "small/trailer.mkv": 40 * time.Second}, 1},
		"an unnamed episode and a clip": {map[string]time.Duration{"a8f3k.mkv": 30 * time.Minute, "small/b2.mkv": 8 * time.Minute}, 1},
		"a clip named as the episode":   {map[string]time.Duration{"Example.Show.S01E01.1080p.mkv": 30 * time.Minute, "small/Example.Show.S01E01.clip.mkv": 8 * time.Minute}, 1},
		"a small episode of its own":    {map[string]time.Duration{"Example.Show.S01E01.1080p.mkv": 30 * time.Minute, "small/Example.Show.S01E02.mkv": 28 * time.Minute}, 2},
	} {
		t.Run(name, func(t *testing.T) {
			series := fixtureSkyhook()
			// An episode's length is what a small file is judged by; 8 of 30 minutes passes the sample check.
			for index := range series.Episodes {
				series.Episodes[index].Runtime = 30
			}
			service, opened := newService(t, searchSkyhook{series: series}, fakeTVmaze{err: tvmaze.ErrNotFound})
			fake := clock.NewFakeAtEpoch()
			fake.Set(addNow)
			fsys := fsx.NewMem(fake)
			for _, dir := range []string{"/downloads/" + folder, "/library"} {
				if err := fsys.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			lengths := map[string]time.Duration{}
			unit := inspect.Unit{Directory: folder}
			for name, length := range one.files {
				base, small := strings.CutPrefix(name, "small/")
				rel := folder + "/" + base
				file, err := fsys.Create("/downloads/" + rel)
				if err != nil {
					t.Fatal(err)
				}
				_, _ = file.Write([]byte("episode " + base))
				_ = file.Close()
				lengths["/downloads/"+rel] = length
				unit.Media = append(unit.Media, inspect.File{RelPath: rel, SizeBytes: int64(len("episode " + base)), Class: inspect.ClassMedia, Small: small})
			}
			free := int64(1 << 40)
			reader := library.NewSeriesReader(opened)
			importer := tv.NewImporter(tv.ImporterConfig{
				FS: fsys, Roots: oneRoot{settings.RootFolder{ID: 9, Path: "/library", Online: true, Writable: true, FreeBytes: &free, TotalBytes: &free}},
				Affinity: memoryAffinity{}, Physical: library.NewPhysical(opened), Series: service.Series, Reader: reader,
				Identity: library.NewIdentity(opened), Desired: library.NewDesired(opened), Acquisitions: noAcquisition{},
				Resolver:   tv.Resolver{Service: service, Reader: reader, Clock: fake, DefaultProfileID: 1, Categories: categories{}},
				Categories: categories{}, Clock: fake,
				Probe: func(_ context.Context, filePath string) (mediatool.Measured, bool) {
					return mediatool.Measured{Duration: lengths[filePath], VideoCodec: "h264", AudioCodec: "aac"}, true
				},
			})
			result, err := importer.ImportBatch(t.Context(), batch.Request{SessionID: 1, CategoryID: 3, SourcePath: "/downloads",
				ReleaseTitle: folder, Units: []inspect.Unit{unit}, UnitIDs: []int64{5}})
			if err != nil {
				t.Fatal(err)
			}
			if d := result.Decisions[0]; d.Decision != library.UnitCommit || result.Placements[0] == nil ||
				len(result.Placements[0].MediaObjectIDs) != one.want {
				t.Fatalf("decision = %+v, placement %+v; want %d files placed by itself", d, result.Placements[0], one.want)
			}
		})
	}
}
