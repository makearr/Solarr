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
	"github.com/makearr/Solarr/internal/identify/spokenword"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/metadata/acoustid"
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
	_ context.Context, _ string, _ inspect.Unit, best model.Identification, _ music.Resolved, _ int64, _ *music.AlbumPlacement, _ []string, _, _ string,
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

// refusingCommitter refuses every unit by the import rules, as a download no better than the held album is.
type refusingCommitter struct{}

func (refusingCommitter) CommitMatchedUnit(
	context.Context, string, inspect.Unit, model.Identification, music.Resolved, int64, *music.AlbumPlacement, []string, string, string) (music.Placed, error) {
	return music.Placed{}, &batch.RejectedError{MediaType: "music", Rejections: []model.Rejection{{Rule: "not_an_upgrade"}}}
}

// A unit the import rules refuse is held for a person with the rule as its reason, not failed and not placed.
func TestImporter_ImportBatch_AUnitTheRulesRefuseIsHeldWithTheRule(t *testing.T) {
	tool, relPaths := singlesTool("/in/Rel", false)
	lookup := compilationLookup("Kafu Hits", "Ixu Band", 6)
	lookup.groupOf = map[string]string{singleARelease: "rg-single-a", singleBRelease: "rg-single-b"}
	unit := inspect.Unit{Directory: "Rel", Evidence: inspect.Evidence{Signals: []inspect.Signal{{Kind: inspect.SignalNamedRelease, Detail: "rg-comp"}}}}
	for _, relPath := range relPaths {
		unit.Media = append(unit.Media, inspect.File{RelPath: "Rel/" + relPath, Class: inspect.ClassMedia})
	}
	importer := music.NewImporter(music.ImporterConfig{Tool: tool, Albums: lookup, Committer: refusingCommitter{}})

	result, err := importer.ImportBatch(t.Context(), batch.Request{
		SourcePath: "/in", CategoryID: 3, Units: []inspect.Unit{unit}, UnitIDs: []int64{9}, Threshold: 0.9,
	})
	if err != nil {
		t.Fatalf("ImportBatch: %v", err)
	}
	got := result.Decisions[0]
	want := library.UnitDecision{UnitID: 9, Decision: library.UnitQueue, Reason: "music: refused by the import rules: not_an_upgrade", Confidence: got.Confidence,
		CandidatesJSON: got.CandidatesJSON, WorkID: got.WorkID, EditionID: got.EditionID}
	if !reflect.DeepEqual(got, want) || result.Placements[0] != nil {
		t.Errorf("decision %+v, placement %+v; want %+v and nothing placed", got, result.Placements[0], want)
	}
}

// An identified release group that reads as spoken word is held, never committed to a music library.
func TestImporter_ImportBatch_ASpokenWordReleaseIsHeldNotCommitted(t *testing.T) {
	tool, relPaths := singlesTool("/in/Rel", false)
	lookup := compilationLookup("Kafu Hits", "Ixu Band", 6)
	lookup.groupOf = map[string]string{singleARelease: "rg-single-a", singleBRelease: "rg-single-b"}
	unit := inspect.Unit{Directory: "Rel", Evidence: inspect.Evidence{Signals: []inspect.Signal{{Kind: inspect.SignalNamedRelease, Detail: "rg-comp"}}}}
	for _, relPath := range relPaths {
		unit.Media = append(unit.Media, inspect.File{RelPath: "Rel/" + relPath, Class: inspect.ClassMedia})
	}
	committer := &matchedCommitter{}
	spoken := fakeSpoken{albums: map[string]spokenword.Signals{"rg-comp": {Title: "Folge 4: Das Rätsel"}}}
	importer := music.NewImporter(music.ImporterConfig{Tool: tool, Albums: lookup, Committer: committer, Spoken: spoken})

	result, err := importer.ImportBatch(t.Context(), batch.Request{
		SourcePath: "/in", CategoryID: 3, Units: []inspect.Unit{unit}, UnitIDs: []int64{9}, Threshold: 0.9,
	})
	if err != nil {
		t.Fatalf("ImportBatch: %v", err)
	}
	if got := result.Decisions[0]; got.Decision != library.UnitQueue || got.Reason != music.ReasonSpokenWord || len(committer.committed) != 0 {
		t.Errorf("decision %+v, committed %+v; want the unit held as spoken word", got, committer.committed)
	}
}

