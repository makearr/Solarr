package library_test

import (
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/origin"
)

func TestRecycleBinList_NamesWhoRecycledEachEntry(t *testing.T) {
	opened, _ := newLibrary(t)
	fake := clock.NewFakeAtEpoch()
	fsys := fsx.NewMem(fake)
	bin := library.NewRecycleBin(opened, fsys, fake)
	for _, name := range []string{"one", "two"} {
		putTestFile(t, fsys, "/media/root/"+name, []byte("x"))
		ctx := t.Context()
		if name == "two" {
			ctx = origin.With(ctx, "job library.cleanup")
		}
		if _, err := bin.Put(ctx, library.PutRequest{RootPath: "/media/root", OriginalPath: "/media/root/" + name, Reason: library.ReasonJunk, Retain: time.Hour}); err != nil {
			t.Fatal(err)
		}
		fake.Advance(time.Second)
	}
	entries, _, _, err := bin.List(t.Context())
	if err != nil || len(entries) != 2 || entries[0].Actor != "job library.cleanup" || entries[1].Actor != "" {
		t.Fatalf("entries = %+v, %v", entries, err)
	}
}
