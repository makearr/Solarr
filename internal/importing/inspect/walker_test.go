package inspect_test

import (
	"context"
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/importing/inspect"
)

// walkAll runs a Walker to completion from the beginning and collects every
// emitted cluster into one flat slice, the shape most of these tests want to
// assert against.
func walkAll(t *testing.T, tr *tree, opts inspect.WalkOptions) ([]inspect.Unit, inspect.WalkResult) {
	t.Helper()
	var units []inspect.Unit
	result, err := inspect.NewWalker().Walk(t.Context(), tr.fsys, root, inspect.WalkState{}, opts,
		func(_ context.Context, batch []inspect.Unit) error {
			units = append(units, batch...)
			return nil
		})
	if err != nil {
		t.Fatalf("Walk: %v", err)
	}
	return units, result
}

// Walker must group exactly the same as Run for every one of Run's own hard
// cases -- it is a different traversal strategy over the same rules, not a
// different set of rules.

func TestWalker_ArtistAlbumTrackAtDepthThree(t *testing.T) {
	tr := newTree(t, "Katupoken/KI Pecezinu/01 Sesoge.flac")
	units, result := walkAll(t, tr, inspect.WalkOptions{})
	if len(units) != 1 {
		t.Fatalf("got %d units, want 1: %+v", len(units), units)
	}
	if units[0].Directory != "Katupoken/KI Pecezinu" {
		t.Errorf("Directory = %q, want Katupoken/KI Pecezinu", units[0].Directory)
	}
	if !result.Completed {
		t.Error("Completed = false, want true for an uninterrupted walk")
	}
}

func TestWalker_DiscSubfoldersMergeIntoOneUnit(t *testing.T) {
	tr := newTree(t,
		"Dipa Cogaf/The Gupe/CD1/01-track.flac", "Dipa Cogaf/The Gupe/CD1/02-track.flac",
		"Dipa Cogaf/The Gupe/CD2/01-track.flac", "Dipa Cogaf/The Gupe/CD2/02-track.flac",
	)
	units, _ := walkAll(t, tr, inspect.WalkOptions{})
	if len(units) != 1 {
		t.Fatalf("got %d units, want 1 merged disc set: %+v", len(units), units)
	}
	if len(units[0].Media) != 4 {
		t.Errorf("got %d media files, want all 4 tracks merged", len(units[0].Media))
	}
	if units[0].Directory != "Dipa Cogaf/The Gupe" {
		t.Errorf("Directory = %q, want the parent of CD1/CD2", units[0].Directory)
	}
	found := false
	for _, s := range units[0].Evidence.Signals {
		if s.Kind == inspect.SignalDiscSubfolder {
			found = true
		}
	}
	if !found {
		t.Error("merged unit carries no SignalDiscSubfolder evidence")
	}
}

func TestWalker_TwoUnrelatedAlbumsFlatWithDisagreeingTagsSplitDecisively(t *testing.T) {
	tr := newTree(t, "Unsorted/a.flac", "Unsorted/b.flac", "Unsorted/c.flac", "Unsorted/d.flac")
	tagged := keyedGrouper(inspect.SignalTagAgreement, map[string]string{
		"Unsorted/a.flac": "Katupoken / KI Pecezinu", "Unsorted/b.flac": "Katupoken / KI Pecezinu",
		"Unsorted/c.flac": "Migf / Gesuhu", "Unsorted/d.flac": "Migf / Gesuhu",
	})
	units, _ := walkAll(t, tr, inspect.WalkOptions{Tags: tagged})
	if len(units) != 2 {
		t.Fatalf("got %d units, want 2 (split by disagreeing tags): %+v", len(units), units)
	}
}

func TestWalker_DiscographyTwoLevelsDownProducesOneUnitPerAlbum(t *testing.T) {
	tr := newTree(t,
		"Artist/Album1/01.flac", "Artist/Album1/02.flac",
		"Artist/Album2/01.flac", "Artist/Album2/02.flac",
		"Artist/Album3/01.flac",
	)
	units, _ := walkAll(t, tr, inspect.WalkOptions{})
	if len(units) != 3 {
		t.Fatalf("got %d units, want one per album: %+v", len(units), units)
	}
}

