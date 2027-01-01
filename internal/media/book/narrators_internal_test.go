package book

import (
	"cmp"
	"context"
	"errors"
	"io"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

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

func TestRevertingANarratorUpgradeBringsTheOldReadingBack(t *testing.T) {
	opened := openFollowLibrary(t)
	fake := clock.NewFakeAtEpoch()
	mem := fsx.NewMem(fake)
	write := func(folder, rel string) inspect.File {
		abs := path.Join("/downloads", folder, rel)
		_ = mem.MkdirAll(path.Dir(abs), 0o755)
		file, err := mem.Create(abs)
		if err != nil {
			t.Fatal(err)
		}
		content := []byte(folder + rel)
		_, _ = file.Write(content)
		_ = file.Close()
		return inspect.File{RelPath: rel, SizeBytes: int64(len(content)), Class: inspect.ClassMedia}
	}
	if err := mem.MkdirAll("/library", 0o755); err != nil {
		t.Fatal(err)
	}
	series := library.NewSeries(opened)
	work, err := series.Upsert(t.Context(), fake.Now(), library.SeriesWrite{
		Work: library.WorkIdentity{MediaType: Audiobook.MediaType, CanonicalTitle: "The Lantern Keeper", SortTitle: "lantern keeper"},
	})
	if err != nil {
		t.Fatal(err)
	}
	desired, physical, identity := library.NewDesired(opened), library.NewPhysical(opened), library.NewIdentity(opened)
	if _, err := desired.EnsureAlbumItem(t.Context(), library.AlbumRequest{
		WorkID: work.WorkID, CategoryID: 3, ProfileID: 1, Monitored: true, RequiredWithoutParts: 1,
	}); err != nil {
		t.Fatal(err)
	}
	roots := func(int64) (string, bool) { return "/library", true }
	bin := library.NewRecycleBin(opened, mem, fake)
	remove := library.NewRemoveAndBlock(bin, library.NewBlockedContentStore(opened), library.NewBlocklistStore(opened), desired, physical, roots)
	free, total := int64(1<<40), int64(1<<40)
	disk := &losesSecondPart{FS: mem}
	recycled := 0
	placing := placing{config: ImporterConfig{
		ImportDeps: works.ImportDeps{
			FS: disk, Physical: physical, Series: series, Reader: library.NewSeriesReader(opened),
			Identity: identity, Desired: desired, Categories: rollbackCategories{}, Clock: fake,
			Placer: placer.New(placer.Config{
				FS: disk, Roots: rollbackRoot{settings.RootFolder{ID: 9, Path: "/library", Online: true, Writable: true, FreeBytes: &free, TotalBytes: &total}},
				Affinity: rollbackAffinity{}, Identity: identity, Clock: fake,
			}),
		},
		Resolver: Resolver{Service: Service{Format: Audiobook}},
		Replace: func(ctx context.Context, id, _, keeper int64, _ bool) error {
			recycled++
			_, err := remove.Do(ctx, library.RemoveAndBlockRequest{
				MediaObjectID: id, RecycleBin: true, RecycleReason: library.ReasonReplaced, RecycleRetain: time.Hour, ReplacedBy: keeper, At: fake.Now().Unix(),
			})
			return err
		},
	}}
	place := func(folder string, upgrade bool) (*library.Placement, error) {
		unit := inspect.Unit{Directory: ".", Media: []inspect.File{write(folder, "01.m4b"), write(folder, "02.m4b")}}
		return placing.Place(t.Context(), batch.Request{SessionID: 1, CategoryID: 3, SourcePath: path.Join("/downloads", folder)}, unit, work.WorkID, upgrade)
	}
	paths := func(placement *library.Placement) []string {
		var out []string
		for _, id := range placement.MediaObjectIDs {
			rows, err := physical.PathsForObject(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			for _, row := range rows {
				out = append(out, path.Join("/library", row.RelPath))
			}
		}
		return out
	}
	there := func(files []string) (found int) {
		for _, file := range files {
			if _, err := mem.Stat(file); err == nil {
				found++
			}
		}
		return found
	}
	first, err := place("Mara Quell - The Lantern Keeper (read by Ana Feld)", false)
	if err != nil {
		t.Fatal(err)
	}
	old := paths(first)
	if err := series.SetPreferredNarrators(t.Context(), fake.Now(), work.WorkID, []string{"Tobin Reyes"}); err != nil {
		t.Fatal(err)
	}
	// A second file that does not arrive whole leaves the old set where it is.
	disk.broken = true
	if _, err := place("Mara Quell - The Lantern Keeper - Tobin Reyes 1", true); err == nil {
		t.Fatal("a set missing a part was placed")
	}
	disk.broken = false
	if recycled != 0 || there(old) != 2 {
		t.Fatalf("recycled %d of the old set, %d of it left", recycled, there(old))
	}
	second, err := place("Mara Quell - The Lantern Keeper - Tobin Reyes", true)
	if err != nil {
		t.Fatal(err)
	}
	replacement := paths(second)
	if recycled != 2 || there(old) != 0 || there(replacement) != 2 {
		t.Fatalf("recycled %d, old left %d, new %d", recycled, there(old), there(replacement))
	}

	sessions := library.NewImportSessions(opened)
	categoryID := int64(3)
	sessionID, err := sessions.Create(t.Context(), library.NewSession{
		SourcePath: "/downloads/x", Origin: library.ImportOriginManual, CategoryID: &categoryID, Threshold: 0.9, StartedAt: 100,
	})
	if err != nil {
		t.Fatal(err)
	}
	units, err := sessions.AddUnits(t.Context(), sessionID, []library.NewUnit{{RelPath: ".", Shape: library.UnitSet, FileCount: 2, Bytes: 1, EvidenceJSON: "{}"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := sessions.SetUnitDecisions(t.Context(), sessionID, []library.UnitDecision{{UnitID: units[0], Decision: library.UnitCommit, Confidence: 0.95}}); err != nil {
		t.Fatal(err)
	}
	if err := sessions.RecordPlacement(t.Context(), units[0], *second); err != nil {
		t.Fatal(err)
	}
	if err := sessions.Finish(t.Context(), sessionID, library.ImportDone, 150, ""); err != nil {
		t.Fatal(err)
	}
	result, err := library.NewImportRevert(sessions, physical, identity, bin, roots).Revert(t.Context(), sessionID, library.Recycling{Retain: time.Hour}, 200)
	if err != nil {
		t.Fatal(err)
	}
	if there(old) != 2 || there(replacement) != 0 || len(result.Restored) != 2 || len(result.NotRestored) != 0 {
		t.Fatalf("old %d new %d, restored %+v, not %+v", there(old), there(replacement), result.Restored, result.NotRestored)
	}
	// The rescan a revert queues reads these rows' folder back into the library.
	for _, entry := range result.Restored {
		if entry.RootFolderID == nil || *entry.RootFolderID != 9 {
			t.Errorf("restored entry names no root: %+v", entry)
		}
	}
	_, held, err := library.NewSeriesReader(opened).Narrators(t.Context(), work.WorkID, RoleNarrator)
	if err != nil || !slices.Equal(held, []string{"Ana Feld"}) {
		t.Errorf("held %q, %v", held, err)
	}
}

// losesSecondPart fails every way of putting a second part into the library while broken.
type losesSecondPart struct {
	fsx.FS
	broken bool
}

func (f *losesSecondPart) refuses(target string) error {
	if f.broken && strings.HasPrefix(target, "/library/") && strings.Contains(path.Base(target), "2") {
		return errors.New("no space left")
	}
	return nil
}

func (f *losesSecondPart) Link(from, to string) error {
	return cmp.Or(f.refuses(to), f.FS.Link(from, to))
}

func (f *losesSecondPart) Reflink(from, to string) error {
	return cmp.Or(f.refuses(to), f.FS.Reflink(from, to))
}

func (f *losesSecondPart) Create(target string) (io.WriteCloser, error) {
	if err := f.refuses(target); err != nil {
		return nil, err
	}
	return f.FS.Create(target)
}

func (f *losesSecondPart) Append(target string) (io.WriteCloser, error) {
	if err := f.refuses(target); err != nil {
		return nil, err
	}
	return f.FS.Append(target)
}

func (f *losesSecondPart) Rename(from, to string) error {
	return cmp.Or(f.refuses(to), f.FS.Rename(from, to))
}
