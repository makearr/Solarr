package adult

import (
	"context"
	"path"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/importing/placer"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/metadata/stashbox"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

type clipRoot struct{ root settings.RootFolder }

func (r clipRoot) RootFolder(id int64) (settings.RootFolder, bool) { return r.root, id == r.root.ID }
func (clipRoot) RootStrategy(int64) string                         { return settings.RootStrategyMostFreeSpace }
func (r clipRoot) CategoryRoots() []settings.CategoryRoot {
	return []settings.CategoryRoot{{CategoryID: 3, RootFolderID: r.root.ID, AcceptsNew: true}}
}

type clipAffinity struct{}

func (clipAffinity) PlacementAffinity(context.Context, int64, string) (int64, bool, error) {
	return 0, false, nil
}
func (clipAffinity) PlacementCounts(context.Context, int64) (map[int64]int64, error) { return nil, nil }
func (clipAffinity) SetPlacementAffinity(context.Context, int64, string, int64, int64) error {
	return nil
}

type noCategories struct{}

func (noCategories) Category(int64) (settings.Category, bool)             { return settings.Category{}, false }
func (noCategories) ProfileFor(_ settings.Category, fallback int64) int64 { return fallback }

// A clip under the size floor beside the scene is not screened, placed or held against the download.
func TestPlace_ASmallClipBesideTheSceneIsLeftAlone(t *testing.T) {
	const folder = "Invented.Pictures.20.05.14.Long.Summer.1080p"
	service, opened := newFilmServiceOn(t, &fakeServer{scenes: []stashbox.Scene{{ID: "s1", Title: "Long Summer", ReleaseDate: "2020-05-14", Duration: 600}}})
	fake := clock.NewFakeAtEpoch()
	fsys := fsx.NewMem(fake)
	for _, dir := range []string{"/downloads/" + folder, "/library"} {
		if err := fsys.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(name string, small bool) inspect.File {
		file, err := fsys.Create("/downloads/" + folder + "/" + name)
		if err != nil {
			t.Fatal(err)
		}
		content := "scene " + name
		_, _ = file.Write([]byte(content))
		_ = file.Close()
		return inspect.File{RelPath: folder + "/" + name, SizeBytes: int64(len(content)), Class: inspect.ClassMedia, Small: small}
	}
	var screened []string
	free := int64(1 << 40)
	place := placing{config: ImporterConfig{
		ImportDeps: works.ImportDeps{
			FS: fsys, Physical: library.NewPhysical(opened), Series: service.Series, Reader: service.Reader, Identity: library.NewIdentity(opened),
			Desired: service.Desired, Categories: noCategories{}, Clock: fake,
			Placer: placer.New(placer.Config{
				FS: fsys, Roots: clipRoot{settings.RootFolder{ID: 9, Path: "/library", Online: true, Writable: true, FreeBytes: &free, TotalBytes: &free}},
				Affinity: clipAffinity{}, Identity: library.NewIdentity(opened), Clock: fake,
			}),
		},
		Probe: func(_ context.Context, filePath string) (mediatool.Measured, bool) {
			screened = append(screened, path.Base(filePath))
			return mediatool.Measured{Duration: 10 * time.Minute, VideoCodec: "h264", AudioCodec: "aac"}, true
		},
	}}
	place.config.Resolver = Resolver{Service: service, Categories: noCategories{}, DefaultProfileID: 1}
	workID, err := place.ResolveNamed(t.Context(), 3, batch.Named{Provider: ProviderStashDB, ExternalID: "s1"})
	if err != nil || workID == 0 {
		t.Fatalf("add the scene: %d %v", workID, err)
	}
	unit := inspect.Unit{Directory: folder, Media: []inspect.File{write("trailer.mp4", true), write(folder+".mp4", false)}}
	placement, err := place.Place(t.Context(), batch.Request{CategoryID: 3, SourcePath: "/downloads"}, unit, workID, false)
	if err != nil || placement == nil || len(placement.MediaObjectIDs) != 1 {
		t.Fatalf("placement = %+v, %v; want the scene alone", placement, err)
	}
	for _, one := range screened {
		if one == "trailer.mp4" {
			t.Errorf("screened = %v, want the clip never looked at", screened)
		}
	}
}
