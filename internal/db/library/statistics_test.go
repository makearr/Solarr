package library_test

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// statFigure is one measured figure as one library sees it.
type statFigure struct {
	Key   string
	Value float64
	Count int64
}

// figuresOf measures library.db and answers one metric's figures for one library.
func figuresOf(t *testing.T, statistics library.Statistics, roots map[int64]int64, now int64, metric string, categoryID int64) []statFigure {
	t.Helper()
	rows, err := statistics.Figures(t.Context(), roots, now)
	if err != nil {
		t.Fatalf("Figures: %v", err)
	}
	prefix := fmt.Sprintf("%d|", categoryID)
	var figures []statFigure
	for _, row := range rows {
		if row.Metric == metric && strings.HasPrefix(row.Dimension, prefix) {
			figures = append(figures, statFigure{strings.TrimPrefix(row.Dimension, prefix), row.Value, row.Count})
		}
	}
	return figures
}

// Each figure is filed under its own library.
func TestStatistics_FiguresArePerLibrary(t *testing.T) {
	opened, _ := newLibrary(t)
	statistics := library.NewStatistics(opened)
	work := createWork(t, opened, "music", "Album")
	createDesired(t, opened, work.ID, "SET", 10)
	other := createWork(t, opened, "music", "Elsewhere")
	createDesiredInCategory(t, opened, other.ID, 2)

	if got := figuresOf(t, statistics, map[int64]int64{}, 5_000, library.StatAlbumsByState, 1); !reflect.DeepEqual(got, []statFigure{{"MISSING", 1, 1}}) {
		t.Fatalf("library 1 albums = %+v, want one MISSING", got)
	}
	if got := figuresOf(t, statistics, map[int64]int64{}, 5_000, library.StatAlbumsByState, 3); len(got) != 0 {
		t.Errorf("a library with nothing got %+v", got)
	}
}

// An artist with an album held is listed with the release groups held, what their discography is compared against.
func TestStatistics_ArtistsHeldWithTheirReleaseGroups(t *testing.T) {
	opened, _ := newLibrary(t)
	statistics := library.NewStatistics(opened)
	people := library.NewPeople(opened)
	physical := library.NewPhysical(opened)

	var held []library.ArtistHeld
	for index, name := range []string{"Few Missing", "Many Missing", "Complete"} {
		person := resolvePersonNamed(t, people, "mbid-"+name, name)
		work := createWork(t, opened, "music", name+" Album")
		createDesired(t, opened, work.ID, "SET", 10)
		if err := people.AddLeadCredit(t.Context(), work.ID, person, "artist"); err != nil {
			t.Fatal(err)
		}
		registered, err := physical.RegisterBatch(t.Context(), 1, []library.PhysicalFile{
			{RelPath: name + "/01.flac", SizeBytes: 1, QuickHash: "h" + name, FirstSeenAt: time.Unix(1, 0)},
		})
		if err != nil {
			t.Fatal(err)
		}
		write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
			if err := q.LinkWorkFile(ctx, librarydb.LinkWorkFileParams{WorkID: work.ID, MediaObjectID: registered[0].MediaObjectID, FirstSeenAt: 1}); err != nil {
				return err
			}
			return q.LinkWorkExternalID(ctx, librarydb.LinkWorkExternalIDParams{
				Provider: "musicbrainz:release-group", ExternalID: "rg-" + name, WorkID: work.ID, Confidence: 1, FirstSeenAt: 1,
			})
		})
		_ = index
	}
	artists, err := statistics.ArtistsHeld(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	held = artists
	if len(held) != 3 || held[0].ArtistMBID != "mbid-Few Missing" || len(held[0].ReleaseGroups) != 1 || held[0].ReleaseGroups[0] != "rg-Few Missing" {
		t.Fatalf("artists held = %+v, want three, each holding its one release group", held)
	}
}