// acoustIDTie is a unit the fingerprints name two release groups for equally, and a third less surely.
func acoustIDTie(first, second string) model.ChainResult {
	candidate := func(group string, confidence float64) model.Identification {
		return model.Identification{
			Strategy: "acoustid", Precedence: model.PrecedenceSearched, Confidence: confidence,
			ExternalID: &model.ExternalID{Provider: music.ProviderReleaseGroup, ExternalID: group, Confidence: confidence},
		}
	}
	return model.ChainResult{Candidates: []model.Identification{candidate(first, 0.96), candidate(second, 0.96), candidate("rg-low", 0.93)}}
}

// chosen is result with candidate pick first, settled on by the folder's name.
func chosen(result model.ChainResult, pick int) model.ChainResult {
	best := result.Candidates[pick]
	best.Confidence = 0.9
	best.ExternalID = &model.ExternalID{Provider: best.ExternalID.Provider, ExternalID: best.ExternalID.ExternalID, Confidence: 0.9}
	best.Evidence = []model.MatchEvidence{{Kind: music.EvidenceTieBreak, Detail: "folder_name"}}
	candidates := append([]model.Identification{best}, slices.Delete(slices.Clone(result.Candidates), pick, pick+1)...)
	return model.ChainResult{Best: &candidates[0], Candidates: candidates}
}

// namesakeLookup knows two release groups named "Kafu Hits" by Ixu Band, the original of 2015 and a reissue of 2021.
func namesakeLookup() *fakeAlbumLookup {
	lookup := compilationLookup("Kafu Hits", "Ixu Band", 6)
	reissue := lookup.searches["Ixu Band/Kafu Hits"][0]
	reissue.MBID, reissue.FirstReleaseDate = "rg-reissue", "2021"
	lookup.searches["Ixu Band/Kafu Hits"][0].FirstReleaseDate = "2015-03-02"
	lookup.searches["Ixu Band/Kafu Hits"] = append(lookup.searches["Ixu Band/Kafu Hits"], reissue)
	lookup.releases["rg-reissue"] = lookup.releases["rg-comp"]
	return lookup
}

