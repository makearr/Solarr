package library_test

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

// A rename lists each primary file on the root with the parts of the library it covers: a double episode's two parts
// together, another library's coverage left out, a work filter honoured.
func TestRenameFilesOnRoot_ListsEachFileWithItsParts(t *testing.T) {
	opened, _ := newLibrary(t)
	write := sampleSeries()
	write.Parts = []library.SeriesPartWrite{{MediaRef: "s01:e01", SortKey: "a"}, {MediaRef: "s01:e02", SortKey: "b"}, {MediaRef: "s01:e03", SortKey: "c"}}
	series := library.NewSeries(opened)
	result, err := series.Upsert(t.Context(), seriesAt, write)
	if err != nil {
		t.Fatal(err)
	}
	desired := library.NewDesired(opened)
	if _, err := desired.EnsureSeasonItem(t.Context(), library.SeasonRequest{WorkID: result.WorkID, MediaRef: "s01", CategoryID: 1, ProfileID: 1, Monitored: true}); err != nil {
		t.Fatal(err)
	}
	physical := library.NewPhysical(opened)
	registered, err := physical.RegisterBatch(t.Context(), 1, []library.PhysicalFile{
		{RelPath: "Show/S01E01-E02.mkv", SizeBytes: 5, QuickHash: "a", FirstSeenAt: seriesAt},
		{RelPath: "Show/S01E03.mkv", SizeBytes: 7, QuickHash: "b", FirstSeenAt: seriesAt},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := series.AttachFiles(t.Context(), seriesAt, result.WorkID, 1, []library.SeriesFileLink{
		{MediaObjectID: registered[0].MediaObjectID, Parts: []library.PartKey{{MediaRef: "s01:e01"}, {MediaRef: "s01:e02"}}},
		{MediaObjectID: registered[1].MediaObjectID, Parts: []library.PartKey{{MediaRef: "s01:e03"}}},
	}); err != nil {
		t.Fatal(err)
	}

	got, err := physical.RenameFilesOnRoot(t.Context(), 1, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := []library.RenameFile{
		{FileOnRoot: library.FileOnRoot{MediaObjectID: registered[0].MediaObjectID, RelPath: "Show/S01E01-E02.mkv", SizeBytes: 5},
			Works: []library.RenameWork{{WorkID: result.WorkID, MediaRefs: []string{"s01:e01", "s01:e02"}}}},
		{FileOnRoot: library.FileOnRoot{MediaObjectID: registered[1].MediaObjectID, RelPath: "Show/S01E03.mkv", SizeBytes: 7},
			Works: []library.RenameWork{{WorkID: result.WorkID, MediaRefs: []string{"s01:e03"}}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("files = %+v\nwant %+v", got, want)
	}
	if other, err := physical.RenameFilesOnRoot(t.Context(), 2, 1, 0); err != nil || len(other) != 0 {
		t.Errorf("another library's rename = %+v, %v; want none of these", other, err)
	}
	if none, err := physical.RenameFilesOnRoot(t.Context(), 1, 1, result.WorkID+1); err != nil || len(none) != 0 {
		t.Errorf("another work's rename = %+v, %v; want none", none, err)
	}
}

// A shared file's further path is listed as a file of the work that owns it, and the primary no longer lists that work.
func TestRenameFilesOnRoot_ASharedFilesFurtherPathBelongsToItsOwnerWork(t *testing.T) {
	opened, _ := newLibrary(t)
	series := library.NewSeries(opened)
	desired := library.NewDesired(opened)
	seed := func(title, tvdb string) int64 {
		write := sampleSeries()
		write.Work.CanonicalTitle, write.Work.SortTitle = title, title
		write.IDs = []library.ExternalIDWrite{{Provider: "tvdb", ExternalID: tvdb}}
		write.Parts = []library.SeriesPartWrite{{MediaRef: "s01:e01", SortKey: "a"}}
		result, err := series.Upsert(t.Context(), seriesAt, write)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := desired.EnsureSeasonItem(t.Context(), library.SeasonRequest{WorkID: result.WorkID, MediaRef: "s01", CategoryID: 1, ProfileID: 1, Monitored: true}); err != nil {
			t.Fatal(err)
		}
		return result.WorkID
	}
	first, second := seed("First Show", "1"), seed("Second Show", "2")
	physical := library.NewPhysical(opened)
	registered, err := physical.RegisterBatch(t.Context(), 1, []library.PhysicalFile{{RelPath: "First Show/x.mkv", SizeBytes: 5, QuickHash: "a", FirstSeenAt: seriesAt}})
	if err != nil {
		t.Fatal(err)
	}
	object := registered[0].MediaObjectID
	for _, work := range []int64{first, second} {
		if _, err := series.AttachFiles(t.Context(), seriesAt, work, 1, []library.SeriesFileLink{{MediaObjectID: object, Parts: []library.PartKey{{MediaRef: "s01:e01"}}}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := library.NewObjectLinks(opened).AddLinkedPath(t.Context(), object, 1, "Second Show/x.mkv", library.LinkHardlink, second); err != nil {
		t.Fatal(err)
	}

	primary, err := physical.RenameFilesOnRoot(t.Context(), 1, 1, 0)
	if err != nil || len(primary) != 1 || len(primary[0].Works) != 1 || primary[0].Works[0].WorkID != first {
		t.Fatalf("primary = %+v, %v; want the file with only the first work", primary, err)
	}
	further, err := physical.RenameLinkedFilesOnRoot(t.Context(), 1, 1, 0)
	if err != nil || len(further) != 1 || further[0].RelPath != "Second Show/x.mkv" || len(further[0].Works) != 1 || further[0].Works[0].WorkID != second {
		t.Fatalf("further = %+v, %v; want the second path under the second work", further, err)
	}
	if none, err := physical.RenameLinkedFilesOnRoot(t.Context(), 1, 1, first); err != nil || len(none) != 0 {
		t.Errorf("the first work's further paths = %+v, %v; want none", none, err)
	}
}
