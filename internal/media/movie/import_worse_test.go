package movie_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media/movie"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/metadata/tmdb"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// A download no better than the film the library holds is turned away by the upgrade rule itself, not held: its folder
// can go.
func TestImportOfAWorseDownloadIsTurnedAway(t *testing.T) {
	cache := settingsCache(t)
	// The harness's one root serves category 3.
	var category settings.Category
	for _, name := range []string{"Other", "More", "Movies"} {
		var err error
		if category, err = cache.CreateCategory(t.Context(), movie.MediaType, name, 1); err != nil {
			t.Fatal(err)
		}
	}
	profile := movieProfile(t, cache, "Movie HD 1080p")
	if err := cache.SetCategoryQuality(t.Context(), category.ID, []int64{profile}, nil, nil); err != nil {
		t.Fatal(err)
	}
	height := 1080
	var itemID int64
	film := simpleMovie(603, "The Example Film", "1999-03-30")
	importer, _, write, _, opened := newImporterTuned(t, byTitle{movies: []tmdb.Movie{film}}, 1<<40, grabbedFor{&itemID}, categories{},
		func(config *movie.ImporterConfig) {
			config.Snapshot = cache.Snapshot
			config.Probe = func(context.Context, string) (mediatool.Measured, bool) {
				return mediatool.Measured{Duration: 100 * time.Minute, VideoCodec: "h264", AudioCodec: "aac", Width: height * 16 / 9, Height: height}, true
			}
		})
	unit := func(folder string) []inspect.Unit {
		return []inspect.Unit{{Directory: folder, Media: []inspect.File{write(folder + "/film.mkv")}}}
	}
	first, err := importer.ImportBatch(t.Context(), batch.Request{SessionID: 1, CategoryID: category.ID, SourcePath: "/downloads", UnitIDs: []int64{5}, Units: unit("The.Example.Film.1999.1080p")})
	if err != nil || first.Placements[0] == nil {
		t.Fatalf("first import = %+v, %v", first.Decisions, err)
	}
	workID := first.Placements[0].WorkID
	desired := library.NewDesired(opened)
	pinProfile(t, opened, workID, profile)
	items, err := desired.AlbumItemsForWork(t.Context(), workID)
	if err != nil || len(items) != 1 {
		t.Fatalf("items = %+v, %v", items, err)
	}
	itemID = items[0].ID
	if err := library.NewPhysical(opened).RecordMeasured(t.Context(), first.Placements[0].MediaObjectIDs[0],
		library.AttributeClaim{Resolution: "1080p", VideoCodec: "h264", Container: "mkv"}, library.MeasuredScalars{}, "", 1); err != nil {
		t.Fatal(err)
	}
	if err := desired.SetAlbumState(t.Context(), itemID, works.StateUpgradable, 2); err != nil {
		t.Fatal(err)
	}

	height = 480
	acquisitionID := int64(1)
	result, err := importer.ImportBatch(t.Context(), batch.Request{SessionID: 2, CategoryID: category.ID, SourcePath: "/downloads", UnitIDs: []int64{6},
		Units: unit("The.Example.Film.1999.480p"), AcquisitionID: &acquisitionID})
	if err != nil {
		t.Fatal(err)
	}
	want := library.UnitDecision{UnitID: 6, Decision: library.UnitSkip, Reason: library.UnitReasonWorse}
	if got := result.Decisions[0]; !reflect.DeepEqual(got, want) || result.Placements[0] != nil {
		t.Errorf("decision %+v, placement %+v; want %+v and nothing placed", got, result.Placements[0], want)
	}
}
