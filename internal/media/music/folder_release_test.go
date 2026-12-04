package music_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

const (
	compilationFolder = "Ixu Band - Kafu Hits (2015)"
	singleARelease    = "a1a1a1a1-0000-4000-8000-00000000000a"
	singleBRelease    = "b2b2b2b2-0000-4000-8000-00000000000b"
)

// compilationLookup knows one release group "Kafu Hits" by Ixu Band whose one release has tracks tracks.
func compilationLookup(title, credit string, tracks int) *fakeAlbumLookup {
	specs := make([]trackSpec, tracks)
	for i := range specs {
		specs[i] = traumaTracks[i%len(traumaTracks)]
	}
	return &fakeAlbumLookup{
		searches: map[string][]musicbrainz.ReleaseGroupMatch{"Ixu Band/Kafu Hits": {
			{ReleaseGroup: musicbrainz.ReleaseGroup{MBID: "rg-comp", Title: title, PrimaryType: "Album"}, ArtistCredit: credit},
		}},
		groups:   map[string]musicbrainz.ReleaseGroup{"rg-comp": {MBID: "rg-comp", Title: title, PrimaryType: "Album"}},
		releases: map[string][]musicbrainz.Release{"rg-comp": {releaseOf("rel-comp", title, "official", "2015-03-02", specs)}},
	}
}

func TestFolderRelease(t *testing.T) {
	confirmedAsks := []string{"search:Ixu Band/Kafu Hits", "releases:rg-comp"}
	for name, tc := range map[string]struct {
		folder string
		files  int
		lookup *fakeAlbumLookup
		want   string
		asked  []string
	}{
		"a release of the folder's name and track count": {compilationFolder, 6, compilationLookup("Kafu Hits", "Ixu Band", 6), "rg-comp", confirmedAsks},
		"a bonus track still fits":                       {compilationFolder, 7, compilationLookup("Kafu Hits", "Ixu Band", 6), "rg-comp", confirmedAsks},
		"a tenth of the folder still fits":               {compilationFolder, 62, compilationLookup("Kafu Hits", "Ixu Band", 56), "rg-comp", confirmedAsks},
		"more than a tenth off is another release":       {compilationFolder, 62, compilationLookup("Kafu Hits", "Ixu Band", 55), "", confirmedAsks},
		"loose singles are no release of that size":      {compilationFolder, 12, compilationLookup("Kafu Hits", "Ixu Band", 6), "", confirmedAsks},
		"another title is not the folder's release":      {compilationFolder, 6, compilationLookup("Kafu Hits Live at Pedo", "Ixu Band", 6), "", confirmedAsks[:1]},
		"another artist's album is not the folder's":     {compilationFolder, 6, compilationLookup("Kafu Hits", "Zoru Wenadi", 6), "", confirmedAsks[:1]},
		"a name without an artist asks nothing":          {"Kafu Hits", 6, compilationLookup("Kafu Hits", "Ixu Band", 6), "", nil},
		"a discography is many releases":                 {"Ixu Band - Discography (2001-2015)", 6, compilationLookup("Kafu Hits", "Ixu Band", 6), "", nil},
		"various artists name no artist":                 {"Various - Kafu Hits (2015)", 6, compilationLookup("Kafu Hits", "Ixu Band", 6), "", nil},
	} {
		got, err := music.FolderRelease(t.Context(), tc.lookup, tc.folder, tc.files)
		if err != nil || got != tc.want || !slices.Equal(tc.lookup.asked, tc.asked) {
			t.Errorf("%s: FolderRelease = %q, %v, asked %v; want %q, asked %v", name, got, err, tc.lookup.asked, tc.want, tc.asked)
		}
	}

	pregaps := compilationLookup("Kafu Hits", "Ixu Band", 6)
	pregaps.releases["rg-comp"][0].Media[0].Tracks = append(pregaps.releases["rg-comp"][0].Media[0].Tracks,
		musicbrainz.Track{Optional: true, Title: "Hidden"}, musicbrainz.Track{Optional: true, Title: "Hidden Too"})
	if got, err := music.FolderRelease(t.Context(), pregaps, compilationFolder, 6); got != "rg-comp" || err != nil {
		t.Errorf("hidden pregaps: FolderRelease = %q, %v; want rg-comp, a pregap is never owed", got, err)
	}

	crowded := compilationLookup("Kafu Hits", "Ixu Band", 12)
	match := crowded.searches["Ixu Band/Kafu Hits"][0]
	for _, id := range []string{"rg-two", "rg-three", "rg-four"} {
		match.MBID = id
		crowded.searches["Ixu Band/Kafu Hits"] = append(crowded.searches["Ixu Band/Kafu Hits"], match)
	}
	wantAsked := []string{"search:Ixu Band/Kafu Hits", "releases:rg-comp", "releases:rg-two", "releases:rg-three"}
	if got, err := music.FolderRelease(t.Context(), crowded, compilationFolder, 6); got != "" || err != nil || !slices.Equal(crowded.asked, wantAsked) {
		t.Errorf("four namesakes: FolderRelease = %q, %v, asked %v; want nothing, asked %v", got, err, crowded.asked, wantAsked)
	}

	failing := compilationLookup("Kafu Hits", "Ixu Band", 6)
	failing.err = errors.New("down")
	if got, err := music.FolderRelease(t.Context(), failing, compilationFolder, 6); got != "" || err == nil {
		t.Errorf("source down: FolderRelease = %q, %v; want nothing and the error", got, err)
	}
}

