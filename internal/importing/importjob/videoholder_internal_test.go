package importjob

import (
	"context"
	"slices"
	"testing"

	importbatch "github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
)

// claimsNothing is a type that fits no unit and holds no video, as an ebook or comic library's is.
type claimsNothing struct{ importbatch.Importer }

func (claimsNothing) Fit(inspect.Unit) float64 { return 0 }

func (claimsNothing) TakesBookFiles() bool { return true }

// switchable holds video in the libraries named, and claims every unit.
type switchable struct {
	importbatch.Importer
	video []int64
}

func (s switchable) HoldsVideo(categoryID int64) bool { return slices.Contains(s.video, categoryID) }

func (switchable) Fit(inspect.Unit) float64 { return importbatch.FitFallback }

func (switchable) MatchUnits(context.Context, importbatch.MatchRequest) []importbatch.UnitMatch {
	panic("asked about a file it cannot hold")
}

// Only a library that can hold video is asked about one, whatever its type claims; the rest of the units go to all.
func TestFallbacks_AskOnlyVideoHoldersAboutAVideo(t *testing.T) {
	importers := map[string]importbatch.Importer{
		"books": claimsNothing{}, "off": switchable{}, "on": switchable{video: []int64{4}},
	}
	libraries := []Library{{CategoryID: 1, MediaType: "books"}, {CategoryID: 2, MediaType: "off"}, {CategoryID: 3, MediaType: "on"}, {CategoryID: 4, MediaType: "on"}}
	file := func(name string) inspect.File {
		return inspect.File{RelPath: name, SizeBytes: 1 << 30, Class: inspect.ClassMedia}
	}
	asked := func(unit inspect.Unit) []string {
		var got []string
		for _, route := range fallbacks(importers, libraries, unit, "own", everyType) {
			got = append(got, route.mediaType)
		}
		return got
	}

	video := inspect.Unit{Media: []inspect.File{file("Clip.mp4")}}
	if got := asked(video); !slices.Equal(got, []string{"on"}) {
		t.Errorf("a video was offered to %v, want only the type that holds it", got)
	}
	if got := fallbacks(importers, libraries, video, "own", everyType); len(got) == 1 && *got[0].category != 4 {
		t.Errorf("a video went to library %d, want the one that holds video", *got[0].category)
	}
	mixed := inspect.Unit{Media: []inspect.File{file("01.flac"), file("Bonus.mp4")}}
	if got := asked(mixed); !slices.Contains(got, "off") {
		t.Errorf("an album with a bonus video was offered to %v, want the music type too", got)
	}
	if got := Readings(t.Context(), importers, libraries[:2], "own", "/dl", video); len(got) != 0 {
		t.Errorf("readings = %v, want none", got)
	}

	job := &Job{importers: importers, unassigned: "off"}
	routes := job.routeByFit(libraries[:2], []inspect.Unit{video})
	if routes[0].importer != nil || routes[0].skip == "" {
		t.Errorf("a video no library holds was routed to %q, skip %q", routes[0].mediaType, routes[0].skip)
	}
}
