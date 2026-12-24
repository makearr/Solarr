package mediatool_test

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// The log that undo reads is what the helper reports, and a value that moved since is nobody's to overwrite.
func TestWriteTags_ReportsWhatItReplacedAndLeavesWhatMoved(t *testing.T) {
	requireTagger(t)
	for _, format := range [][2]string{{"flac", "flac"}, {"mp3", "libmp3lame"}, {"m4a", "aac"}, {"ogg", "libvorbis"}, {"opus", "libopus"}, {"aiff", "pcm_s16be"}} {
		t.Run(format[0], func(t *testing.T) {
			directory := t.TempDir()
			path := tone(t, directory, format[0], format[1])
			picture := cover(t, directory, "cover", 100)
			tool := mediatool.New(nil, 1)
			write := func(edit mediatool.TagEdit) mediatool.TagResult {
				edit.Path = path
				results, err := tool.WriteTags(t.Context(), []mediatool.TagEdit{edit})
				if err != nil || len(results) != 1 || results[0].Err != nil {
					t.Fatalf("WriteTags: %v %v", err, results)
				}
				return results[0]
			}
			frames := func() map[string][]string { return readFrames(t, path) }
			start := frames()

			filled := write(mediatool.TagEdit{Fill: mediatool.Tags{"album": "Heka", "title": "Zanu"}, Cover: picture})
			if want := (mediatool.Tags{"album": "", "title": ""}); !reflect.DeepEqual(filled.Before, want) {
				t.Errorf("before = %v, want %v", filled.Before, want)
			}
			if want := (mediatool.Tags{"album": "Heka", "title": "Zanu"}); !reflect.DeepEqual(filled.After, want) || filled.CoverSHA == "" {
				t.Errorf("after = %v, sha %q, want %v", filled.After, filled.CoverSHA, want)
			}

			// Undo: the album moved since, so it stays; the title and the picture go back.
			write(mediatool.TagEdit{Set: mediatool.Tags{"album": "Other"}})
			undone := write(mediatool.TagEdit{Uncover: filled.CoverSHA, Change: map[string]mediatool.TagChange{
				"album": {Expect: "Heka"}, "title": {Expect: "Zanu"},
			}})
			if !reflect.DeepEqual(undone.Held, []string{"album"}) {
				t.Errorf("held = %v, want the album", undone.Held)
			}
			write(mediatool.TagEdit{Change: map[string]mediatool.TagChange{"album": {Expect: "Other"}}})
			if got := frames(); !reflect.DeepEqual(got, start) {
				t.Errorf("after undoing = %v, want as at the start %v", got, start)
			}

			// What was written once and removed by somebody is not written again, and nor is a value they changed.
			write(mediatool.TagEdit{Set: mediatool.Tags{"genre": "Rock"}})
			again := write(mediatool.TagEdit{
				Fill: mediatool.Tags{"album": "Heka"}, Set: mediatool.Tags{"genre": "Jazz"}, Wrote: mediatool.Tags{"album": "Heka", "genre": "Pop"},
			})
			if len(again.Changed) != 0 || len(again.Held) != 2 {
				t.Errorf("changed %v, held %v, want both left alone", again.Changed, again.Held)
			}
			own := write(mediatool.TagEdit{Set: mediatool.Tags{"genre": "Jazz"}, Wrote: mediatool.Tags{"genre": "Rock"}})
			if !reflect.DeepEqual(own.Changed, []string{"genre"}) {
				t.Errorf("changed %v, want the genre still as it was written to take the new value", own.Changed)
			}
		})
	}
}

// A retag preview must save nothing, and its totals must land where each format keeps them.
func TestWriteTags_ReplacesWithTotalsAndADryRunSavesNothing(t *testing.T) {
	requireTagger(t)
	for _, format := range [][2]string{{"flac", "flac"}, {"mp3", "libmp3lame"}, {"m4a", "aac"}} {
		t.Run(format[0], func(t *testing.T) {
			path := tone(t, t.TempDir(), format[0], format[1])
			tool := mediatool.New(nil, 1)
			write := func(edit mediatool.TagEdit) mediatool.TagResult {
				edit.Path = path
				results, err := tool.WriteTags(t.Context(), []mediatool.TagEdit{edit})
				if err != nil || len(results) != 1 || results[0].Err != nil {
					t.Fatalf("WriteTags: %v %v", err, results)
				}
				return results[0]
			}
			write(mediatool.TagEdit{Set: mediatool.Tags{"tracknumber": "3", "date": "2018-10-05"}})
			start := readFrames(t, path)
			values := mediatool.Tags{"tracknumber": "3/12", "date": "2018", "label": "Vodu", "barcode": "0012", "catalognumber": ""}
			dry := write(mediatool.TagEdit{Replace: values, Dry: true})
			if got := readFrames(t, path); !reflect.DeepEqual(got, start) {
				t.Fatalf("a dry run saved: %v", got)
			}
			if _, asked := dry.After["date"]; asked || dry.After["label"] != "Vodu" || dry.After["barcode"] != "0012" || len(dry.Changed) == 0 {
				t.Errorf("dry = %+v, want the total, label and barcode and the fuller date kept", dry)
			}
			written := write(mediatool.TagEdit{Replace: values})
			if !reflect.DeepEqual(written.After, dry.After) {
				t.Errorf("written %v, previewed %v", written.After, dry.After)
			}
			if again := write(mediatool.TagEdit{Replace: values, Dry: true}); len(again.Changed) != 0 {
				t.Errorf("after writing it still wants %v", again.Changed)
			}
		})
	}
}