// The exact case ADR-48's own text names for resumability: a whole-library
// walk interrupted part-way must not redo, or lose, work already committed.
func TestWalker_ResumesFromCursorWithoutReemittingOrMissingWork(t *testing.T) {
	tr := newTree(t,
		"Artist/Album1/01.flac", "Artist/Album1/02.flac",
		"Artist/Album2/01.flac",
		"Artist/Album3/01.flac",
	)

	var firstPass []string
	result, err := inspect.NewWalker().Walk(t.Context(), tr.fsys, root, inspect.WalkState{}, inspect.WalkOptions{},
		func(_ context.Context, batch []inspect.Unit) error {
			firstPass = append(firstPass, batch[0].Directory)
			if batch[0].Directory == "Artist/Album2" {
				return errInterrupted
			}
			return nil
		})
	if err == nil {
		t.Fatal("Walk succeeded, want the injected interruption to have stopped it")
	}
	if len(firstPass) != 2 {
		t.Fatalf("emitted %d clusters before interruption, want 2 (Album1, Album2): %v", len(firstPass), firstPass)
	}
	interruptedCursor := result.State.Cursor
	if interruptedCursor != "Artist/Album1" {
		t.Fatalf("cursor after interruption = %q, want Artist/Album1 (the last one committed)", interruptedCursor)
	}

	var secondPass []string
	result2, err := inspect.NewWalker().Walk(t.Context(), tr.fsys, root,
		inspect.WalkState{Cursor: interruptedCursor}, inspect.WalkOptions{},
		func(_ context.Context, batch []inspect.Unit) error {
			secondPass = append(secondPass, batch[0].Directory)
			return nil
		})
	if err != nil {
		t.Fatalf("resumed Walk: %v", err)
	}
	if !result2.Completed {
		t.Error("resumed walk did not complete")
	}
	want := []string{"Artist/Album2", "Artist/Album3"}
	if len(secondPass) != len(want) {
		t.Fatalf("resumed pass emitted %v, want %v", secondPass, want)
	}
	for i, dir := range want {
		if secondPass[i] != dir {
			t.Errorf("resumed pass emitted %v, want %v", secondPass, want)
			break
		}
	}
}

// A cursor naming a directory this run's traversal never reaches (deleted or
// renamed between runs) must fail loudly rather than silently skip everything
// after it -- the one failure mode worse than redoing work.
func TestWalker_ErrorsWhenTheResumeCursorIsNeverFound(t *testing.T) {
	tr := newTree(t, "Artist/Album1/01.flac")
	_, err := inspect.NewWalker().Walk(t.Context(), tr.fsys, root,
		inspect.WalkState{Cursor: "Artist/Vanished"}, inspect.WalkOptions{},
		func(context.Context, []inspect.Unit) error { return nil })
	if err == nil {
		t.Fatal("Walk succeeded despite a resume cursor that was never reached")
	}
}

// EstimateUnits agrees with a real Walk over the same tree when there is no
// tag evidence to disagree over -- the common case, since Job.Run's own
// WalkOptions{} never feeds Walk any tags either (todo 4.21).
func TestEstimateUnits_MatchesARealWalkWithNoTagEvidence(t *testing.T) {
	tr := newTree(t,
		"Katupoken/KI Pecezinu/01 Sesoge.flac",
		"Dipa Cogaf/The Gupe/CD1/01-track.flac", "Dipa Cogaf/The Gupe/CD2/01-track.flac",
	)
	units, _ := walkAll(t, tr, inspect.WalkOptions{})

	estimate, err := inspect.EstimateUnits(t.Context(), tr.fsys, root, nil)
	if err != nil {
		t.Fatalf("EstimateUnits: %v", err)
	}
	if estimate != len(units) {
		t.Errorf("EstimateUnits = %d, want %d (matching the real walk)", estimate, len(units))
	}
}

// A directory only tag evidence would split (no structural signal at all --
// same album name, same track numbers, only the release id disagrees) is the
// one accepted inaccuracy: the estimate cannot see that far ahead of a real
// probe, so it undercounts one real unit as one.
func TestEstimateUnits_UndercountsATagOnlySplit(t *testing.T) {
	tr := newTree(t, "Messy/01 Track.flac", "Messy/02 Track.flac")
	estimate, err := inspect.EstimateUnits(t.Context(), tr.fsys, root, nil)
	if err != nil {
		t.Fatalf("EstimateUnits: %v", err)
	}
	if estimate != 1 {
		t.Errorf("EstimateUnits = %d, want 1 (no structural signal to split on without tags)", estimate)
	}
}

