package library_test

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/platform/pathmatch"
)

// The samples are spread from the first file to the last, and a root that holds nothing has none.
func TestSampleFilesForRoot(t *testing.T) {
	opened, _ := newLibrary(t)
	physical := library.NewPhysical(opened)
	var files []library.PhysicalFile
	for i := range 10 {
		files = append(files, library.PhysicalFile{RelPath: fmt.Sprintf("%d.flac", i), SizeBytes: int64(100 + i), QuickHash: fmt.Sprintf("h%d", i), FirstSeenAt: firstSeen})
	}
	if _, err := physical.RegisterBatch(t.Context(), 1, files); err != nil {
		t.Fatal(err)
	}
	got, err := physical.SampleFilesForRoot(t.Context(), 1, 4)
	if err != nil {
		t.Fatal(err)
	}
	var want []pathmatch.Sample
	for _, i := range []int{0, 3, 6, 9} {
		want = append(want, pathmatch.Sample{RelPath: fmt.Sprintf("%d.flac", i), SizeBytes: int64(100 + i), QuickHash: fmt.Sprintf("h%d", i)})
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("samples = %+v, want %+v", got, want)
	}
	if few, err := physical.SampleFilesForRoot(t.Context(), 1, 20); err != nil || len(few) != 10 {
		t.Errorf("fewer files than asked = %d %v, want each once", len(few), err)
	}
	if none, err := physical.SampleFilesForRoot(t.Context(), 2, 4); err != nil || len(none) != 0 {
		t.Errorf("an empty root = %+v %v", none, err)
	}
}
