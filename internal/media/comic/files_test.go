package comic

import (
	"context"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/learned"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

func TestPlaceFile_PutsTheFileOnTheNumberTyped(t *testing.T) {
	opened := comicStore(t)
	service := serviceOn(opened, Sources{ComicVine: fakeComicVine{issues: lanternIssues}})
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	if err := fsys.MkdirAll(scanRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	consumer := NewConsumer(ConsumerConfig{
		FS: fsys, Physical: library.NewPhysical(opened), Unidentified: library.NewUnidentified(opened), Service: service, Clock: clock.NewFakeAtEpoch(),
		Identity: library.NewIdentity(opened), Desired: library.NewDesired(opened),
		Matcher: Matcher{Resolver: Resolver{Service: service, Categories: inLibrary{}, DefaultProfileID: 1}},
	})
	files := []scan.Observed{scanned(t, fsys, "Nobody Knows/Nobody Knows 105.cbz", "")}
	if err := consumer.Observe(t.Context(), settings.RootFolder{ID: 1, Path: scanRoot, Online: true}, 3, files); err != nil {
		t.Fatal(err)
	}
	var object int64
	if err := opened.Read().QueryRowContext(t.Context(), `SELECT media_object_id FROM library_path`).Scan(&object); err != nil {
		t.Fatal(err)
	}
	var taught []learned.Rule
	placing := Files{
		Resolver: Resolver{Service: service, Categories: inLibrary{}, DefaultProfileID: 1}, FS: fsys, Clock: clock.NewFakeAtEpoch(),
		Unidentified: library.NewUnidentified(opened), Physical: library.NewPhysical(opened),
		RootPath:  func(int64) (string, bool) { return scanRoot, true },
		Numbering: func(_ context.Context, rule learned.Rule) { taught = append(taught, rule) },
	}

	work, placed, err := placing.PlaceFile(t.Context(), 3, object, media.Placement{Provider: ProviderComicVine, ExternalID: "4050", Parts: []int{2}}, false)
	if err != nil || placed != 1 {
		t.Fatalf("placed = %d, %v", placed, err)
	}
	var ref string
	if err := opened.Read().QueryRowContext(t.Context(), `SELECT f.media_ref FROM desired_item_file f JOIN desired_item i ON i.id = f.desired_item_id WHERE i.work_id = ?`, work).Scan(&ref); err != nil {
		t.Fatal(err)
	}
	if ref != "issue:2" || len(taught) != 1 || taught[0].Part != 2 {
		t.Errorf("on %q, taught %+v", ref, taught)
	}
}
