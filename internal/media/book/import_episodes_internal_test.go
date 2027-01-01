package book

import (
	"context"
	"log/slog"
	"path"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/importing/placer"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// A folder import into a news library places the files the way the scan does: one show, one part per episode.
func TestImport_AShowFolderBecomesOneShowWithItsEpisodesAsParts(t *testing.T) {
	opened := openFollowLibrary(t)
	fake := clock.NewFakeAtEpoch()
	fsys := fsx.NewMem(fake)
	for _, directory := range []string{"/downloads", "/library"} {
		if err := fsys.MkdirAll(directory, 0o755); err != nil {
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
	unit := inspect.Unit{Directory: "Daily Lantern", Media: []inspect.File{write("Daily Lantern/Special 2024-03-01.mp3"), write("Daily Lantern/Special 2024-04-05.mp3")}}
	free, total := int64(1<<40), int64(1<<40)
	identity := library.NewIdentity(opened)
	service := Service{
		Shows: &ShowCache{Source: oneEpisodeFeed{}}, Format: Audiobook, Series: library.NewSeries(opened), Reader: library.NewSeriesReader(opened),
		Desired: library.NewDesired(opened), Franchises: library.NewFranchises(opened), Exclusions: library.NewExclusions(opened), Clock: fake, Logger: slog.New(slog.DiscardHandler),
	}
	tags := &countingTags{}
	importing := placing{config: ImporterConfig{
		ImportDeps: works.ImportDeps{
			FS: fsys, Physical: library.NewPhysical(opened), Series: library.NewSeries(opened), Reader: library.NewSeriesReader(opened),
			Identity: identity, Desired: library.NewDesired(opened), Categories: newsImportCategories{}, Clock: fake,
			Placer: placer.New(placer.Config{
				FS: fsys, Roots: rollbackRoot{settings.RootFolder{ID: 9, Path: "/library", Online: true, Writable: true, FreeBytes: &free, TotalBytes: &total}},
				Affinity: rollbackAffinity{}, Identity: identity, Clock: fake,
			}),
		},
		Resolver: Resolver{Service: service, Categories: newsCategories{kind: "news"}},
		Matcher:  Matcher{Resolver: Resolver{Service: service, Categories: newsCategories{kind: "news"}}, Tags: tags, episodes: &resolvedEpisodes{}},
	}}
	request := batch.Request{SessionID: 1, CategoryID: 3, SourcePath: "/downloads"}
	workID, candidates := matchUnit(t, importing, request, unit)
	if workID <= 0 || candidates != nil {
		t.Fatalf("Resolve = %d, %v; want the show work", workID, candidates)
	}
	placement, err := importing.Place(t.Context(), request, unit, workID, false)
	if err != nil || placement == nil || len(placement.MediaObjectIDs) != 2 {
		t.Fatalf("Place = %+v, %v; want both episodes placed", placement, err)
	}
	if tags.calls != 1 {
		t.Errorf("the unit's tags were read %d times across Resolve and Place, want once", tags.calls)
	}
	var shows, parts, attached int
	row := opened.Read().QueryRowContext(t.Context(), `SELECT (SELECT COUNT(*) FROM work WHERE subtype = 'Show'), (SELECT COUNT(*) FROM work_part), (SELECT COUNT(*) FROM desired_item_file WHERE media_ref <> '')`)
	if err := row.Scan(&shows, &parts, &attached); err != nil || shows != 1 || parts != 2 || attached != 2 {
		t.Errorf("shows %d parts %d attached %d (%v), want 1, 2, 2", shows, parts, attached, err)
	}
	if got, want := filesUnder(t, fsys, "/library"), []string{"/library/Daily Lantern/Special 2024-03-01.mp3", "/library/Daily Lantern/Special 2024-04-05.mp3"}; !reflect.DeepEqual(got, want) {
		t.Errorf("library holds %v, want %v", got, want)
	}
	again, err := importing.Place(t.Context(), batch.Request{SessionID: 2, CategoryID: 3, SourcePath: "/downloads"}, inspect.Unit{Directory: "Daily Lantern", Media: []inspect.File{write("Daily Lantern/Special 2024-05-09.mp3")}}, workID, false)
	if err != nil || again == nil {
		t.Errorf("a later episode of the same show: %+v, %v; want it placed", again, err)
	}
}

// countingTags answers no tags and counts how often it was asked.
type countingTags struct{ calls int }

func (c *countingTags) ReadTags(_ context.Context, paths []string) ([]mediatool.Probe, error) {
	c.calls++
	return make([]mediatool.Probe, len(paths)), nil
}

type newsImportCategories struct{}

func (newsImportCategories) Category(int64) (settings.Category, bool) {
	return settings.Category{ID: 3, MediaType: "audiobook", Kind: "news"}, true
}

// matchUnit is the import's match of one unit and the add of a show it names, as its batch asks them.
func matchUnit(t *testing.T, importing placing, request batch.Request, unit inspect.Unit) (int64, []model.Identification) {
	t.Helper()
	request.Units = []inspect.Unit{unit}
	match := importing.config.Matcher.MatchUnits(t.Context(), batch.MatchRequestOf(request, false))[0]
	if match.External == nil {
		return match.WorkID, match.Candidates
	}
	named := batch.Named{Provider: match.External.Provider, ExternalID: match.External.ExternalID}
	workID, _, err := importing.ResolveNamedHeld(t.Context(), batch.HeldRequest{CategoryID: request.CategoryID, SourcePath: request.SourcePath, Unit: unit}, named)
	if err != nil {
		t.Fatalf("add the show %+v: %v", named, err)
	}
	return workID, match.Candidates
}

func (newsImportCategories) ProfileFor(_ settings.Category, fallback int64) int64 { return fallback }
