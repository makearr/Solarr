package subtitles

import (
	"context"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/subtitlefile"
)

type fakeProfiles []settings.SubtitleProfile

func (f fakeProfiles) SubtitleProfiles(context.Context) ([]settings.SubtitleProfile, error) {
	return f, nil
}

type fakeFiles []library.VideoFile

func (f fakeFiles) VideoFiles(_ context.Context, _ []int64, after int64, size int) ([]library.VideoFile, error) {
	var page []library.VideoFile
	for _, file := range f {
		if file.MediaObjectID > after && len(page) < size {
			page = append(page, file)
		}
	}
	return page, nil
}

// searchForced is a quality profile that downloads forced subtitles too.
func searchForced(context.Context, int64, int64) (subtitlefile.Policy, error) {
	return subtitlefile.Policy{SearchForced: true}, nil
}

// noForced is a quality profile that keeps no forced subtitles.
func noForced(context.Context, int64, int64) (subtitlefile.Policy, error) {
	return subtitlefile.Policy{DropForced: true}, nil
}

func TestLister_MissingListsOnlyFilesLackingAWantedSubtitleAndPages(t *testing.T) {
	english := library.SubtitleTrack{Language: "en"}
	files := fakeFiles{
		{MediaObjectID: 1, Tracks: []library.SubtitleTrack{english}},
		{MediaObjectID: 2},
		{MediaObjectID: 3, Tracks: []library.SubtitleTrack{english}},
		{MediaObjectID: 4},
	}
	profile := settings.SubtitleProfile{CategoryID: 5, Enabled: true, Languages: []string{"en"}}
	lister := Lister{Profiles: fakeProfiles{profile}, Files: files, Roots: func(int64) []int64 { return []int64{9} }, Policies: noForced}

	found, next, err := lister.Missing(t.Context(), 5, 0, 1)
	if err != nil || len(found) != 1 || found[0].File.MediaObjectID != 2 || next != 2 {
		t.Fatalf("first page = %+v next %d, %v; want file 2, cursor 2", found, next, err)
	}
	if !reflect.DeepEqual(found[0].Missing, []subtitlefile.Want{{Language: "en"}}) {
		t.Errorf("missing = %+v", found[0].Missing)
	}
	found, next, err = lister.Missing(t.Context(), 5, next, 5)
	if err != nil || len(found) != 1 || found[0].File.MediaObjectID != 4 || next != 0 {
		t.Errorf("second page = %+v next %d, %v; want file 4 and the end", found, next, err)
	}
	off := Lister{Profiles: fakeProfiles{{CategoryID: 5, Languages: []string{"en"}}}, Files: files, Roots: func(int64) []int64 { return []int64{9} }}
	if found, _, _ := off.Missing(t.Context(), 5, 0, 5); len(found) != 0 {
		t.Errorf("a profile that is off listed %+v", found)
	}
}

// A whole-library count is kept per wanted language, forced ones apart, and counts only what lacks them.
func TestLister_CountMissingCountsEachWantedLanguageAndForcedApart(t *testing.T) {
	files := fakeFiles{
		{MediaObjectID: 1, Tracks: []library.SubtitleTrack{{Language: "en"}}},
		{MediaObjectID: 2},
		{MediaObjectID: 3, Tracks: []library.SubtitleTrack{{Language: "de"}}},
	}
	profile := settings.SubtitleProfile{CategoryID: 5, Enabled: true, Languages: []string{"en", "de"}}
	lister := Lister{Profiles: fakeProfiles{profile}, Files: files, Roots: func(int64) []int64 { return []int64{9} }, Policies: searchForced}

	got, err := lister.CountMissing(t.Context(), 5)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int64{"en": 2, "de": 2, "en.forced": 3, "de.forced": 3}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("counts = %v, want %v", got, want)
	}
}

// The list under a language has as many files as that language's counter says.
func TestLister_MissingInAgreesWithTheCounterOfEachWant(t *testing.T) {
	var files fakeFiles
	for id := int64(1); id <= 7; id++ {
		file := library.VideoFile{MediaObjectID: id}
		if id%2 == 0 {
			file.Tracks = []library.SubtitleTrack{{Language: "en"}}
		}
		if id%3 == 0 {
			file.Tracks = append(file.Tracks, library.SubtitleTrack{Language: "de", Forced: true})
		}
		files = append(files, file)
	}
	profile := settings.SubtitleProfile{CategoryID: 5, Enabled: true, Languages: []string{"en", "de"}}
	lister := Lister{Profiles: fakeProfiles{profile}, Files: files, Roots: func(int64) []int64 { return []int64{9} }, Policies: searchForced}

	counts, err := lister.CountMissing(t.Context(), 5)
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range counts {
		var listed int64
		for after := int64(0); ; {
			found, next, err := lister.MissingIn(t.Context(), 5, after, key, 2)
			if err != nil {
				t.Fatal(err)
			}
			listed += int64(len(found))
			if next == 0 {
				break
			}
			after = next
		}
		if listed != want {
			t.Errorf("%s: listed %d files, counter says %d", key, listed, want)
		}
	}
	if len(counts) != 4 {
		t.Errorf("counts = %v, want the four wants", counts)
	}
}

// A downloaded forced subtitle is only searched again where the profile searches for forced ones.
func TestLister_UpgradableListsForcedSubtitlesOnlyWhereTheyAreSearched(t *testing.T) {
	files := fakeFiles{{MediaObjectID: 1, Tracks: []library.SubtitleTrack{{Sidecar: true, Provider: "a", Language: "en", Forced: true, Score: 10}}}}
	profile := settings.SubtitleProfile{CategoryID: 5, Enabled: true, Languages: []string{"en"}}
	lister := Lister{Profiles: fakeProfiles{profile}, Files: files, Roots: func(int64) []int64 { return []int64{9} }}
	if found, _, err := lister.Upgradable(t.Context(), 5, 0, 5); err != nil || len(found) != 0 {
		t.Errorf("a kept forced subtitle was listed: %+v, %v", found, err)
	}
	lister.Policies = searchForced
	if found, _, err := lister.Upgradable(t.Context(), 5, 0, 5); err != nil || len(found) != 1 {
		t.Errorf("a searched forced subtitle was not listed: %+v, %v", found, err)
	}
}