var errInterrupted = &interruptedError{}

type interruptedError struct{}

func (*interruptedError) Error() string { return "injected interruption" }

// A walk limited to some files sees only those: the finished tracks of a download that stalled.
func TestWalker_OnlySeesTheFilesItIsGiven(t *testing.T) {
	tr := newTree(t, "Katupoken/KI Pecezinu/01 Sesoge.flac", "Katupoken/KI Pecezinu/02 Vagelo.flac", "Katupoken/KI Pecezinu/03 Rumi.flac")
	units, _ := walkAll(t, tr, inspect.WalkOptions{Only: map[string]bool{
		"Katupoken/KI Pecezinu/01 Sesoge.flac": true, "Katupoken/KI Pecezinu/03 Rumi.flac": true,
	}})
	if len(units) != 1 || len(units[0].Media) != 2 || units[0].Media[0].RelPath != "Katupoken/KI Pecezinu/01 Sesoge.flac" ||
		units[0].Media[1].RelPath != "Katupoken/KI Pecezinu/03 Rumi.flac" {
		t.Errorf("units = %+v, want one album of the two files given", units)
	}
}

// A file taken up elsewhere, as an opened archive is, is no companion of the units beside it.
func TestWalker_LeavesSkippedFilesOutOfAUnit(t *testing.T) {
	tr := newTree(t, "Katupoken/01 Sesoge.flac", "Katupoken/KI Pecezinu.zip")
	units, _ := walkAll(t, tr, inspect.WalkOptions{Skip: map[string]bool{"Katupoken/KI Pecezinu.zip": true}})
	if len(units) != 1 || len(units[0].Media) != 1 || len(units[0].Other) != 0 {
		t.Errorf("units = %+v, want the one track with nothing beside it", units)
	}
}

