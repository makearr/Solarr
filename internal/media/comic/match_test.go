package comic

import (
	"testing"

	"github.com/makearr/Solarr/internal/identify/comicinfo"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media/works"
)

// A scan has read each archive once: the match takes the embedded id from what it read and opens no file again.
func TestMatchUnits_InPlaceReadsNoArchiveTheScanRead(t *testing.T) {
	opened := comicStore(t)
	service := serviceOn(opened, Sources{ComicVine: namedSeries{fakeComicVine{issues: lanternIssues}}})
	rel := "Unknown Folder/Wrong Name 007.cbz"
	matcher := Matcher{Resolver: Resolver{Service: service, Categories: inLibrary{}, DefaultProfileID: 1}}
	info, err := comicinfo.ParseComicInfo([]byte(`<ComicInfo><Series>Wrong Name</Series><Number>1</Number><Web>https://comicvine.gamespot.com/wrong-name/4050-4050/</Web></ComicInfo>`))
	if err != nil {
		t.Fatal(err)
	}
	matcher.read = map[string]Facts{rel: {ComicInfo: &info}}
	request := batch.MatchRequest{CategoryID: 3, SourcePath: scanRoot, InPlace: true, Units: []inspect.Unit{{Media: []inspect.File{{RelPath: rel}}}}}

	matches := matcher.MatchUnits(t.Context(), request)
	if len(matches) != 1 || matches[0].WorkID != 0 || matches[0].External == nil || matches[0].External.ExternalID != "4050" {
		t.Fatalf("matches = %+v, want the series the embedded id names, not yet added", matches)
	}
	if matches[0].External.Title == "" {
		t.Errorf("the held candidate has no title: %+v", matches[0].External)
	}
	if _, found := service.WorkByIDs(t.Context(), map[string]string{ProviderComicVine: "4050"}); found {
		t.Fatal("identifying added the series")
	}
	matches = works.EnsureMatched(t.Context(), matcher.Resolver, matcher, nil, MediaType, request, matches)
	held, found := service.WorkByIDs(t.Context(), map[string]string{ProviderComicVine: "4050"})
	if !found || matches[0].WorkID != held {
		t.Fatalf("matches = %+v, want the series the embedded id names (%d)", matches, held)
	}
	if got := matches[0].Files[rel]; got.Unplaced || len(got.Parts) != 1 || got.Parts[0].MediaRef != "issue:1" {
		t.Errorf("file = %+v, want placed on issue 1 as its metadata numbers it", got)
	}
}