// Downloads-ident 2026-12-04 (b): files whose tracklist fits nothing and whose fingerprints name an album and the
// compilation holding the same recordings equally are that album when the folder names it; never a guess otherwise.
func TestBreakTieByFolder(t *testing.T) {
	tie := acoustIDTie("rg-rival", "rg-comp")
	settled := chosen(tie, 1)
	withBest := acoustIDTie("rg-rival", "rg-comp")
	withBest.Best = &withBest.Candidates[0]
	untied := acoustIDTie("rg-rival", "rg-comp")
	untied.Candidates[0].Confidence = 0.97
	recording := acoustIDTie("rg-rival", "rg-comp")
	recording.Candidates[2].Confidence = 0.96
	recording.Candidates[2].ExternalID = &model.ExternalID{Provider: music.ProviderRecording, ExternalID: "rec", Confidence: 0.96}
	namesakes := acoustIDTie("rg-reissue", "rg-comp")
	asked := []string{"search:Ixu Band/Kafu Hits", "releases:rg-comp"}
	for name, tc := range map[string]struct {
		lookup    *fakeAlbumLookup
		result    model.ChainResult
		folder    string
		files     int
		threshold float64
		want      model.ChainResult
		asked     []string
	}{
		"the folder names one of the tied":            {compilationLookup("Kafu Hits", "Ixu Band", 6), tie, compilationFolder, 6, 0.9, settled, asked},
		"a scene name names it too":                   {compilationLookup("Kafu Hits", "Ixu Band", 6), tie, "Ixu Band-Kafu Hits-PROMO-CDS-FLAC-2015-GRP", 6, 0.9, settled, asked},
		"a pressing year beside the original":         {compilationLookup("Kafu Hits", "Ixu Band", 6), tie, "Ixu Band - Kafu Hits - 2015  (2017) flac 16-44", 6, 0.9, settled, asked},
		"the folder names a group outside the tie":    {compilationLookup("Kafu Hits", "Ixu Band", 6), acoustIDTie("rg-rival", "rg-other"), compilationFolder, 6, 0.9, acoustIDTie("rg-rival", "rg-other"), asked},
		"no release of the folder's size":             {compilationLookup("Kafu Hits", "Ixu Band", 6), tie, compilationFolder, 12, 0.9, tie, asked},
		"a folder naming no album":                    {compilationLookup("Kafu Hits", "Ixu Band", 6), tie, "Rel", 6, 0.9, tie, nil},
		"a best is kept":                              {compilationLookup("Kafu Hits", "Ixu Band", 6), withBest, compilationFolder, 6, 0.9, withBest, nil},
		"one group leading is no tie":                 {compilationLookup("Kafu Hits", "Ixu Band", 6), untied, compilationFolder, 6, 0.9, untied, nil},
		"a tie with a recording is not an album's":    {compilationLookup("Kafu Hits", "Ixu Band", 6), recording, compilationFolder, 6, 0.9, recording, nil},
		"a threshold above the tie break's":           {compilationLookup("Kafu Hits", "Ixu Band", 6), tie, compilationFolder, 6, 0.95, tie, nil},
		"the year tells an original from its reissue": {namesakeLookup(), namesakes, compilationFolder, 6, 0.9, chosen(namesakes, 1), append(slices.Clone(asked), "releases:rg-reissue")},
		"namesakes without a year stay tied":          {namesakeLookup(), namesakes, "Ixu Band - Kafu Hits", 6, 0.9, namesakes, append(slices.Clone(asked), "releases:rg-reissue")},
		"namesakes of neither year stay tied":         {namesakeLookup(), namesakes, "Ixu Band - Kafu Hits (2019)", 6, 0.9, namesakes, append(slices.Clone(asked), "releases:rg-reissue")},
	} {
		got, err := music.BreakTieByFolder(t.Context(), tc.lookup, tc.result, tc.folder, tc.files, tc.threshold)
		if err != nil || !reflect.DeepEqual(got, tc.want) || !slices.Equal(tc.lookup.asked, tc.asked) {
			t.Errorf("%s: BreakTieByFolder = %+v, %v, asked %v; want %+v, asked %v", name, got, err, tc.lookup.asked, tc.want, tc.asked)
		}
	}

	failing := compilationLookup("Kafu Hits", "Ixu Band", 6)
	failing.err = errors.New("down")
	if got, err := music.BreakTieByFolder(t.Context(), failing, tie, compilationFolder, 6, 0.9); err == nil || !reflect.DeepEqual(got, tie) {
		t.Errorf("source down: BreakTieByFolder = %+v, %v; want the tie unchanged and the error", got, err)
	}
}

// tieTool reads a folder's tags as given and fingerprints every file as its own path.
type tieTool struct{ fakeTagTool }

func (tieTool) Fingerprint(_ context.Context, paths []string) ([]mediatool.Fingerprint, error) {
	return printsByPath{}.Fingerprint(context.Background(), paths)
}

// sameRecordingsOn answers every fingerprint with recordings on each of groups, nothing named.
type sameRecordingsOn struct{ groups []string }

func (sameRecordingsOn) Enabled() bool { return true }

func (s sameRecordingsOn) Lookup(context.Context, string, time.Duration) ([]acoustid.Match, error) {
	return []acoustid.Match{{Score: 0.96, ReleaseGroupMBIDs: s.groups}}, nil
}

// Downloads-ident 2026-12-04 (b), end to end: a vinyl rip whose album tag is a stray quote and whose lengths fit no
// tracklist commits as the album its folder names, where before the fingerprints' tie held it at confidence 0.
func TestImporter_ImportBatch_TheFolderNameSettlesAFingerprintTie(t *testing.T) {
	for folder, want := range map[string]string{compilationFolder: library.UnitCommit, "Rel": library.UnitQueue} {
		probes := map[string]mediatool.Probe{}
		unit := inspect.Unit{Directory: folder}
		for i, track := range traumaTracks {
			relPath := fmt.Sprintf("%s/%02d.flac", folder, i+1)
			unit.Media = append(unit.Media, inspect.File{RelPath: relPath, Class: inspect.ClassMedia})
			probes["/in/"+relPath] = mediatool.Probe{
				Path: "/in/" + relPath, Tags: mediatool.Tags{"title": track.title, "artist": "Ixu Band", "album": `"`, "track": strconv.Itoa(i + 1)},
				Measured: mediatool.Measured{Duration: 400 * time.Second},
			}
		}
		committer := &matchedCommitter{}
		importer := music.NewImporter(music.ImporterConfig{
			Tool: tieTool{fakeTagTool{byPath: probes}}, Albums: compilationLookup("Kafu Hits", "Ixu Band", 6),
			AcoustID: sameRecordingsOn{groups: []string{"rg-rival", "rg-comp"}}, Committer: committer,
		})
		result, err := importer.ImportBatch(t.Context(), batch.Request{
			SourcePath: "/in", CategoryID: 3, Units: []inspect.Unit{unit}, UnitIDs: []int64{9}, Threshold: 0.9,
		})
		if err != nil {
			t.Fatalf("%s: ImportBatch: %v", folder, err)
		}
		var wantCommitted []model.ExternalID
		if want == library.UnitCommit {
			wantCommitted = []model.ExternalID{{Provider: music.ProviderReleaseGroup, ExternalID: "rg-comp", Confidence: 0.9}}
		}
		if result.Decisions[0].Decision != want || !reflect.DeepEqual(committer.committed, wantCommitted) {
			t.Errorf("%s: decision %+v, committed %+v; want %s, committed %+v", folder, result.Decisions[0], committer.committed, want, wantCommitted)
		}
	}
}