// A download is untrusted: a symlink in it is never imported, so it cannot bring the file it points at into a library.
func TestWalker_AndListFilesNeverImportASymlink(t *testing.T) {
	tr := newTree(t, "Katupoken/KI Pecezinu/01 Sesoge.flac")
	if err := tr.fsys.MkdirAll("/config", 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if file, err := tr.fsys.Create("/config/settings.db"); err != nil {
		t.Fatalf("Create: %v", err)
	} else {
		_, _ = file.Write(make([]byte, 300*1024))
		_ = file.Close()
	}
	for _, link := range []string{"Katupoken/KI Pecezinu/02 Vagelo.flac", "Katupoken/KI Pecezinu/album.nfo"} {
		if err := tr.fsys.Symlink("/config/settings.db", root+"/"+link); err != nil {
			t.Fatalf("Symlink: %v", err)
		}
	}

	units, _ := walkAll(t, tr, inspect.WalkOptions{})
	if len(units) != 1 || len(units[0].Media) != 1 || len(units[0].Other) != 0 {
		t.Errorf("units = %+v, want one album of the one real file", units)
	}
	files, err := inspect.ListFiles(t.Context(), tr.fsys, root, 0)
	if err != nil {
		t.Fatalf("ListFiles: %v", err)
	}
	if len(files) != 1 || files[0].RelPath != "Katupoken/KI Pecezinu/01 Sesoge.flac" {
		t.Errorf("ListFiles = %+v, want only the real file", files)
	}
}

func TestWalker_SubtitlesInASubsFolderBelongToTheUnit(t *testing.T) {
	tr := newTree(t, "Rel/S01E01.mkv", "Rel/Subs/S01E01.English.srt", "Rel/Subs/readme.txt")
	units, _ := walkAll(t, tr, inspect.WalkOptions{})
	if len(units) != 1 {
		t.Fatalf("got %d units, want 1: %+v", len(units), units)
	}
	var others []string
	for _, file := range units[0].Other {
		others = append(others, file.RelPath)
	}
	if len(others) != 1 || others[0] != "Rel/Subs/S01E01.English.srt" {
		t.Errorf("Other = %v, want only the subtitle from Subs/", others)
	}
}

// Releases name the subtitle folder in several ways; every one is the unit's own.
func TestWalker_EverySubtitleFolderNameBelongsToTheUnit(t *testing.T) {
	for _, folder := range []string{"Sub", "Subtitles", "Subtitle", "VobSub", "idx"} {
		tr := newTree(t, "Rel/S01E01.mkv", "Rel/"+folder+"/S01E01.English.srt")
		units, _ := walkAll(t, tr, inspect.WalkOptions{})
		if len(units) != 1 || len(units[0].Other) != 1 || units[0].Other[0].RelPath != "Rel/"+folder+"/S01E01.English.srt" {
			t.Errorf("%s: units = %+v, want the subtitle with the unit", folder, units)
		}
	}
}

// Scene packs keep one folder of subtitles per episode under Subs; they follow the unit, but only two folders deep.
func TestWalker_AnEpisodeFolderUnderSubsBelongsToTheUnit(t *testing.T) {
	tr := newTree(t, "Rel/S01E01.mkv", "Rel/Subs/S01E01/2_English.srt", "Rel/Subs/S01E01/3_French.srt", "Rel/Subs/a/b/c/Deep.srt")
	units, _ := walkAll(t, tr, inspect.WalkOptions{})
	var got []string
	for _, other := range units[0].Other {
		got = append(got, other.RelPath)
	}
	want := []string{"Rel/Subs/S01E01/2_English.srt", "Rel/Subs/S01E01/3_French.srt"}
	if len(units) != 1 || !reflect.DeepEqual(got, want) {
		t.Errorf("units = %d, other = %v, want %v", len(units), got, want)
	}
}

// The import walk and a held unit's re-read are the same reader: a symlink is never media and the recycle folder is never entered.
func TestWalker_AndSplitDirectoryReadAFolderAlike(t *testing.T) {
	tr := newTree(t, "Rel/01 One.flac", "Rel/02 Two.flac")
	if err := tr.fsys.MkdirAll("/config", 0o755); err != nil {
		t.Fatal(err)
	}
	if file, err := tr.fsys.Create("/config/settings.db"); err != nil {
		t.Fatal(err)
	} else {
		_, _ = file.Write(make([]byte, 300*1024))
		_ = file.Close()
	}
	if err := tr.fsys.Symlink("/config/settings.db", root+"/Rel/03 Link.flac"); err != nil {
		t.Fatal(err)
	}
	if err := tr.fsys.MkdirAll(root+"/Rel/"+inspect.RecycleFolder, 0o755); err != nil {
		t.Fatal(err)
	}
	if file, err := tr.fsys.Create(root + "/Rel/" + inspect.RecycleFolder + "/old.flac"); err != nil {
		t.Fatal(err)
	} else {
		_, _ = file.Write(make([]byte, 300*1024))
		_ = file.Close()
	}

	walked, _ := walkAll(t, tr, inspect.WalkOptions{})
	split, err := inspect.SplitDirectory(t.Context(), tr.fsys, root+"/Rel", nil, 0, false)
	if err != nil {
		t.Fatalf("SplitDirectory: %v", err)
	}
	if len(walked) != 1 || len(split) != 1 || len(walked[0].Media) != 2 || len(split[0].Media) != 2 {
		t.Errorf("walked %+v, split %+v; want both to see the two real files", walked, split)
	}
}

// A clip in a folder named Sample is a preview, not an episode, though it clears the size floor and no probe ran.
func TestClassify_AFileInASampleFolderIsJunk(t *testing.T) {
	const big = 80 * 1024 * 1024
	for relPath, want := range map[string]inspect.Class{
		"Rel/Sample/rel-sample.mkv": inspect.ClassJunk,
		"Rel/SAMPLE/clip.mkv":       inspect.ClassJunk,
		"Rel/Samples/clip.mkv":      inspect.ClassMedia,
		"Rel/S01E01.mkv":            inspect.ClassMedia,
	} {
		if got := inspect.Classify(relPath, big, 0); got != want {
			t.Errorf("Classify(%q) = %s, want %s", relPath, got, want)
		}
	}
}

// A release's own sample and a tracker's promo clip are named for what they are, and no real feature is.
func TestClassify_ASampleOrPromoClipByNameIsJunk(t *testing.T) {
	const big = 80 * 1024 * 1024
	for relPath, want := range map[string]inspect.Class{
		"Rel/sample.avi":                      inspect.ClassJunk,
		"Rel/rel.name-sample.mkv":             inspect.ClassJunk,
		"Rel/ETRG.mp4":                        inspect.ClassJunk,
		"Rel/RARBG.com.mp4":                   inspect.ClassJunk,
		"Rel/www.example-tracker.org.mkv":     inspect.ClassJunk,
		"Rel/The Sample Film 2019.mkv":        inspect.ClassMedia,
		"Rel/07 - Sample.flac":                inspect.ClassMedia,
		"Rel/Film.2019.1080p.BluRay.x264.mkv": inspect.ClassMedia,
	} {
		if got := inspect.Classify(relPath, big, 0); got != want {
			t.Errorf("Classify(%q) = %s, want %s", relPath, got, want)
		}
	}
}

// The artwork and sidecars of a disc subfolder follow the album the discs make.
func TestWalker_TheSidecarsOfDiscSubfoldersFollowTheAlbum(t *testing.T) {
	tr := newTree(t, "Album/CD1/01.flac", "Album/CD1/cover.jpg", "Album/CD2/01.flac", "Album/CD2/rip.log", "Album/folder.jpg")
	units, _ := walkAll(t, tr, inspect.WalkOptions{})
	var got []string
	for _, other := range units[0].Other {
		got = append(got, other.RelPath)
	}
	slices.Sort(got)
	want := []string{"Album/CD1/cover.jpg", "Album/CD2/rip.log", "Album/folder.jpg"}
	if len(units) != 1 || !slices.Equal(got, want) {
		t.Errorf("units = %d, other = %v, want %v", len(units), got, want)
	}
}

func TestWalker_ABlurayFolderIsOneUnitHeldAsADiscStructure(t *testing.T) {
	tr := newTree(t, "Invented Film (2001)/BDMV/STREAM/00000.m2ts", "Invented Film (2001)/BDMV/STREAM/00001.m2ts",
		"Invented Film (2001)/BDMV/index.bdmv", "Invented Film (2001)/poster.jpg")
	units, _ := walkAll(t, tr, inspect.WalkOptions{})
	if len(units) != 1 || units[0].Directory != "Invented Film (2001)" || len(units[0].Media) != 2 {
		t.Fatalf("units = %+v, want one unit of the folder holding both streams", units)
	}
	want := []inspect.Signal{{Kind: inspect.SignalDiscStructure, Detail: "BDMV"}}
	if !slices.Equal(units[0].Evidence.Signals, want) {
		t.Errorf("Signals = %+v, want %+v", units[0].Evidence.Signals, want)
	}
}

// MERGE-6: Run, Walk and SplitDirectory read a download the same way: the same fixture gives the same units.
func TestInspection_RunWalkAndSplitDirectoryAgreeOnTheSameTree(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files []string
		links []string
		// flat is the one directory SplitDirectory is asked about, empty when the tree has none.
		flat string
	}{
		{"a symlink is never a file", []string{"Album/01 Sesoge.flac", "Album/02 Vagelo.flac", "Album/cover.jpg"}, []string{"Album/03 Rumi.flac"}, "Album"},
		{"the recycle folder is not entered", []string{"Album/01 Sesoge.flac", "Album/.solarr-recycle/old.flac"}, nil, "Album"},
		{"subtitles follow the video", []string{"Rel/S01E01.mkv", "Rel/Subs/S01E01.English.srt"}, nil, ""},
		{"a disc sidecar follows the album", []string{"Artist/Album/CD1/01-a.flac", "Artist/Album/CD1/cover.jpg", "Artist/Album/CD2/01-b.flac"}, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := newTree(t, tc.files...)
			if len(tc.links) > 0 {
				if err := tr.fsys.MkdirAll("/config", 0o755); err != nil {
					t.Fatal(err)
				}
				tr.write(t, "../config/target.flac", 300*1024)
				for _, link := range tc.links {
					if err := tr.fsys.Symlink(root+"/../config/target.flac", root+"/"+link); err != nil {
						t.Fatalf("Symlink: %v", err)
					}
				}
			}
			ran, err := inspect.Run(t.Context(), tr.fsys, root, inspect.Options{})
			if err != nil {
				t.Fatal(err)
			}
			walked, _ := walkAll(t, tr, inspect.WalkOptions{})
			if len(ran.Units) == 0 || !reflect.DeepEqual(ran.Units, walked) {
				t.Errorf("Run = %+v\nWalk = %+v\nwant the same units", ran.Units, walked)
			}
			for _, unit := range walked {
				for _, file := range append(slices.Clone(unit.Media), unit.Other...) {
					if slices.Contains(tc.links, file.RelPath) || strings.Contains(file.RelPath, ".solarr-recycle") {
						t.Errorf("%s was read: a link and the recycle folder are never part of a unit", file.RelPath)
					}
				}
			}
			if tc.flat == "" {
				return
			}
			split, err := inspect.SplitDirectory(t.Context(), tr.fsys, root+"/"+tc.flat, nil, 0, false)
			if err != nil || len(split) != len(walked) {
				t.Fatalf("SplitDirectory = %+v, %v; want the %d unit(s) Walk found", split, err, len(walked))
			}
			names := func(files []inspect.File) []string {
				var out []string
				for _, f := range files {
					out = append(out, path.Base(f.RelPath))
				}
				return out
			}
			if !slices.Equal(names(split[0].Media), names(walked[0].Media)) || !slices.Equal(names(split[0].Other), names(walked[0].Other)) {
				t.Errorf("SplitDirectory files = %v / %v, Walk = %v / %v", names(split[0].Media), names(split[0].Other), names(walked[0].Media), names(walked[0].Other))
			}
		})
	}
}