// singlesTool is a folder of six files whose tags name two singles, the second by its release id only when secondID.
func singlesTool(root string, secondID bool) (fakeTagTool, []string) {
	probes := map[string]mediatool.Probe{}
	relPaths := make([]string, len(traumaTracks))
	for i, track := range traumaTracks {
		single, release := "Semidos", singleBRelease
		if i < 4 {
			single, release = "Kebilegev Bibihi", singleARelease
		}
		relPaths[i] = fmt.Sprintf("%02d.flac", i+1)
		tags := mediatool.Tags{
			"title": track.title, "artist": "Ixu Band", "albumartist": "Ixu Band", "album": single, "track": strconv.Itoa(i + 1),
		}
		if i < 4 || secondID {
			tags["musicbrainz_albumid"] = release
		}
		probes[root+"/"+relPaths[i]] = mediatool.Probe{Path: root + "/" + relPaths[i], Tags: tags, Measured: mediatool.Measured{Duration: time.Duration(track.seconds) * time.Second}}
	}
	return fakeTagTool{byPath: probes}, relPaths
}

// Downloads-ident 2026-12-04: a compilation of singles stays one unit when its folder names a release MusicBrainz
// holds with its track count; the same files under a release of another size stay split by their tags.
func TestImporter_InspectTags_AFolderNamingAKnownReleaseStaysWhole(t *testing.T) {
	root := "/dl/" + compilationFolder
	tool, relPaths := singlesTool(root, true)
	split := inspect.TagGroups{
		Groups: [][]int{{0, 1, 2, 3}, {4, 5}},
		Signals: []inspect.Signal{
			{Kind: inspect.SignalEmbeddedID, Detail: singleARelease}, {Kind: inspect.SignalEmbeddedID, Detail: singleBRelease},
		},
	}
	whole := inspect.TagGroups{
		Groups:  [][]int{{0, 1, 2, 3, 4, 5}},
		Signals: []inspect.Signal{{Kind: inspect.SignalNamedRelease, Detail: "rg-comp"}},
	}
	for name, tc := range map[string]struct {
		albums music.AlbumLookup
		want   inspect.TagGroups
	}{
		"the folder names a six-track release":     {compilationLookup("Kafu Hits", "Ixu Band", 6), whole},
		"the folder names a twelve-track release":  {compilationLookup("Kafu Hits", "Ixu Band", 12), split},
		"no album source leaves the tags to group": {nil, split},
	} {
		importer := music.NewImporter(music.ImporterConfig{Tool: tool, Albums: tc.albums})
		grouper, err := importer.InspectTags(t.Context(), root, relPaths)
		if err != nil {
			t.Fatalf("%s: InspectTags: %v", name, err)
		}
		if got, ok := grouper(relPaths); !ok || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: groups = %+v, %v; want %+v", name, got, ok, tc.want)
		}
		if got, ok := grouper(relPaths[3:]); !ok || !reflect.DeepEqual(got.Groups, [][]int{{0}, {1, 2}}) {
			t.Errorf("%s: another set of files = %+v, %v; want it grouped by its tags", name, got, ok)
		}
	}
	// Inside a larger import the files' own folder is the name read, not the inspected root's.
	nested := make([]string, len(relPaths))
	for i, relPath := range relPaths {
		nested[i] = compilationFolder + "/" + relPath
	}
	importer := music.NewImporter(music.ImporterConfig{Tool: tool, Albums: compilationLookup("Kafu Hits", "Ixu Band", 6)})
	grouper, err := importer.InspectTags(t.Context(), "/dl", nested)
	if got, ok := grouper(nested); err != nil || !ok || !reflect.DeepEqual(got, whole) {
		t.Errorf("nested: groups = %+v, %v, %v; want %+v", got, ok, err, whole)
	}
}

