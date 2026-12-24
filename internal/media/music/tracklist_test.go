package music_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

func part(mediaRef, title, recordingMBID string) music.Part {
	return music.Part{MediaRef: mediaRef, Title: title, RecordingMBID: recordingMBID}
}

func TestAlign_RecordingMBIDMatchesEvenWithWrongPositionAndTitle(t *testing.T) {
	parts := []music.Part{
		part("disc1:track1", "Track One", "11111111-1111-1111-1111-111111111111"),
	}
	candidates := []music.TrackFile{
		{MediaObjectID: 9, Disc: 1, Track: 9, Title: "Completely Different",
			RecordingMBID: "11111111-1111-1111-1111-111111111111"},
	}

	result := music.Align(parts, candidates)

	if result.Parts[0].File == nil || result.Parts[0].File.MediaObjectID != 9 {
		t.Fatalf("recording MBID match did not align, got %+v", result.Parts[0])
	}
	if result.Parts[0].Confidence != 1.0 || result.Parts[0].Basis != "recording-mbid" {
		t.Errorf("want confidence 1.0/recording-mbid, got %.2f/%s",
			result.Parts[0].Confidence, result.Parts[0].Basis)
	}
}

func TestAlign_PositionMatchesWhenNoRecordingMBID(t *testing.T) {
	parts := []music.Part{part("disc1:track2", "Second Song", "")}
	candidates := []music.TrackFile{{MediaObjectID: 5, Disc: 1, Track: 2, Title: "Second Song"}}

	result := music.Align(parts, candidates)

	if result.Parts[0].File == nil || result.Parts[0].File.MediaObjectID != 5 {
		t.Fatalf("position match did not align, got %+v", result.Parts[0])
	}
	if result.Parts[0].Basis != "position" {
		t.Errorf("want basis position, got %s", result.Parts[0].Basis)
	}
}

func TestAlign_BonusTrackShiftsNumberingButTitleStillMatches(t *testing.T) {
	// The official tracklist is two songs. The download has a bonus track
	// inserted first, shifting the real second track to physical position 3.
	parts := []music.Part{
		part("disc1:track1", "Opener", ""),
		part("disc1:track2", "Closer", ""),
	}
	candidates := []music.TrackFile{
		{MediaObjectID: 1, Disc: 1, Track: 1, Title: "Opener"},
		{MediaObjectID: 2, Disc: 1, Track: 2, Title: "Bonus Remix"},
		{MediaObjectID: 3, Disc: 1, Track: 3, Title: "Closer"},
	}

	result := music.Align(parts, candidates)

	if result.Parts[0].File == nil || result.Parts[0].File.MediaObjectID != 1 {
		t.Fatalf("opener: want media object 1, got %+v", result.Parts[0])
	}
	if result.Parts[1].File == nil || result.Parts[1].File.MediaObjectID != 3 {
		t.Fatalf("closer: want the title-matched file 3 despite the position mismatch, got %+v",
			result.Parts[1])
	}
	if result.Parts[1].Basis != "title" {
		t.Errorf("want basis title, got %s", result.Parts[1].Basis)
	}
	if len(result.Extra) != 1 || result.Extra[0].MediaObjectID != 2 {
		t.Fatalf("want the bonus track left over as Extra, got %+v", result.Extra)
	}
}

func TestAlign_UnrelatedTitleBelowThresholdStaysUnmatched(t *testing.T) {
	parts := []music.Part{part("disc1:track1", "Symphony No. 5", "")}
	candidates := []music.TrackFile{{MediaObjectID: 1, Title: "Totally Unrelated Track"}}

	result := music.Align(parts, candidates)

	if result.Parts[0].File != nil {
		t.Fatalf("want no match below threshold, got %+v", result.Parts[0])
	}
	if len(result.Extra) != 1 {
		t.Fatalf("unmatched candidate should surface as Extra, got %d", len(result.Extra))
	}
}