func TestWalker_EachLooseVideoInTheDownloadFolderIsItsOwnUnit(t *testing.T) {
	tr := newTree(t,
		"Example.Show.S01E01.1080p.mkv", "Example.Show.S01E02.1080p.mkv", "Example.Film.2001.720p.mp4",
		"Some Album/01 One.flac", "Some Album/02 Two.flac",
	)
	units, _ := walkAll(t, tr, inspect.WalkOptions{})
	var loose []string
	for _, unit := range units {
		if unit.Directory == "" {
			if len(unit.Media) != 1 {
				t.Errorf("loose unit holds %d files, want 1: %+v", len(unit.Media), unit)
			}
			loose = append(loose, unit.Media[0].RelPath)
		}
	}
	slices.Sort(loose)
	want := []string{"Example.Film.2001.720p.mp4", "Example.Show.S01E01.1080p.mkv", "Example.Show.S01E02.1080p.mkv"}
	if !reflect.DeepEqual(loose, want) {
		t.Errorf("loose units = %v, want %v", loose, want)
	}
	if len(units) != 4 {
		t.Errorf("got %d units, want 3 loose videos and the album: %+v", len(units), units)
	}
}

func TestWalker_NumberedFoldersMergeAsDiscsButALoneOneDoesNot(t *testing.T) {
	set := newTree(t, "Example Band - Live/1/01 a.flac", "Example Band - Live/1/02 b.flac", "Example Band - Live/2/01 c.flac", "Example Band - Live/Artwork/front.jpg")
	units, _ := walkAll(t, set, inspect.WalkOptions{})
	if len(units) != 1 || units[0].Directory != "Example Band - Live" || len(units[0].Media) != 3 {
		t.Errorf("numbered discs: got %+v, want one unit of 3 files at the album folder", units)
	}
	lone := newTree(t, "Example Band/1/01 a.flac", "Example Band/1/02 b.flac")
	units, _ = walkAll(t, lone, inspect.WalkOptions{})
	if len(units) != 1 || units[0].Directory != "Example Band/1" {
		t.Errorf("lone numbered folder: got %+v, want the unit at Example Band/1", units)
	}
	notFromOne := newTree(t, "Example Band/3/01 a.flac", "Example Band/4/01 b.flac")
	units, _ = walkAll(t, notFromOne, inspect.WalkOptions{})
	if len(units) != 2 {
		t.Errorf("numbered folders not starting at 1: got %d units, want 2", len(units))
	}
}

