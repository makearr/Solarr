package music_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// retagTool reads one title per file and answers a replace as a change from "old".
type retagTool struct {
	mediatool.Tool
	written []mediatool.TagEdit
}

func (*retagTool) ReadTags(_ context.Context, paths []string) ([]mediatool.Probe, error) {
	out := make([]mediatool.Probe, len(paths))
	for i := range paths {
		out[i] = mediatool.Probe{Tags: mediatool.Tags{"title": "Zanu", "tracknumber": "1"}}
	}
	return out, nil
}

func (r *retagTool) WriteTags(_ context.Context, edits []mediatool.TagEdit) ([]mediatool.TagResult, error) {
	results := make([]mediatool.TagResult, len(edits))
	for i, edit := range edits {
		results[i].Before, results[i].After = mediatool.Tags{}, mediatool.Tags{}
		if !edit.Dry {
			r.written = append(r.written, edit)
		}
		for key, value := range edit.Replace {
			if value != "" {
				results[i].Changed, results[i].Before[key], results[i].After[key] = append(results[i].Changed, key), "old", value
			}
		}
		for key, change := range edit.Change {
			results[i].Changed, results[i].Before[key], results[i].After[key] = append(results[i].Changed, key), change.Expect, change.To
		}
	}
	return results, nil
}

func (*retagTool) AudioStreamMD5(context.Context, string) (string, error) { return "same", nil }

type retagSources struct{}

func (retagSources) Releases(context.Context, musicbrainz.Priority, string) ([]musicbrainz.Release, error) {
	return []musicbrainz.Release{{MBID: "rel-2", Media: []musicbrainz.Medium{{Position: 1, Tracks: []musicbrainz.Track{{Position: 1, Title: "Zanu"}}}}}}, nil
}

type retagWorks struct{}

func (retagWorks) WorkExternalID(context.Context, int64, string) (string, bool, error) {
	return "rg-1", true, nil
}

// A preview writes nothing, and the job writes a file only while it is still what was previewed.
func TestRetag_WritesThePreviewedChangesAndNothingThatMovedSince(t *testing.T) {
	fixture := newTagWritebackJob(t, music.TagRoot{ID: 1, Path: "/music"})
	identifyFile(t, fixture.opened, "Heka/Zanuvode/01.m4a", "rg-1", "rel-1")
	putFile(t, fixture.fs, logged, "audio")
	fixture.clock.Advance(time.Hour)
	tool := &retagTool{}
	retagger := music.Retagger{Writer: fixture.jobWith(tool), Source: retagSources{}, Works: retagWorks{}}
	workID, found, err := library.NewIdentity(fixture.opened).WorkByExternalID(t.Context(), music.ProviderReleaseGroup, "rg-1")
	if err != nil || !found {
		t.Fatalf("work: %v %v", found, err)
	}
	preview := func() []music.RetagFile {
		files, err := retagger.Preview(t.Context(), workID, "rel-2", []int64{1})
		if err != nil || len(files) != 1 {
			t.Fatalf("preview: %+v %v", files, err)
		}
		return files
	}
	first := preview()[0]
	if first.Skip != "" || len(first.Changes) != 3 || first.Token == "" || len(tool.written) != 0 {
		t.Fatalf("preview = %+v, wrote %+v", first, tool.written)
	}
	if hidden, err := retagger.Preview(t.Context(), workID, "rel-2", []int64{2}); err != nil || len(hidden) != 0 {
		t.Fatalf("another root's files = %+v (%v), want none", hidden, err)
	}
	apply := func(token string) {
		payload, _ := json.Marshal(music.TagRetagPayload{WorkID: workID, ReleaseMBID: "rel-2",
			Files: []music.RetagChoice{{MediaObjectID: first.MediaObjectID, RootFolderID: 1, Token: token}}})
		if err := (music.TagRetagJob{Retagger: retagger}).Run(t.Context(), jobs.Job{Payload: payload}); err != nil {
			t.Fatal(err)
		}
	}
	if err := fixture.fs.Chmod(logged, 0o444); err != nil {
		t.Fatal(err)
	}
	if held := preview()[0]; held.Skip != music.RetagReadOnly || len(held.Changes) != 0 {
		t.Fatalf("a read-only file = %+v, want it listed and left", held)
	}
	if err := fixture.fs.Chmod(logged, 0o644); err != nil {
		t.Fatal(err)
	}
	putFile(t, fixture.fs, logged, "audio changed by somebody")
	apply(first.Token)
	if len(tool.written) != 0 {
		t.Fatalf("wrote %+v over a file that changed since the preview", tool.written)
	}
	now := preview()[0]
	apply(now.Token)
	if len(tool.written) != 1 || tool.written[0].Change["musicbrainz_albumid"] != (mediatool.TagChange{Expect: "old", To: "rel-2"}) || len(tool.written[0].Replace) != 0 {
		t.Fatalf("written = %+v, want the previewed values guarded by what the file said", tool.written)
	}
	log := library.NewTagLog(fixture.opened)
	runs, err := log.Runs(t.Context(), []int64{1}, 0, 10)
	if err != nil || len(runs) != 1 || runs[0].Kind != library.TagRunRetag {
		t.Fatalf("runs = %+v (%v), want one retag", runs, err)
	}
	history, err := log.History(t.Context(), now.TaggedFile)
	wrote, _ := history.Wrote(now.MediaObjectID, "same")
	if err != nil || wrote["musicbrainz_albumid"] == "rel-2" || wrote["musicbrainz_albumid"] == "" {
		t.Errorf("wrote = %v (%v), want the retagged field pinned against the automatic writer", wrote, err)
	}
}