// Growth is the files first seen per month, summed over a library's roots.
func TestStatistics_GrowthByMonth(t *testing.T) {
	opened, _ := newLibrary(t)
	statistics := library.NewStatistics(opened)
	const september, october = 1_788_220_800, 1_790_812_800 // 2026-09-01, 2026-10-01
	write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
		for index, file := range []struct{ root, seen, size int64 }{
			{1, september, 100}, {1, september + 86_400, 50}, {2, october, 10}, {3, october, 7},
		} {
			object, err := q.CreateMediaObject(ctx, librarydb.CreateMediaObjectParams{
				SizeBytes: file.size, QuickHash: fmt.Sprintf("h%d", index), FirstSeenAt: file.seen,
			})
			if err != nil {
				return err
			}
			if _, err := q.AddLibraryPath(ctx, librarydb.AddLibraryPathParams{
				MediaObjectID: object, RootFolderID: file.root, RelPath: fmt.Sprintf("f%d.flac", index), LinkKind: "primary", IsPrimary: 1, CreatedAt: 1,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	now := int64(9_000_100)
	roots := map[int64]int64{1: 1, 2: 1, 3: 2}
	growth := figuresOf(t, statistics, roots, now, library.StatGrowthByMonth, 1)
	got := map[string][2]float64{}
	for _, figure := range growth {
		got[figure.Key] = [2]float64{figure.Value, float64(figure.Count)}
	}
	if want := (map[string][2]float64{"2026-09": {150, 2}, "2026-10": {10, 1}}); !reflect.DeepEqual(got, want) {
		t.Errorf("library 1 growth = %v, want %v (library 2's file left out)", got, want)
	}
}

// Each library keeps its own 20 biggest works, whatever the works of another library weigh.
func TestStatistics_BiggestWorksAreSixPerLibrary(t *testing.T) {
	opened, _ := newLibrary(t)
	statistics := library.NewStatistics(opened)
	for index := range 22 {
		work := createWork(t, opened, "music", fmt.Sprintf("Album %02d", index))
		item := createDesiredInCategory(t, opened, work.ID, 1)
		object := createObject(t, opened, fmt.Sprintf("a%d", index), int64(100+index))
		addPath(t, opened, object.ID, 1, fmt.Sprintf("a%d", index))
		attach(t, opened, item.ID, object.ID, "primary", "")
	}
	for index := range 25 {
		work := createWork(t, opened, "tv", fmt.Sprintf("Series %02d", index))
		item := createDesiredInCategory(t, opened, work.ID, 2)
		object := createObject(t, opened, fmt.Sprintf("s%d", index), int64(1_000_000+index))
		addPath(t, opened, object.ID, 2, fmt.Sprintf("s%d", index))
		attach(t, opened, item.ID, object.ID, "primary", "")
	}
	for category, biggest := range map[int64]int64{1: 121, 2: 1_000_024} {
		got := figuresOf(t, statistics, map[int64]int64{}, 5_000, library.StatSeriesSize, category)
		largest := int64(0)
		for _, figure := range got {
			largest = max(largest, int64(figure.Value))
		}
		if len(got) != 6 || largest != biggest {
			t.Errorf("library %d: %d works, the largest %d; want 6 with %d", category, len(got), largest, biggest)
		}
	}
}

// The items searched most and still missing are listed per library, most first; one searched once is not.
func TestStatistics_MostSearchedStillMissing(t *testing.T) {
	opened, _ := newLibrary(t)
	statistics, desired := library.NewStatistics(opened), library.NewDesired(opened)
	searched := func(title string, times int) int64 {
		t.Helper()
		work := createWork(t, opened, "music", title)
		item := createDesired(t, opened, work.ID, "SET", 10)
		for at := range times {
			if err := desired.RecordSearched(t.Context(), item.ID, int64(1_000+at)); err != nil {
				t.Fatal(err)
			}
		}
		return work.ID
	}
	often := searched("Often", 5)
	searched("Once", 1)
	twice := searched("Twice", 2)
	got := figuresOf(t, statistics, map[int64]int64{}, 5_000, library.StatMostSearched, 1)
	want := []statFigure{
		{library.MostSearchedKey(often, "", "", "Often"), 5, 1_004},
		{library.MostSearchedKey(twice, "", "", "Twice"), 2, 1_001},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("most searched = %+v, want %+v", got, want)
	}
}

// Files of any media type are counted by size bucket in the library whose root holds them.
func TestStatistics_FilesBySizeBucket(t *testing.T) {
	opened, _ := newLibrary(t)
	statistics := library.NewStatistics(opened)
	write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
		for index, file := range []struct{ root, size int64 }{
			{1, 5 << 20}, {1, 50 << 20}, {1, 60 << 20}, {1, 2 << 30}, {1, 9 << 30}, {2, 5 << 20},
		} {
			object, err := q.CreateMediaObject(ctx, librarydb.CreateMediaObjectParams{SizeBytes: file.size, QuickHash: fmt.Sprintf("s%d", index), FirstSeenAt: 1})
			if err != nil {
				return err
			}
			if _, err := q.AddLibraryPath(ctx, librarydb.AddLibraryPathParams{
				MediaObjectID: object, RootFolderID: file.root, RelPath: fmt.Sprintf("f%d.bin", index), LinkKind: "primary", IsPrimary: 1, CreatedAt: 1,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	got := map[string]int64{}
	for _, figure := range figuresOf(t, statistics, map[int64]int64{1: 1, 2: 2}, 9_000, library.StatFilesBySize, 1) {
		got[figure.Key] = figure.Count
	}
	if want := (map[string]int64{"under_10_mb": 1, "10_to_100_mb": 2, "1_to_5_gb": 1, "over_5_gb": 1}); !reflect.DeepEqual(got, want) {
		t.Errorf("buckets = %v, want %v", got, want)
	}
}

// Audio files are judged against a target size too: the rates cover every primary file, whatever its kind.
func TestFileRates_CoverAudioFilesToo(t *testing.T) {
	opened, _ := newLibrary(t)
	work := createWork(t, opened, "music", "Album")
	item := createDesiredInCategory(t, opened, work.ID, 1)
	object := readBack(t, opened, librarydb.CreateMediaObjectParams{
		SizeBytes: 4_000_000, QuickHash: "audio", FirstSeenAt: 1, Kind: sql.NullString{String: "audio", Valid: true},
		DurationMs: sql.NullInt64{Int64: 240_000, Valid: true}, OverallBitrate: sql.NullInt64{Int64: 256_000, Valid: true},
	})
	attach(t, opened, item.ID, object.ID, "primary", "")

	rates, err := library.NewWorks(opened).FileRates(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	want := []library.FileRate{{MediaObjectID: object.ID, WorkID: work.ID, Title: "Album", SizeBytes: 4_000_000, DurationMs: 240_000, OverallBitrate: 256_000}}
	if !reflect.DeepEqual(rates, want) {
		t.Errorf("rates = %+v, want %+v", rates, want)
	}
}

// A series written with a description, an author and further ids keeps them, and a later write with the show's feed found fills them in.
func TestSeriesFranchise_KeepsTheShowsDescriptionAuthorAndIDs(t *testing.T) {
	opened, _ := newLibrary(t)
	write := func(franchise library.SeriesFranchiseWrite) library.SeriesResult {
		result, err := library.NewSeries(opened).Upsert(t.Context(), clock.NewFakeAtEpoch().Now(), library.SeriesWrite{
			Work: library.WorkIdentity{MediaType: "audiobook", CanonicalTitle: "The First Wick", SortTitle: "first wick"},
			IDs:  []library.ExternalIDWrite{{Provider: "podcast:audiobook", ExternalID: "the lantern hour|the first wick|2023-02-28"}}, Franchise: &franchise, Force: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	write(library.SeriesFranchiseWrite{Provider: "book:series", ExternalID: "the lantern hour", Name: "The Lantern Hour"})
	var collection int64
	if err := opened.Read().QueryRowContext(t.Context(), `SELECT id FROM collection WHERE name = 'The Lantern Hour'`).Scan(&collection); err != nil {
		t.Fatal(err)
	}
	before, err := library.NewFranchises(opened).Get(t.Context(), collection)
	if err != nil || before.Description != "" || before.Author != "" {
		t.Fatalf("before the feed: %+v (%v), want no description", before, err)
	}
	write(library.SeriesFranchiseWrite{
		Provider: "book:series", ExternalID: "the lantern hour", Name: "The Lantern Hour", PosterURL: "https://img.example/a.jpg",
		Description: "Stories told by lamplight.", Author: "Mara Quell",
		ExtraIDs: []library.ExternalIDWrite{{Provider: "podcast:show", ExternalID: "42"}, {Provider: "podcast:feed", ExternalID: "https://feeds.example/lantern"}},
	})
	after, err := library.NewFranchises(opened).Get(t.Context(), collection)
	if err != nil {
		t.Fatal(err)
	}
	wantIDs := []string{"book:series:the lantern hour", "podcast:feed:https://feeds.example/lantern", "podcast:show:42"}
	slices.Sort(after.ExternalIDs)
	if after.Description != "Stories told by lamplight." || after.Author != "Mara Quell" || after.PosterURL != "https://img.example/a.jpg" || !slices.Equal(after.ExternalIDs, wantIDs) {
		t.Errorf("series = description %q author %q poster %q ids %v, want the show's facts and ids %v", after.Description, after.Author, after.PosterURL, after.ExternalIDs, wantIDs)
	}
}

// A file gone from disk is held by nothing, and a file on two paths is one file.
func TestStatistics_CountOnlyTheFilesThatAreThere(t *testing.T) {
	opened, _ := newLibrary(t)
	statistics := library.NewStatistics(opened).WithGaps([]library.GapRule{{MediaType: "tv", SpecialsPattern: "s00%"}})
	work := createWork(t, opened, "tv", "Example Show")
	item := createDesiredInCategory(t, opened, work.ID, 1)
	write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
		for index, optional := range []int64{0, 0, 1} {
			ref := fmt.Sprintf("s01:e0%d", index+1)
			if _, err := q.CreateWorkPart(ctx, librarydb.CreateWorkPartParams{
				WorkID: work.ID, MediaRef: ref, SortKey: ref, Date: sql.NullString{String: "1970-01-01", Valid: true}, Monitored: 1, Optional: optional,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	held, lost := createObject(t, opened, "held", 5<<20), createObject(t, opened, "lost", 7<<20)
	attach(t, opened, item.ID, held.ID, "primary", "s01:e01")
	attach(t, opened, item.ID, lost.ID, "primary", "s01:e02")
	addPath(t, opened, held.ID, 1, "e01.mkv")
	gone := addPath(t, opened, lost.ID, 1, "e02.mkv")
	write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
		if _, err := q.AddLibraryPath(ctx, librarydb.AddLibraryPathParams{
			MediaObjectID: held.ID, RootFolderID: 1, RelPath: "linked.mkv", LinkKind: "hardlink", CreatedAt: 1, LastSeenAt: 1,
		}); err != nil {
			return err
		}
		_, err := q.MarkLibraryPathsMissingByID(ctx, librarydb.MarkLibraryPathsMissingByIDParams{
			MissingSince: sql.NullInt64{Int64: 2, Valid: true}, Ids: []int64{gone},
		})
		return err
	})
	show := fmt.Sprintf("%d|Example Show", work.ID)
	for metric, want := range map[string][]statFigure{
		library.StatFilesBySize:  {{"under_10_mb", 5 << 20, 1}},
		library.StatFilesByCodec: {{"unknown", 5 << 20, 1}},
		library.StatSeriesSize:   {{show, 5 << 20, 1}},
		library.StatSeriesGaps:   {{show, 1, 0}},
	} {
		if got := figuresOf(t, statistics, map[int64]int64{1: 1}, 200_000, metric, 1); !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %+v, want %+v", metric, got, want)
		}
	}
}