func TestAlign_MissingPartsStayUnmatchedWithoutConsumingCandidates(t *testing.T) {
	parts := []music.Part{
		part("disc1:track1", "Have It", ""),
		part("disc1:track2", "Missing It", ""),
	}
	candidates := []music.TrackFile{{MediaObjectID: 1, Disc: 1, Track: 1, Title: "Have It"}}

	result := music.Align(parts, candidates)

	if result.Parts[0].File == nil {
		t.Fatal("track 1 should have matched")
	}
	if result.Parts[1].File != nil {
		t.Fatalf("track 2 has no candidate and must stay unmatched, got %+v", result.Parts[1])
	}
	if len(result.Extra) != 0 {
		t.Fatalf("no candidate should be left over, got %+v", result.Extra)
	}
}

func TestAlign_TwoDiscsDoNotCrossMatchByTrackNumberAlone(t *testing.T) {
	parts := []music.Part{
		part("disc1:track1", "Disc One Track One", ""),
		part("disc2:track1", "Disc Two Track One", ""),
	}
	candidates := []music.TrackFile{
		{MediaObjectID: 1, Disc: 2, Track: 1, Title: "Disc Two Track One"},
		{MediaObjectID: 2, Disc: 1, Track: 1, Title: "Disc One Track One"},
	}

	result := music.Align(parts, candidates)

	if result.Parts[0].File == nil || result.Parts[0].File.MediaObjectID != 2 {
		t.Fatalf("disc1:track1 should match media object 2, got %+v", result.Parts[0])
	}
	if result.Parts[1].File == nil || result.Parts[1].File.MediaObjectID != 1 {
		t.Fatalf("disc2:track1 should match media object 1, got %+v", result.Parts[1])
	}
}

func TestReadTrackFile_ParsesSlashedTrackAndDiscTags(t *testing.T) {
	tags := mediatool.Tags{
		"TRACKNUMBER":         "5/12",
		"DISCNUMBER":          "2/2",
		"TITLE":               "A Song",
		"MUSICBRAINZ_TRACKID": "11111111-1111-1111-1111-111111111111",
	}

	file := music.ReadTrackFile(42, "", tags)

	if file.MediaObjectID != 42 || file.Disc != 2 || file.Track != 5 || file.Title != "A Song" {
		t.Fatalf("unexpected parse: %+v", file)
	}
	if file.RecordingMBID != "11111111-1111-1111-1111-111111111111" {
		t.Errorf("want recording mbid parsed, got %q", file.RecordingMBID)
	}
}

// boundIDs is the MediaObjectID bound to each part, 0 for a part left without a file.
func boundIDs(alignment music.Alignment) []int64 {
	ids := make([]int64, len(alignment.Parts))
	for i, aligned := range alignment.Parts {
		if aligned.File != nil {
			ids[i] = aligned.File.MediaObjectID
		}
	}
	return ids
}

func twoDiscParts() []music.Part {
	return []music.Part{
		part("disc1:track1", "Alpha Song", ""), part("disc1:track2", "Beta Song", ""),
		part("disc2:track1", "Gamma Song", ""), part("disc2:track2", "Delta Song", ""),
	}
}

func equalIDs(got, want []int64) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestAlign_DiscsInFoldersWithoutADiscTagBindByFolder(t *testing.T) {
	tags := mediatool.Tags{}
	files := []music.TrackFile{
		music.ReadTrackFile(1, "Set/CD1/01.flac", tags), music.ReadTrackFile(2, "Set/CD1/02.flac", tags),
		music.ReadTrackFile(3, "Set/CD2/01.flac", tags), music.ReadTrackFile(4, "Set/CD2/02.flac", tags),
	}
	if got := boundIDs(music.Align(twoDiscParts(), files)); !equalIDs(got, []int64{1, 2, 3, 4}) {
		t.Errorf("bound = %v, want [1 2 3 4]", got)
	}
}

func TestAlign_AnUntitledFileOfAnUnknownDiscDoesNotTakeDiscOnesSlot(t *testing.T) {
	parts := twoDiscParts()
	files := []music.TrackFile{{MediaObjectID: 7, Track: 1}}
	if got := boundIDs(music.Align(parts, files)); got[0] != 0 {
		t.Errorf("bound = %v, want the unknown-disc file kept off disc1:track1", got)
	}
}

