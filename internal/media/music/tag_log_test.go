package music_test

import (
	"context"
	"encoding/json"
	"io"
	"reflect"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

const logged = "/music/Heka/Zanuvode/01.m4a"

// reportingTagger answers each field it was asked to fill or set as changed from nothing to what was asked.
type reportingTagger struct {
	mediatool.Tool
	edits []mediatool.TagEdit
	// meanwhile runs after the copy was made, as another program writing the original would.
	meanwhile func()
}

func (r *reportingTagger) WriteTags(_ context.Context, edits []mediatool.TagEdit) ([]mediatool.TagResult, error) {
	results := make([]mediatool.TagResult, len(edits))
	for i, edit := range edits {
		r.edits = append(r.edits, edit)
		results[i].Before, results[i].After = mediatool.Tags{}, mediatool.Tags{}
		for _, asked := range []mediatool.Tags{edit.Fill, edit.Set} {
			for key, value := range asked {
				results[i].Changed = append(results[i].Changed, key)
				results[i].Before[key], results[i].After[key] = "", value
			}
		}
		for key, change := range edit.Change {
			results[i].Changed = append(results[i].Changed, key)
			results[i].Before[key], results[i].After[key] = change.Expect, change.To
		}
	}
	if r.meanwhile != nil {
		r.meanwhile()
	}
	return results, nil
}

func (*reportingTagger) AudioStreamMD5(context.Context, string) (string, error) { return "same", nil }

func logFixture(t *testing.T, options music.TagOptions) (*tagWritebackFixture, *reportingTagger) {
	t.Helper()
	fixture := newTagWritebackJob(t, music.TagRoot{ID: 1, Path: "/music", Options: options})
	identifyFile(t, fixture.opened, "Heka/Zanuvode/01.m4a", "rg-1", "rel-1")
	putFile(t, fixture.fs, logged, "audio")
	return fixture, &reportingTagger{}
}

func writes(t *testing.T, fixture *tagWritebackFixture) []library.TagWrite {
	t.Helper()
	runs, err := library.NewTagLog(fixture.opened).Runs(t.Context(), []int64{1}, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	var out []library.TagWrite
	for _, run := range runs {
		found, err := library.NewTagLog(fixture.opened).OfRun(t.Context(), run.RunID, 1, 0, 100)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, found...)
	}
	return out
}

// Filling never sets: the metadata goes where the file says nothing.
func TestTagWriteback_FillsMetadataOnlyWhereAFileHasNone(t *testing.T) {
	fixture, _ := logFixture(t, music.TagOptions{FillEmpty: true})
	want := []mediatool.TagEdit{{Path: logged, Fill: mediatool.Tags{"album": "Heka/Zanuvode/01.m4a"}, Set: mediatool.Tags{}}}
	if edits := fixture.run(t); !reflect.DeepEqual(edits, want) {
		t.Errorf("edits =\n%+v\nwant\n%+v", edits, want)
	}
}

// What was written is logged with what it replaced, and handed to the next write so a removed value stays removed.
func TestTagWriteback_LogsWhatItWroteAndSaysSoNextTime(t *testing.T) {
	fixture, tool := logFixture(t, music.TagOptions{FillEmpty: true})
	fixture.clock.Advance(time.Hour)
	job := fixture.jobWith(tool)
	run := func() {
		if err := job.Run(t.Context(), jobs.Job{Type: music.TagWritebackJobType}); err != nil {
			t.Fatal(err)
		}
	}
	run()
	got := writes(t, fixture)
	if len(got) != 1 || got[0].TagFieldChange != (library.TagFieldChange{Field: "album", After: "Heka/Zanuvode/01.m4a"}) || got[0].RelPath != "Heka/Zanuvode/01.m4a" {
		t.Fatalf("log = %+v, want the album filled", got)
	}
	// The wanted tags change, so the file is sent again.
	fixture.roots[0].Options.ReplaceIDs, fixture.roots[0].Options.WriteIDs = true, true
	run()
	if want := (mediatool.Tags{"album": "Heka/Zanuvode/01.m4a"}); len(tool.edits) != 2 || !reflect.DeepEqual(tool.edits[1].Wrote, want) {
		t.Errorf("edits = %+v, want the second to carry what was written", tool.edits)
	}
}

func TestTagWriteback_LeavesAFileSomebodyJustWrote(t *testing.T) {
	fixture, tool := logFixture(t, music.TagOptions{FillEmpty: true})
	fixture.clock.Advance(9 * time.Minute)
	job := fixture.jobWith(tool)
	if err := job.Run(t.Context(), jobs.Job{}); err != nil || len(tool.edits) != 0 {
		t.Fatalf("wrote %+v (%v), want the file left for now", tool.edits, err)
	}
	fixture.clock.Advance(2 * time.Minute)
	if err := job.Run(t.Context(), jobs.Job{}); err != nil || len(tool.edits) != 1 {
		t.Fatalf("wrote %+v (%v), want it written once it is quiet", tool.edits, err)
	}
}

// Another program writing the file while its copy is tagged wins: the copy is dropped and nothing is logged.
func TestTagWriteback_AFileWrittenMeanwhileIsNotReplaced(t *testing.T) {
	fixture, tool := logFixture(t, music.TagOptions{FillEmpty: true, VerifyAudio: true})
	fixture.clock.Advance(time.Hour)
	tool.meanwhile = func() {
		if err := fsx.WriteAtomic(fixture.fs, logged, func(w io.Writer) error { _, err := w.Write([]byte("somebody else's")); return err }); err != nil {
			t.Fatal(err)
		}
	}
	if err := fixture.jobWith(tool).Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	info, err := fixture.fs.Stat(logged)
	if err != nil || info.Size != int64(len("somebody else's")) {
		t.Errorf("file = %+v, %v; want the other program's", info, err)
	}
	if got := writes(t, fixture); len(got) != 0 {
		t.Errorf("log = %+v, want nothing", got)
	}
}

func (*restoringTagger) AudioStreamMD5(context.Context, string) (string, error) { return "same", nil }

// restoringTagger answers a change as done unless the field is one somebody else holds.
type restoringTagger struct {
	mediatool.Tool
	moved string
	edits []mediatool.TagEdit
}

func (r *restoringTagger) WriteTags(_ context.Context, edits []mediatool.TagEdit) ([]mediatool.TagResult, error) {
	results := make([]mediatool.TagResult, len(edits))
	for i, edit := range edits {
		r.edits = append(r.edits, edit)
		for field := range edit.Change {
			if field == r.moved {
				results[i].Held = append(results[i].Held, field)
				continue
			}
			results[i].Changed = append(results[i].Changed, field)
		}
		if edit.Uncover != "" {
			results[i].Changed = append(results[i].Changed, library.TagFieldCover)
		}
	}
	return results, nil
}

func restore(t *testing.T, fixture *tagWritebackFixture, tool mediatool.Tool, payload music.TagRestorePayload) {
	t.Helper()
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := (music.TagRestoreJob{Writer: fixture.jobWith(tool)}).Run(t.Context(), jobs.Job{Type: music.TagRestoreJobType, Payload: encoded}); err != nil {
		t.Fatal(err)
	}
}

// Undo asks for exactly what was there before, only while the file still holds what was written; what moved stays logged.
func TestTagRestore_PutsBackOnlyWhatTheFileStillHolds(t *testing.T) {
	fixture := newTagWritebackJob(t, music.TagRoot{ID: 1, Path: "/music"})
	object := identifyFile(t, fixture.opened, "Heka/Zanuvode/01.m4a", "rg-1", "rel-1")
	putFile(t, fixture.fs, logged, "audio")
	file := library.TaggedFile{MediaObjectID: object, RootFolderID: 1, RelPath: "Heka/Zanuvode/01.m4a"}
	log := library.NewTagLog(fixture.opened)
	changes := []library.TagFieldChange{{Field: "album", Before: "Old", After: "New"}, {Field: "cover", After: "abc"}, {Field: "title", After: "Zanu"}}
	if err := log.Add(t.Context(), "run", library.TagRunWrite, file, "same", changes, 100); err != nil {
		t.Fatal(err)
	}
	tool := &restoringTagger{moved: "title"}
	restore(t, fixture, tool, music.TagRestorePayload{RunID: "run", RootFolderID: 1})
	want := []mediatool.TagEdit{{Path: logged, Uncover: "abc", Change: map[string]mediatool.TagChange{
		"album": {Expect: "New", To: "Old"}, "title": {Expect: "Zanu", To: ""},
	}}}
	if !reflect.DeepEqual(tool.edits, want) {
		t.Fatalf("edits = %+v, want %+v", tool.edits, want)
	}
	undone := map[string]bool{}
	for _, one := range writes(t, fixture) {
		undone[one.Field] = one.UndoneAt != 0
	}
	if want := (map[string]bool{"album": true, "cover": true, "title": false}); !reflect.DeepEqual(undone, want) {
		t.Errorf("undone = %v, want %v", undone, want)
	}
	runs, err := log.Runs(t.Context(), []int64{1}, 0, 10)
	if err != nil || len(runs) != 1 || runs[0].Undone != 2 || runs[0].Fields != 3 {
		t.Errorf("runs = %+v, %v; want 2 of 3 undone", runs, err)
	}

	// Writing again takes what was undone, never the picture, which the log cannot give back.
	tool = &restoringTagger{}
	restore(t, fixture, tool, music.TagRestorePayload{RunID: "run", RootFolderID: 1, Redo: true})
	if want := []mediatool.TagEdit{{Path: logged, Change: map[string]mediatool.TagChange{"album": {Expect: "Old", To: "New"}}}}; !reflect.DeepEqual(tool.edits, want) {
		t.Errorf("redo = %+v, want %+v", tool.edits, want)
	}
}

// A fix asked for by a person fills one file under the finding's batch and takes exactly that back.
func TestFillFile_WritesTheEmptyFieldsOfOneFileAndRestoresThem(t *testing.T) {
	fixture, tool := logFixture(t, music.TagOptions{})
	files, err := library.NewTagWriteback(fixture.opened).Candidates(t.Context(), library.TagProviders{Work: music.ProviderReleaseGroup, Edition: "musicbrainz:release"}, []int64{1}, 0, 5)
	if err != nil || len(files) != 1 {
		t.Fatalf("candidates = %+v %v", files, err)
	}
	object := files[0].MediaObjectID
	job := fixture.jobWith(tool)
	if result, err := job.FillFile(t.Context(), "batch", 1, object); err != nil || result != music.FillRecent || len(tool.edits) != 0 {
		t.Fatalf("a file written minutes ago = %q %v", result, err)
	}
	fixture.clock.Advance(time.Hour)
	if result, err := job.FillFile(t.Context(), "batch", 2, object); err != nil || result != music.FillReadOnly {
		t.Fatalf("a root the writer does not touch = %q %v", result, err)
	}
	if result, err := job.FillFile(t.Context(), "batch", 1, object-1); err != nil || result != music.FillNothing {
		t.Fatalf("an id that is no file must not fill the next one = %q %v", result, err)
	}
	if result, err := job.FillFile(t.Context(), "batch", 1, object); err != nil || result != music.FillDone {
		t.Fatalf("FillFile = %q %v", result, err)
	}
	if len(tool.edits) != 1 || len(tool.edits[0].Set) != 0 || tool.edits[0].Fill["album"] == "" {
		t.Fatalf("edits = %+v, want only a fill", tool.edits)
	}
	runs, err := library.NewTagLog(fixture.opened).Runs(t.Context(), []int64{1}, 0, 10)
	if err != nil || len(runs) != 1 || runs[0].Kind != library.TagRunFix || runs[0].RunID != "batch" {
		t.Fatalf("runs = %+v %v", runs, err)
	}
	restored, err := job.RestoreFill(t.Context(), "batch", 1, object)
	if err != nil || !restored || tool.edits[1].Change["album"].To != "" || tool.edits[1].Change["album"].Expect == "" {
		t.Fatalf("restore = %t %v, edits %+v", restored, err, tool.edits)
	}
	if again, err := job.RestoreFill(t.Context(), "batch", 1, object); err != nil || again {
		t.Errorf("restored twice: %t %v", again, err)
	}
}
