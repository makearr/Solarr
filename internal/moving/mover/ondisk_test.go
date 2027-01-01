package mover_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// told keeps what a journal is told and says whether the destination was free when it was.
type told struct {
	fsys  fsx.FS
	lines []string
	fails error
}

func (j *told) Intend(_ context.Context, _, destAbs string, _ int64) error {
	if _, err := j.fsys.Lstat(destAbs); err == nil {
		j.lines = append(j.lines, "intend over a file")
	}
	j.lines = append(j.lines, "intend "+destAbs)
	return j.fails
}

func (j *told) Withdraw(_ context.Context, destAbs string) error {
	j.lines = append(j.lines, "withdraw "+destAbs)
	return nil
}

func TestPlaceOneOnDisk_TellsTheJournalBeforeAFileArrives(t *testing.T) {
	for name, test := range map[string]struct {
		held   bool
		method mover.PlaceMethod
		fails  error
		placed bool
		want   []string
	}{
		"placed":                     {method: mover.PlaceCopy, placed: true, want: []string{"intend /library/b"}},
		"not placeable":              {method: mover.PlaceHardlink, want: []string{"intend /library/b", "withdraw /library/b"}},
		"a file is there":            {held: true, method: mover.PlaceCopy, placed: true},
		"the journal cannot be kept": {method: mover.PlaceCopy, fails: errors.New("disk full"), want: []string{"intend /library/b"}},
	} {
		t.Run(name, func(t *testing.T) {
			fsys := fsx.NewMem(clock.NewFakeAtEpoch())
			fsys.SetHardlinkSupported(false)
			files := []string{"/a"}
			if test.held {
				files = append(files, "/library/b")
			}
			if err := fsys.MkdirAll("/library", 0o755); err != nil {
				t.Fatal(err)
			}
			for _, file := range files {
				writer, err := fsys.Create(file)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := writer.Write([]byte("bytes")); err != nil {
					t.Fatal(err)
				}
				if err := writer.Close(); err != nil {
					t.Fatal(err)
				}
			}
			journal := &told{fsys: fsys, fails: test.fails}
			_, err := mover.PlaceOneOnDisk(mover.WithJournal(t.Context(), journal), fsys, "/a", "/library/b", 5, []mover.PlaceMethod{test.method})
			if wantErr := test.held || !test.placed; (err != nil) != wantErr {
				t.Errorf("err = %v, want one: %v", err, wantErr)
			}
			if !reflect.DeepEqual(journal.lines, test.want) {
				t.Errorf("journal was told %q, want %q", journal.lines, test.want)
			}
			if _, err := fsys.Stat("/library/b"); (err == nil) != test.placed {
				t.Errorf("destination: %v, want it there: %v", err, test.placed)
			}
		})
	}
}