func TestAlign_ContinuousNumberingAcrossDiscsBindsInSequence(t *testing.T) {
	files := []music.TrackFile{
		{MediaObjectID: 1, Track: 1, Title: "Alpha Song"}, {MediaObjectID: 2, Track: 2, Title: "Beta Song"},
		{MediaObjectID: 3, Track: 3, Title: "Gamma Song"}, {MediaObjectID: 4, Track: 4, Title: "Delta Song"},
	}
	result := music.Align(twoDiscParts(), files)
	if got := boundIDs(result); !equalIDs(got, []int64{1, 2, 3, 4}) {
		t.Fatalf("bound = %v, want [1 2 3 4]", got)
	}
	if result.Parts[3].Basis != "sequence" || result.Parts[3].Confidence != 0.8 {
		t.Errorf("last part = %s/%.2f, want sequence/0.80", result.Parts[3].Basis, result.Parts[3].Confidence)
	}
}

func TestAlign_VinylPositionsBindBySideInOrder(t *testing.T) {
	parts := []music.Part{
		part("disc1:track1", "Alpha Song", ""), part("disc1:track2", "Beta Song", ""),
		part("disc1:track3", "Gamma Song", ""), part("disc1:track4", "Delta Song", ""),
	}
	files := []music.TrackFile{
		music.ReadTrackFile(1, "A1.flac", mediatool.Tags{"title": "Alpha Song"}), music.ReadTrackFile(2, "A2.flac", mediatool.Tags{"title": "Beta Song"}),
		music.ReadTrackFile(3, "B1.flac", mediatool.Tags{"title": "Gamma Song"}), music.ReadTrackFile(4, "B2.flac", mediatool.Tags{"title": "Delta Song"}),
	}
	if got := boundIDs(music.Align(parts, files)); !equalIDs(got, []int64{1, 2, 3, 4}) {
		t.Errorf("bound = %v, want [1 2 3 4]", got)
	}
}

func TestReadTrackFile_ReadsWhatTheTagsLeaveFromThePath(t *testing.T) {
	for relPath, want := range map[string]music.TrackFile{
		"03 - Some Title.flac": {Track: 3, TrackFrom: "name", Title: "Some Title"},
		"2-03 Some Title.flac": {Disc: 2, DiscFrom: "name", Track: 3, TrackFrom: "name", Title: "Some Title"},
		"203 Some Title.flac":  {Track: 203, TrackFrom: "name", Title: "Some Title"},
		"B2 Some Title.flac":   {Side: 2, SideTrack: 2, TrackFrom: "name", Title: "Some Title"},
		"CD2 - Live/07.flac":   {Disc: 2, DiscFrom: "folder", Track: 7, TrackFrom: "name"},
	} {
		got := music.ReadTrackFile(0, relPath, mediatool.Tags{})
		got.RelPath = ""
		if got != want {
			t.Errorf("%s: %+v, want %+v", relPath, got, want)
		}
	}
}

func TestAlign_ATrackNumberedByNameOnAMultiDiscAlbumReadsHundredsAsDisc(t *testing.T) {
	files := []music.TrackFile{
		music.ReadTrackFile(1, "101 Alpha Song.flac", nil), music.ReadTrackFile(2, "102 Beta Song.flac", nil),
		music.ReadTrackFile(3, "201 Gamma Song.flac", nil), music.ReadTrackFile(4, "202 Delta Song.flac", nil),
	}
	if got := boundIDs(music.Align(twoDiscParts(), files)); !equalIDs(got, []int64{1, 2, 3, 4}) {
		t.Errorf("bound = %v, want [1 2 3 4]", got)
	}
}

