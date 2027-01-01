package importjob_test

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/importing/importjob"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// A held unit that had its folder to itself is found again whole, however its files would split if the folder were the
// download itself.
func TestManualCommitter_CommitHeldTakesEveryFileOfAUnitsOwnFolder(t *testing.T) {
	for name, files := range map[string][]string{
		"several videos":     {"Pack/Night.Harbor.S01E01.mkv", "Pack/Night.Harbor.S01E02.mkv", "Pack/Night.Harbor.S01E03.mkv"},
		"numbers restart":    {"Pack/01 Tide.flac", "Pack/02 Quay.flac", "Pack/01 Wharf.flac", "Pack/02 Pier.flac"},
		"parts on two discs": {"Pack/CD1/01 Tide.flac", "Pack/CD2/01 Quay.flac"},
	} {
		t.Run(name, func(t *testing.T) {
			fx := newFixture(t)
			for _, file := range files {
				writeFile(t, fx.fsys, filepath.Join(root, file), 200*1024)
				fx.clock.Advance(time.Minute)
				// One release by its tags, which is what the walk reads and the second walk does not.
				fx.tool.byPath[filepath.Join(root, file)] = mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID, "album": "Harbour"}
			}
			catID := int64(7)
			if err := fx.run(t, fx.job(t, 0.99), importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual, CategoryID: &catID}); err != nil {
				t.Fatalf("Run: %v", err)
			}
			done, err := fx.sessions().List(t.Context(), library.ImportDone, false)
			if err != nil || len(done) != 1 {
				t.Fatalf("sessions = %+v, %v", done, err)
			}
			units, err := fx.sessions().ListUnits(t.Context(), done[0].ID)
			if err != nil || len(units) != 1 || units[0].Decision != library.UnitQueue {
				t.Fatalf("units = %+v, %v, want one held", units, err)
			}
			committer := &fakeCommitter{workID: seedWork(t, fx)}
			if _, err := manualCommitter(fx, committer).CommitHeldAs(t.Context(), units[0].ID, "musicbrainz:release-group", releaseGroupMBID); err != nil {
				t.Fatalf("CommitHeld: %v", err)
			}
			got := slices.Sorted(slices.Values(committer.calls[0].mediaPaths))
			want := slices.Sorted(slices.Values(files))
			if !slices.Equal(got, want) {
				t.Errorf("placed %q, want %q", got, want)
			}
		})
	}
}

// Of two works sharing a folder, each takes the files named after its own media and the folder's unnamed ones.
func TestManualCommitter_CommitHeldLeavesAnotherUnitsNamedFiles(t *testing.T) {
	fx := newFixture(t)
	for _, file := range []string{"Messy/01 First.flac", "Messy/02 Second.flac", "Messy/01 Third.flac", "Messy/02 Fourth.flac"} {
		writeFile(t, fx.fsys, filepath.Join(root, file), 200*1024)
		fx.clock.Advance(time.Minute)
	}
	for _, file := range []string{"Messy/01 First.lrc", "Messy/01 Third.lrc", "Messy/folder.jpg"} {
		writeFile(t, fx.fsys, filepath.Join(root, file), 1024)
	}
	fx.tool.byPath[filepath.Join(root, "Messy/01 First.flac")] = mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	fx.tool.byPath[filepath.Join(root, "Messy/01 Third.flac")] = mediatool.Tags{"musicbrainz_releasegroupid": "12da0d0b-fcd0-499d-847f-d977177a2f87"}
	catID := int64(7)
	if err := fx.run(t, fx.job(t, 0.99), importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual, CategoryID: &catID}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	done, err := fx.sessions().List(t.Context(), library.ImportDone, false)
	if err != nil || len(done) != 1 {
		t.Fatalf("sessions = %+v, %v", done, err)
	}
	units, err := fx.sessions().ListUnits(t.Context(), done[0].ID)
	if err != nil || len(units) != 2 {
		t.Fatalf("units = %+v, %v, want two", units, err)
	}
	committer := &fakeCommitter{workID: seedWork(t, fx)}
	if _, err := manualCommitter(fx, committer).CommitHeld(t.Context(), units[0].ID); err != nil {
		t.Fatalf("CommitHeld: %v", err)
	}
	if got := slices.Sorted(slices.Values(committer.calls[0].otherPaths)); !slices.Equal(got, []string{"Messy/01 First.lrc", "Messy/folder.jpg"}) {
		t.Errorf("other files %q", got)
	}
}