func TestWalker_AFolderWithoutMediaIsReportedWithItsReason(t *testing.T) {
	tr := newTree(t,
		"Set One/a.jpg", "Set One/b.jpg", "Unfinished/rel.par2", "Unfinished/rel.nzb",
		"Album/01 a.flac", "Album/cover.jpg", "Album/Scans/x.jpg",
	)
	units, _ := walkAll(t, tr, inspect.WalkOptions{})
	got := map[string]string{}
	for _, unit := range units {
		got[unit.Directory] = unit.Leftover
		if unit.Leftover != "" && len(unit.Media) != 0 {
			t.Errorf("%s: leftover unit holds media %+v", unit.Directory, unit.Media)
		}
	}
	want := map[string]string{"Album": "", "Set One": inspect.LeftoverPictures, "Unfinished": inspect.LeftoverIncomplete}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("units = %v, want %v", got, want)
	}
}

func TestLeftoverReason(t *testing.T) {
	cases := []struct {
		name   string
		files  []inspect.File
		reason string
		ok     bool
	}{
		{"nothing", nil, inspect.LeftoverEmpty, true},
		{"pictures", []inspect.File{{Class: inspect.ClassArtwork}, {Class: inspect.ClassArtwork}, {Class: inspect.ClassSidecar}}, inspect.LeftoverPictures, true},
		{"a sample", []inspect.File{{Class: inspect.ClassJunk}, {Class: inspect.ClassArtwork}}, inspect.LeftoverTooSmall, true},
		{"repair files", []inspect.File{{Class: inspect.ClassUnknown}, {Class: inspect.ClassSidecar}}, inspect.LeftoverIncomplete, true},
		{"an archive may unpack", []inspect.File{{Class: inspect.ClassArchive}, {Class: inspect.ClassArtwork}}, "", false},
	}
	for _, c := range cases {
		if reason, ok := inspect.LeftoverReason(c.files, false); reason != c.reason || ok != c.ok {
			t.Errorf("%s: got %q %v, want %q %v", c.name, reason, ok, c.reason, c.ok)
		}
	}
}