func TestAlign_ACloserTitleKeepsItsFileOverAnEarlierTrack(t *testing.T) {
	parts := []music.Part{part("disc1:track4", "Some Song", ""), part("disc1:track9", "Some Song (Live)", "")}
	files := []music.TrackFile{{MediaObjectID: 1, Title: "Some Song (Live)"}}
	if got := boundIDs(music.Align(parts, files)); !equalIDs(got, []int64{0, 1}) {
		t.Errorf("bound = %v, want the live file on the live track", got)
	}
}

// basisOf is the basis each part was bound on, "" for a part left without a file.
func basisOf(alignment music.Alignment) []string {
	bases := make([]string, len(alignment.Parts))
	for i, aligned := range alignment.Parts {
		if aligned.File != nil {
			bases[i] = aligned.Basis
		}
	}
	return bases
}

func TestAlign_EachPassBindsOnItsOwnBasis(t *testing.T) {
	twoDiscFiles := func(tagged bool) []music.TrackFile {
		files := []music.TrackFile{
			music.ReadTrackFile(1, "101 Alpha Song.flac", nil), music.ReadTrackFile(2, "102 Beta Song.flac", nil),
			music.ReadTrackFile(3, "201 Gamma Song.flac", nil), music.ReadTrackFile(4, "202 Delta Song.flac", nil),
		}
		if tagged {
			for i := range files {
				files[i].TrackFrom = "tag"
			}
		}
		return files
	}
	vinyl := []music.Part{part("disc1:track1", "", ""), part("disc1:track2", "", ""), part("disc1:track3", "", ""), part("disc1:track4", "", "")}
	for name, test := range map[string]struct {
		parts []music.Part
		files []music.TrackFile
		want  []string
	}{
		"a single disc album needs no disc tag": {
			[]music.Part{part("disc1:track2", "Second Song", "")}, []music.TrackFile{{MediaObjectID: 1, Track: 2}}, []string{"position"},
		},
		"a hundreds number read from a name is disc and track": {
			twoDiscParts(), twoDiscFiles(false), []string{"position", "position", "position", "position"},
		},
		"a hundreds number from a tag is a track": {
			twoDiscParts(), twoDiscFiles(true), []string{"title", "title", "title", "title"},
		},
		"vinyl sides follow each other whatever order the files come in": {
			vinyl, []music.TrackFile{
				{MediaObjectID: 1, Side: 1, SideTrack: 2, Title: "Beta Song"}, {MediaObjectID: 2, Side: 1, SideTrack: 1, Title: "Alpha Song"},
				{MediaObjectID: 3, Side: 2, SideTrack: 1, Title: "Gamma Song"}, {MediaObjectID: 4, Side: 2, SideTrack: 2, Title: "Delta Song"},
			}, []string{"sequence", "sequence", "sequence", "sequence"},
		},
		"a file with a disc of its own never binds by sequence": {
			twoDiscParts(), []music.TrackFile{{MediaObjectID: 1, Disc: 3, Track: 1, Title: "Alpha Song"}}, []string{"title", "", "", ""},
		},
		"a track beyond the tracklist binds nothing by sequence": {
			twoDiscParts(), []music.TrackFile{{MediaObjectID: 1, Track: 9, Title: "Unrelated Words"}}, []string{"", "", "", ""},
		},
	} {
		if got := basisOf(music.Align(test.parts, test.files)); fmt.Sprint(got) != fmt.Sprint(test.want) {
			t.Errorf("%s: bases = %q, want %q", name, got, test.want)
		}
	}
}

func TestReadTrackFile_TagsOutrankThePath(t *testing.T) {
	got := music.ReadTrackFile(0, "CD2 - Live/1-03 Some Title.flac", mediatool.Tags{"tracknumber": "9"})
	got.RelPath = ""
	if want := (music.TrackFile{Disc: 2, DiscFrom: "folder", Track: 9, TrackFrom: "tag", Title: "Some Title"}); got != want {
		t.Errorf("%+v, want %+v", got, want)
	}
	if got := music.ReadTrackFile(0, "", mediatool.Tags{"tracknumber": "B2"}); got.Side != 2 || got.SideTrack != 2 || got.TrackFrom != "tag" {
		t.Errorf("a vinyl position in the tag = %+v, want side 2 track 2", got)
	}
}

