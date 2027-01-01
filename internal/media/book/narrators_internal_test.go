package book

import (
	"context"
	"errors"
	"path"
	"slices"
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
)

func TestPreferredNarrator_RanksAndReplacesOnlyByName(t *testing.T) {
	judged := func(w wanted, name string) (model.Decision, bool) {
		release := w.heard(works.Release{}, name)
		decision := model.Decision{Outcome: model.OutcomeAccept}
		if release.Plausible != nil {
			release.Plausible(&decision)
		}
		return decision, len(decision.Components) == 1
	}
	named, other := "Mara Quell - The Lantern Keeper (read by Tobin Reyes)", "Mara Quell - The Lantern Keeper (read by Ana Feld)"
	first := wanted{title: "The Lantern Keeper", authors: []string{"Mara Quell"}, preferred: []string{"Tobin Reyes"}}
	if decision, ranked := judged(first, named); decision.Outcome != model.OutcomeAccept || !ranked {
		t.Errorf("the wanted reader ranks first: %+v", decision)
	}
	if decision, ranked := judged(first, other); decision.Outcome != model.OutcomeAccept || ranked {
		t.Errorf("another reading fills the gap: %+v", decision)
	}
	first.rereading = true
	if decision, _ := judged(first, other); decision.Outcome != model.OutcomeReject || decision.Rejections[0].Got != "Ana Feld" {
		t.Errorf("another reading replaces nothing: %+v", decision)
	}
	if decision, ranked := judged(first, named); decision.Outcome != model.OutcomeAccept || !ranked {
		t.Errorf("the wanted reading replaces: %+v", decision)
	}
	var asked []string
	for _, query := range (bookSpec{}).Queries(first)[0] {
		asked = append(asked, query.Text)
	}
	if !slices.Contains(asked, "Mara Quell The Lantern Keeper Tobin Reyes") {
		t.Errorf("queries %q", asked)
	}
}

func TestReadByOther(t *testing.T) {
	for _, c := range []struct {
		preferred, held []string
		want            bool
	}{
		{nil, []string{"Ana Feld"}, false},
		{[]string{"Tobin Reyes"}, nil, false},
		{[]string{"Tobin Reyes"}, []string{"Ana Feld"}, true},
		{[]string{"Tobin Reyes"}, []string{"Ana Feld", "Reyes, Tobin"}, false},
		{[]string{"Tobin Reyes", "Ana Feld"}, []string{"Ana Feld"}, false},
	} {
		if got := readByOther(c.preferred, c.held); got != c.want {
			t.Errorf("readByOther(%q, %q) = %v", c.preferred, c.held, got)
		}
	}
}

func TestPlaceReplacesAReadingOnlyWithAWantedNarrator(t *testing.T) {
	opened := openFollowLibrary(t)
	fake := clock.NewFakeAtEpoch()
	fsys := fsx.NewMem(fake)
	write := func(folder, rel string) inspect.File {
		abs := path.Join("/downloads", folder, rel)
		_ = fsys.MkdirAll(path.Dir(abs), 0o755)
		file, err := fsys.Create(abs)
		if err != nil {
			t.Fatal(err)
		}
		content := []byte(folder + rel)
		_, _ = file.Write(content)
		_ = file.Close()
		return inspect.File{RelPath: rel, SizeBytes: int64(len(content)), Class: inspect.ClassMedia}
	}
	if err := fsys.MkdirAll("/library", 0o755); err != nil {
		t.Fatal(err)
	}
	series := library.NewSeries(opened)
	work, err := series.Upsert(t.Context(), fake.Now(), library.SeriesWrite{
		Work: library.WorkIdentity{MediaType: Audiobook.MediaType, CanonicalTitle: "The Lantern Keeper", SortTitle: "lantern keeper"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := library.NewDesired(opened).EnsureAlbumItem(t.Context(), library.AlbumRequest{
		WorkID: work.WorkID, CategoryID: 3, ProfileID: 1, Monitored: true, RequiredWithoutParts: 1,
	}); err != nil {
		t.Fatal(err)
	}
	free, total := int64(1<<40), int64(1<<40)
	identity := library.NewIdentity(opened)
	var replaced []int64
	placing := placing{config: ImporterConfig{
		ImportDeps: works.ImportDeps{
			FS: fsys, Physical: library.NewPhysical(opened), Series: series, Reader: library.NewSeriesReader(opened),
			Identity: identity, Desired: library.NewDesired(opened), Categories: rollbackCategories{}, Clock: fake,
			Placer: placer.New(placer.Config{
				FS: fsys, Roots: rollbackRoot{settings.RootFolder{ID: 9, Path: "/library", Online: true, Writable: true, FreeBytes: &free, TotalBytes: &total}},
				Affinity: rollbackAffinity{}, Identity: identity, Clock: fake,
			}),
		},
		Resolver: Resolver{Service: Service{Format: Audiobook}},
		Replace: func(_ context.Context, id, _, _ int64, _ bool) error {
			replaced = append(replaced, id)
			return nil
		},
	}}
	place := func(folder string, upgrade bool) (*library.Placement, error) {
		unit := inspect.Unit{Directory: ".", Media: []inspect.File{write(folder, "01.m4b"), write(folder, "02.m4b")}}
		return placing.Place(t.Context(), batch.Request{SessionID: 1, CategoryID: 3, SourcePath: path.Join("/downloads", folder)}, unit, work.WorkID, upgrade)
	}
	first, err := place("Mara Quell - The Lantern Keeper (read by Ana Feld)", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := series.SetPreferredNarrators(t.Context(), fake.Now(), work.WorkID, []string{"Tobin Reyes"}); err != nil {
		t.Fatal(err)
	}
	reader := library.NewSeriesReader(opened)
	if preferred, held, err := reader.Narrators(t.Context(), work.WorkID, RoleNarrator); err != nil || !readByOther(preferred, held) {
		t.Fatalf("held %q preferred %q %v", held, preferred, err)
	}
	if _, err := place("Mara Quell - The Lantern Keeper retail", true); !errors.Is(err, batch.ErrNothingToPlace) {
		t.Fatalf("a release naming no wanted reader was placed: %v", err)
	}
	if _, err := place("Mara Quell - The Lantern Keeper - Tobin Reyes", false); !errors.Is(err, batch.ErrNothingToPlace) {
		t.Fatalf("placed without an upgrade: %v", err)
	}
	if _, err := place("Mara Quell - The Lantern Keeper - Tobin Reyes", true); err != nil {
		t.Fatal(err)
	}
	slices.Sort(replaced)
	if !slices.Equal(replaced, first.MediaObjectIDs) {
		t.Errorf("replaced %v, want %v", replaced, first.MediaObjectIDs)
	}
	if preferred, held, err := reader.Narrators(t.Context(), work.WorkID, RoleNarrator); err != nil || readByOther(preferred, held) {
		t.Errorf("still wanted again: held %q, %v", held, err)
	}
}