// A folder its tags keep whole, or one holding more than audio, costs no lookup and is grouped by its tags.
func TestImporter_InspectTags_OnlyAnAudioFolderItsTagsSplitIsLookedUp(t *testing.T) {
	root := "/dl/" + compilationFolder
	tool, relPaths := singlesTool(root, true)
	for i := range relPaths {
		probe := tool.byPath[root+"/"+relPaths[i]]
		probe.Tags = mediatool.Tags{"album": "Kafu Hits", "albumartist": "Ixu Band", "title": probe.Tags["title"]}
		tool.byPath[root+"/"+relPaths[i]] = probe
	}
	agreeing := compilationLookup("Kafu Hits", "Ixu Band", 6)
	grouper, err := music.NewImporter(music.ImporterConfig{Tool: tool, Albums: agreeing}).InspectTags(t.Context(), root, relPaths)
	want := inspect.TagGroups{Groups: [][]int{{0, 1, 2, 3, 4, 5}}, Signals: []inspect.Signal{{Kind: inspect.SignalTagAgreement, Detail: "ixu band / kafu hits"}}}
	if got, ok := grouper(relPaths); err != nil || !ok || !reflect.DeepEqual(got, want) || len(agreeing.asked) != 0 {
		t.Errorf("tags agree: groups = %+v, %v, %v, asked %v; want %+v and nothing asked", got, ok, err, agreeing.asked, want)
	}

	splitTool, splitPaths := singlesTool(root, true)
	withVideo := append(slices.Clone(splitPaths), "clip.mkv")
	video := compilationLookup("Kafu Hits", "Ixu Band", 7)
	grouper, err = music.NewImporter(music.ImporterConfig{Tool: splitTool, Albums: video}).InspectTags(t.Context(), root, withVideo)
	if got, ok := grouper(withVideo); err != nil || !ok || len(got.Groups) < 2 || len(video.asked) != 0 {
		t.Errorf("a video beside the audio: groups = %+v, %v, %v, asked %v; want the tags' split and nothing asked", got, ok, err, video.asked)
	}
}

// matchedCommitter records the identity each unit was committed as.
type matchedCommitter struct{ committed []model.ExternalID }

func (m *matchedCommitter) CommitMatchedUnit(
	_ context.Context, _ string, _ inspect.Unit, best model.Identification, _ music.Resolved, _ int64, _ *music.AlbumPlacement, _ []string,
) (music.Placed, error) {
	m.committed = append(m.committed, *best.ExternalID)
	return music.Placed{WorkID: 7}, nil
}

// The whole folder is matched against the release its name named, never committed as the single its files' one id names.
func TestImporter_ImportBatch_AFolderKeptWholeIsMatchedAsTheReleaseItNames(t *testing.T) {
	tool, relPaths := singlesTool("/in/Rel", false)
	lookup := compilationLookup("Kafu Hits", "Ixu Band", 6)
	lookup.groupOf = map[string]string{singleARelease: "rg-single-a", singleBRelease: "rg-single-b"}
	unit := inspect.Unit{Directory: "Rel", Evidence: inspect.Evidence{Signals: []inspect.Signal{{Kind: inspect.SignalNamedRelease, Detail: "rg-comp"}}}}
	for _, relPath := range relPaths {
		unit.Media = append(unit.Media, inspect.File{RelPath: "Rel/" + relPath, Class: inspect.ClassMedia})
	}
	committer := &matchedCommitter{}
	importer := music.NewImporter(music.ImporterConfig{Tool: tool, Albums: lookup, Committer: committer})

	result, err := importer.ImportBatch(t.Context(), batch.Request{
		SourcePath: "/in", CategoryID: 3, Units: []inspect.Unit{unit}, UnitIDs: []int64{9}, Threshold: 0.9,
	})
	if err != nil {
		t.Fatalf("ImportBatch: %v", err)
	}
	want := []model.ExternalID{{Provider: music.ProviderReleaseGroup, ExternalID: "rg-comp", Confidence: result.Decisions[0].Confidence}}
	if result.Decisions[0].Decision != library.UnitCommit || !reflect.DeepEqual(committer.committed, want) {
		t.Errorf("decision %+v, committed %+v; want the unit committed as rg-comp", result.Decisions[0], committer.committed)
	}
}