func TestAlign_AFileNamedTrackZeroMatchesThePregapPart(t *testing.T) {
	parts := []music.Part{part("disc1:track0", "Hidden Zeta", ""), part("disc1:track1", "First Song", "")}
	candidates := []music.TrackFile{
		music.ReadTrackFile(5, "Album/00 - Hidden Zeta.flac", mediatool.Tags{}),
		{MediaObjectID: 6, Disc: 1, Track: 1, Title: "First Song"},
	}

	result := music.Align(parts, candidates)

	if result.Parts[0].File == nil || result.Parts[0].File.MediaObjectID != 5 || result.Parts[0].Basis != "position" || len(result.Extra) != 0 {
		t.Fatalf("want file 5 on the pregap by position and nothing extra, got %+v extra %+v", result.Parts[0], result.Extra)
	}
}

// A box set's discs carry no disc tag: the disc is in the file name, the folder or the "(Disc N)" album suffix.
func TestReadTrackFile_ReadsTheDiscFromNameFolderOrAlbumSuffix(t *testing.T) {
	for name, test := range map[string]struct {
		relPath string
		tags    mediatool.Tags
		disc    int
		from    string
	}{
		"name D-TT":             {"Box/Example Band - 2-01 - Opener.flac", mediatool.Tags{"TRACKNUMBER": "1"}, 2, "name"},
		"name CD segment":       {"Box/Example Band - CD3 - Opener.flac", mediatool.Tags{"TRACKNUMBER": "1"}, 3, "name"},
		"folder":                {"Box/Disc 2/01 - Opener.flac", mediatool.Tags{"TRACKNUMBER": "1"}, 2, "folder"},
		"album suffix":          {"Box/01 - Opener.flac", mediatool.Tags{"TRACKNUMBER": "1", "ALBUM": "Live Set (Disc 2)"}, 2, "album"},
		"album suffix, no path": {"", mediatool.Tags{"TRACKNUMBER": "1", "ALBUM": "Live Set [CD 4]"}, 4, "album"},
		"plain":                 {"Box/Example Band - Opener.flac", mediatool.Tags{"TRACKNUMBER": "1", "ALBUM": "Live Set"}, 0, ""},
		"tag wins":              {"Box/Example Band - 2-01 - Opener.flac", mediatool.Tags{"TRACKNUMBER": "1", "DISCNUMBER": "1"}, 1, "tag"},
	} {
		file := music.ReadTrackFile(1, test.relPath, test.tags)
		if file.Disc != test.disc || file.DiscFrom != test.from {
			t.Errorf("%s: disc %d from %q, want %d from %q", name, file.Disc, file.DiscFrom, test.disc, test.from)
		}
	}
}

func TestStripDiscSuffix(t *testing.T) {
	for title, want := range map[string][2]any{
		"Live Set (Disc 2)":     {"Live Set", 2},
		"Live Set [CD 1 of 5]":  {"Live Set", 1},
		"Live Set":              {"Live Set", 0},
		"(Disc 1)":              {"(Disc 1)", 0},
		"Disc Jockey (Disc 03)": {"Disc Jockey", 3},
	} {
		stripped, disc := music.StripDiscSuffix(title)
		if stripped != want[0] || disc != want[1] {
			t.Errorf("%q = %q, %d; want %v", title, stripped, disc, want)
		}
	}
}