// Files that run chapter-long are read aloud, not sung: the unit is held below the threshold so an audiobook library is asked.
func TestImporter_ImportBatch_ChapterLongFilesAreHeldAsSpokenWordWhateverTheAlbumLooksLike(t *testing.T) {
	tool, relPaths := singlesTool("/in/Rel", false)
	for path, probe := range tool.byPath {
		probe.Measured.Duration = 61 * time.Minute
		tool.byPath[path] = probe
	}
	lookup := compilationLookup("Kafu Hits", "Ixu Band", 6)
	lookup.groupOf = map[string]string{singleARelease: "rg-single-a", singleBRelease: "rg-single-b"}
	unit := inspect.Unit{Directory: "Rel", Evidence: inspect.Evidence{Signals: []inspect.Signal{{Kind: inspect.SignalNamedRelease, Detail: "rg-comp"}}}}
	for _, relPath := range relPaths {
		unit.Media = append(unit.Media, inspect.File{RelPath: "Rel/" + relPath, Class: inspect.ClassMedia})
	}
	committer := &matchedCommitter{}
	importer := music.NewImporter(music.ImporterConfig{Tool: tool, Albums: lookup, Committer: committer})

	result, err := importer.ImportBatch(t.Context(), batch.Request{
		SourcePath: "/in", CategoryID: 3, Units: []inspect.Unit{unit}, UnitIDs: []int64{9}, Threshold: 0.9, Preview: true,
	})
	if err != nil {
		t.Fatalf("ImportBatch: %v", err)
	}
	if got := result.Decisions[0]; got.Decision != library.UnitQueue || got.Reason != music.ReasonSpokenWord || got.Confidence >= 0.9 || len(committer.committed) != 0 {
		t.Errorf("decision %+v, committed %+v; want the unit held below the threshold as spoken word", got, committer.committed)
	}
}

// erringCommitter fails every unit with err.
type erringCommitter struct{ err error }

func (e erringCommitter) CommitMatchedUnit(
	context.Context, string, inspect.Unit, model.Identification, music.Resolved, int64, *music.AlbumPlacement, []string, string, string) (music.Placed, error) {
	return music.Placed{}, e.err
}