func TestLeftoverReasonOfABookLibraryNamesEbooks(t *testing.T) {
	notes := []inspect.File{{Class: inspect.ClassUnknown}}
	pictures := []inspect.File{{Class: inspect.ClassArtwork}}
	if reason, _ := inspect.LeftoverReason(notes, true); reason != inspect.LeftoverIncompleteBooks {
		t.Errorf("incomplete = %q", reason)
	}
	if reason, _ := inspect.LeftoverReason(pictures, true); reason != inspect.LeftoverPicturesBooks {
		t.Errorf("pictures = %q", reason)
	}
}

func TestLeftoverReasonOfTextAndWordFiles(t *testing.T) {
	documents := []inspect.File{{Class: inspect.ClassDocument}, {Class: inspect.ClassDocument}, {Class: inspect.ClassSidecar}}
	if reason, _ := inspect.LeftoverReason(documents, true); reason != inspect.LeftoverDocumentsBooks {
		t.Errorf("book library = %q", reason)
	}
	if reason, _ := inspect.LeftoverReason(documents, false); reason != inspect.LeftoverDocuments {
		t.Errorf("other library = %q", reason)
	}
	mostlyJunk := []inspect.File{{Class: inspect.ClassDocument}, {Class: inspect.ClassUnknown}, {Class: inspect.ClassUnknown}, {Class: inspect.ClassUnknown}}
	if reason, _ := inspect.LeftoverReason(mostlyJunk, true); reason != inspect.LeftoverIncompleteBooks {
		t.Errorf("one document among repair files = %q", reason)
	}
}

func TestWalker_AnInspectedFolderWithoutMediaIsReportedItself(t *testing.T) {
	cases := map[string]struct {
		files  []string
		reason string
	}{
		"release-info files only": {[]string{"a.diz", "b.diz"}, inspect.LeftoverIncomplete},
		"pictures in a subfolder": {[]string{"Pics/a.jpg", "Pics/b.jpg"}, inspect.LeftoverPictures},
		"pictures at the top":     {[]string{"a.jpg", "b.jpg", "c.jpg"}, inspect.LeftoverPictures},
		"repair files":            {[]string{"r.par2", "r.nzb"}, inspect.LeftoverIncomplete},
	}
	for name, tc := range cases {
		units, _ := walkAll(t, newTree(t, tc.files...), inspect.WalkOptions{})
		if len(units) != 1 || units[0].Leftover != tc.reason || len(units[0].Media) != 0 {
			t.Errorf("%s: units = %+v, want one leftover unit %q", name, units, tc.reason)
		}
	}
	if units, _ := walkAll(t, newTree(t, "Album/01 a.flac"), inspect.WalkOptions{}); len(units) != 1 || units[0].Leftover != "" {
		t.Errorf("an album: units = %+v, want only the album", units)
	}
}