// A part naming a version is never filled by a file without it; a file naming more than a plain part fills it,
// after the part's own recording.
func TestAlign_VersionWords(t *testing.T) {
	for _, test := range []struct {
		name  string
		parts []string
		files []music.TrackFile
		want  []int64
	}{
		{"the plain song is not its instrumental", []string{"Invented Song (Instrumental)"},
			[]music.TrackFile{{MediaObjectID: 1, Disc: 1, Track: 1, Title: "Invented Song"}}, []int64{0}},
		{"nor by title alone", []string{"Invented Song (Instrumental)"},
			[]music.TrackFile{{MediaObjectID: 1, Title: "Invented Song"}}, []int64{0}},
		{"a tagged edit fills the plain part at its place", []string{"Invented Song"},
			[]music.TrackFile{{MediaObjectID: 1, Disc: 1, Track: 1, Title: "Invented Song (Radio Edit)"}}, []int64{1}},
		{"a live part takes the bare file", []string{"Invented Song (Live)"},
			[]music.TrackFile{{MediaObjectID: 1, Disc: 1, Track: 1, Title: "Invented Song"}}, []int64{1}},
		{"each version takes its own part", []string{"Invented Song (Instrumental)", "Invented Song"},
			[]music.TrackFile{{MediaObjectID: 1, Title: "Invented Song"}, {MediaObjectID: 2, Title: "Invented Song (Instrumental)"}},
			[]int64{2, 1}},
		{"the part's own recording beats a closer spelling of another", []string{"Invented Song"},
			[]music.TrackFile{{MediaObjectID: 1, Title: "Invented Song (Demo)"}, {MediaObjectID: 2, Title: "Inwented Sonk"}},
			[]int64{2}},
	} {
		var parts []music.Part
		for i, title := range test.parts {
			parts = append(parts, part(fmt.Sprintf("disc1:track%d", i+1), title, ""))
		}
		var got []int64
		for _, aligned := range music.Align(parts, test.files).Parts {
			id := int64(0)
			if aligned.File != nil {
				id = aligned.File.MediaObjectID
			}
			got = append(got, id)
		}
		if !slices.Equal(got, test.want) {
			t.Errorf("%s: parts took %v, want %v", test.name, got, test.want)
		}
	}
}

// A release may write "(radio edit)" where the file does not; that fills the part only where nothing else could be meant.
func TestAlign_TheOnlyFileOfASongFillsItsNamedCut(t *testing.T) {
	plain := music.TrackFile{MediaObjectID: 1, Disc: 1, Track: 9, Title: "Song"}
	second := part("disc1:track3", "Song", "")
	twice := part("disc1:track2", "Song (radio edit)", "")
	twice.OtherCut = true
	for name, one := range map[string]struct {
		parts []music.Part
		files []music.TrackFile
		want  bool
	}{
		"the song's only part and file":      {[]music.Part{part("disc1:track2", "Song (radio edit)", "")}, []music.TrackFile{plain}, true},
		"the release has the plain song too": {[]music.Part{part("disc1:track2", "Song (radio edit)", ""), second}, []music.TrackFile{plain}, false},
		"the plain song is on another part":  {[]music.Part{twice}, []music.TrackFile{plain}, false},
		"two files of the song":              {[]music.Part{part("disc1:track2", "Song (radio edit)", "")}, []music.TrackFile{plain, {MediaObjectID: 2, Track: 8, Disc: 1, Title: "Song"}}, false},
		"another recording, not a cut":       {[]music.Part{part("disc1:track2", "Song (instrumental)", "")}, []music.TrackFile{plain}, false},
	} {
		if got := music.Align(one.parts, one.files).Parts[0].File != nil; got != one.want {
			t.Errorf("%s: filled = %t, want %t", name, got, one.want)
		}
	}
}

// Two files tagged with one recording: each goes to the track its title names.
func TestAlign_OneRecordingOnTwoFilesGoesByTitle(t *testing.T) {
	parts := []music.Part{part("disc1:track1", "Song (Nebo remix)", "rec-1"), part("disc1:track2", "Song (radio mix)", "rec-2")}
	result := music.Align(parts, []music.TrackFile{
		{MediaObjectID: 1, Disc: 1, Track: 1, Title: "Song (Radio Mix)", RecordingMBID: "rec-1"},
		{MediaObjectID: 2, Disc: 1, Track: 2, Title: "Song (Nebo Remix)", RecordingMBID: "rec-1"},
	})
	for index, want := range []int64{2, 1} {
		if file := result.Parts[index].File; file == nil || file.MediaObjectID != want {
			t.Errorf("part %d holds %+v, want file %d", index+1, file, want)
		}
	}
}