// A music unit goes through the one import pipeline: what its placing answers, and the names stage's veto, are
// decided as for every other media type.
func TestImporter_ImportBatch_AMusicUnitIsDecidedByTheSharedPipeline(t *testing.T) {
	noRoot := fmt.Errorf("%w: every root is full", music.ErrNoPlacement)
	blocked := fmt.Errorf("%w: invented reason matched 01.flac", music.ErrBlockedContent)
	rgComp := &model.ExternalID{Provider: music.ProviderReleaseGroup, ExternalID: "rg-comp", Confidence: 1}
	for name, test := range map[string]struct {
		err      error
		names    []batch.UnitMatch
		preview  bool
		decision string
		reason   string
	}{
		"no root waits decided":       {err: noRoot, decision: library.UnitCommit, reason: noRoot.Error()},
		"blocked content is skipped":  {err: blocked, decision: library.UnitSkip, reason: blocked.Error()},
		"a failure fails the unit":    {err: errors.New("disk on fire"), decision: library.UnitFailed, reason: "disk on fire"},
		"names that disagree hold it": {names: []batch.UnitMatch{{External: &model.ExternalID{Provider: music.ProviderReleaseGroup, ExternalID: "rg-other"}, Confidence: 1}}, decision: library.UnitQueue, reason: batch.ReasonNameDisagrees},
		"names that agree place it":   {names: []batch.UnitMatch{{External: rgComp, Confidence: 1}}, decision: library.UnitCommit},
		"a preview holds it":          {preview: true, decision: library.UnitQueue, reason: batch.ReasonPreview},
	} {
		t.Run(name, func(t *testing.T) {
			tool, relPaths := singlesTool("/in/Rel", false)
			lookup := compilationLookup("Kafu Hits", "Ixu Band", 6)
			lookup.groupOf = map[string]string{singleARelease: "rg-single-a", singleBRelease: "rg-single-b"}
			unit := inspect.Unit{Directory: "Rel", Evidence: inspect.Evidence{Signals: []inspect.Signal{{Kind: inspect.SignalNamedRelease, Detail: "rg-comp"}}}}
			for _, relPath := range relPaths {
				unit.Media = append(unit.Media, inspect.File{RelPath: "Rel/" + relPath, Class: inspect.ClassMedia})
			}
			var committer music.UnitCommitter = &matchedCommitter{}
			if test.err != nil {
				committer = erringCommitter{err: test.err}
			}
			importer := music.NewImporter(music.ImporterConfig{Tool: tool, Albums: lookup, Committer: committer})

			result, err := importer.ImportBatch(t.Context(), batch.Request{
				SourcePath: "/in", CategoryID: 3, Units: []inspect.Unit{unit}, UnitIDs: []int64{9}, Threshold: 0.9,
				Names: test.names, Preview: test.preview,
			})
			if err != nil {
				t.Fatalf("ImportBatch: %v", err)
			}
			got := result.Decisions[0]
			if got.Decision != test.decision || got.Reason != test.reason {
				t.Errorf("decision %q %q, want %q %q", got.Decision, got.Reason, test.decision, test.reason)
			}
			if placed := result.Placements[0] != nil; placed != (test.err == nil && test.decision == library.UnitCommit) {
				t.Errorf("placement %+v for decision %q", result.Placements[0], got.Decision)
			}
		})
	}
}

// A download whose every track only loses to the held one is turned away; the same folder imported by hand is held.
func TestImporter_ImportBatch_AWorseDownloadIsTurnedAway(t *testing.T) {
	acquisitionID := int64(1)
	for name, test := range map[string]struct {
		acquisition      *int64
		decision, reason string
	}{
		"downloaded": {&acquisitionID, library.UnitSkip, library.UnitReasonWorse},
		"by hand":    {nil, library.UnitQueue, "music: refused by the import rules: not_an_upgrade, not_an_upgrade"},
	} {
		t.Run(name, func(t *testing.T) {
			tool, relPaths := singlesTool("/in/Rel", false)
			lookup := compilationLookup("Kafu Hits", "Ixu Band", 6)
			lookup.groupOf = map[string]string{singleARelease: "rg-single-a", singleBRelease: "rg-single-b"}
			unit := inspect.Unit{Directory: "Rel", Evidence: inspect.Evidence{Signals: []inspect.Signal{{Kind: inspect.SignalNamedRelease, Detail: "rg-comp"}}}}
			for _, relPath := range relPaths {
				unit.Media = append(unit.Media, inspect.File{RelPath: "Rel/" + relPath, Class: inspect.ClassMedia})
			}
			importer := music.NewImporter(music.ImporterConfig{Tool: tool, Albums: lookup, Committer: refusalOfHeld{env: newUpgradeEnv(t, 128), t: t}})

			result, err := importer.ImportBatch(t.Context(), batch.Request{
				SourcePath: "/in", CategoryID: 3, Units: []inspect.Unit{unit}, UnitIDs: []int64{9}, Threshold: 0.9, AcquisitionID: test.acquisition,
			})
			if err != nil {
				t.Fatalf("ImportBatch: %v", err)
			}
			if got := result.Decisions[0]; got.Decision != test.decision || got.Reason != test.reason || result.Placements[0] != nil {
				t.Errorf("decision %+v, placement %+v; want %s %q", got, result.Placements[0], test.decision, test.reason)
			}
		})
	}
}
