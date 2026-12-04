package comic

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"strconv"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/artwork"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

type coverRoot struct{}

func (coverRoot) RootFolder(id int64) (settings.RootFolder, bool) {
	return settings.RootFolder{ID: id, Path: "/lib", Online: true}, id == 1
}

// coverFixture is a comics series with one issue on disk whose first page is 40 by 60 pixels.
type coverFixture struct {
	job      *CoverJob
	artworks library.Artworks
	fsys     fsx.FS
	workID   int64
	crops    map[string]artwork.Crop
}

func newCoverFixture(t *testing.T) *coverFixture {
	t.Helper()
	opened := comicStore(t)
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	if err := fsys.MkdirAll("/lib/Ofelu", 0o755); err != nil {
		t.Fatal(err)
	}
	var page bytes.Buffer
	if err := png.Encode(&page, image.NewRGBA(image.Rect(0, 0, 40, 60))); err != nil {
		t.Fatal(err)
	}
	var issue bytes.Buffer
	writer := zip.NewWriter(&issue)
	entry, _ := writer.Create("001.png")
	_, _ = entry.Write(page.Bytes())
	_ = writer.Close()
	if err := fsx.WriteAtomic(fsys, "/lib/Ofelu/Ofelu 001.cbz", func(w io.Writer) error {
		_, err := w.Write(issue.Bytes())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	seen := time.Unix(1_700_000_000, 0).UTC()
	registered, err := library.NewPhysical(opened).RegisterBatch(t.Context(), 1, []library.PhysicalFile{
		{RelPath: "Ofelu/Ofelu 001.cbz", SizeBytes: int64(issue.Len()), QuickHash: "c1", FirstSeenAt: seen},
	})
	if err != nil {
		t.Fatal(err)
	}
	workIDs, err := library.NewIdentity(opened).ResolveWorks(t.Context(), seen, []library.WorkLink{{
		Provider: ProviderComicVine, ExternalID: "9001", Confidence: 1.0,
		Work:         library.WorkIdentity{MediaType: MediaType, CanonicalTitle: "Ofelu", SortTitle: "ofelu"},
		RootFolderID: 1, MediaObjectID: registered[0].MediaObjectID,
	}})
	if err != nil {
		t.Fatal(err)
	}
	fixture := &coverFixture{artworks: library.NewArtworks(opened), fsys: fsys, workID: workIDs[0], crops: map[string]artwork.Crop{}}
	fixture.job = NewCoverJob(CoverJobConfig{
		Artworks: fixture.artworks, Pictures: library.NewWorks(opened), Roots: coverRoot{}, FS: fsys, ImagesDir: "/images",
		Clock: clock.NewFakeAtEpoch(),
		Crops: func(_ context.Context, address string) (artwork.Crop, bool) {
			crop, found := fixture.crops[address]
			return crop, found
		},
	})
	return fixture
}

// cover is the recorded source of the series' cover and the size of its full picture on disk.
type cover struct {
	Source        string
	Width, Height int
}

func (f *coverFixture) cover(t *testing.T) cover {
	t.Helper()
	source, err := f.artworks.CurrentSource(t.Context(), "work", f.workID)
	if err != nil {
		t.Fatal(err)
	}
	found, ok := artwork.FindFile(f.fsys, "/images", "work-"+strconv.FormatInt(f.workID, 10)+"-cover-full")
	if !ok {
		return cover{Source: source}
	}
	file, err := f.fsys.Open(found)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := io.ReadAll(file)
	_ = file.Close()
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := artwork.Decode(stored)
	if err != nil {
		t.Fatal(err)
	}
	return cover{Source: source, Width: decoded.Bounds().Dx(), Height: decoded.Bounds().Dy()}
}

func TestCoverJob_RecordsTheFirstPageUnderItsEmbeddedAddressAndRemakesItCropped(t *testing.T) {
	f := newCoverFixture(t)
	address := media.EmbeddedArtworkAddress(f.workID)
	if err := f.job.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if got, want := f.cover(t), (cover{Source: address, Width: 40, Height: 60}); got != want {
		t.Fatalf("after the sweep cover = %+v, want %+v", got, want)
	}

	f.crops[address] = artwork.Crop{X: 0, Y: 0, Width: 0.5, Height: 0.5}
	if err := f.job.Remake(t.Context(), f.workID); err != nil {
		t.Fatal(err)
	}
	if got, want := f.cover(t), (cover{Source: address, Width: 20, Height: 30}); got != want {
		t.Fatalf("after a crop cover = %+v, want %+v", got, want)
	}

	page, err := f.job.Page(t.Context(), f.workID)
	if err != nil {
		t.Fatal(err)
	}
	original, err := artwork.Decode(page)
	if err != nil || original.Bounds() != image.Rect(0, 0, 40, 60) {
		t.Fatalf("original page = %v (%v), want the whole 40x60 page", original.Bounds(), err)
	}
}

func TestCoverJob_RemakeLeavesACoverNotTakenFromTheFileAlone(t *testing.T) {
	f := newCoverFixture(t)
	if err := f.artworks.Record(t.Context(), f.workID, "https://covers.example/ofelu.jpg", "work-1-cover", 300, 450, 1); err != nil {
		t.Fatal(err)
	}
	f.crops[media.EmbeddedArtworkAddress(f.workID)] = artwork.Crop{X: 0, Y: 0, Width: 0.5, Height: 0.5}
	if err := f.job.Remake(t.Context(), f.workID); err != nil {
		t.Fatal(err)
	}
	if got, want := f.cover(t), (cover{Source: "https://covers.example/ofelu.jpg"}); got != want {
		t.Fatalf("cover = %+v, want the provider's untouched", got)
	}
}

func TestCoverJob_PageOfASeriesWithoutAFileIsNoPage(t *testing.T) {
	f := newCoverFixture(t)
	if _, err := f.job.Page(t.Context(), f.workID+1); !errors.Is(err, errNoCoverPage) {
		t.Fatalf("Page = %v, want errNoCoverPage", err)
	}
}

func TestModule_WithoutCoversIsNotWiredForEmbeddedPictures(t *testing.T) {
	_, pageErr := Module{}.EmbeddedPicture(t.Context(), 1)
	remakeErr := Module{}.RemakeEmbeddedPicture(t.Context(), 1)
	if !errors.Is(pageErr, media.ErrNotWired) || !errors.Is(remakeErr, media.ErrNotWired) {
		t.Fatalf("errors = %v, %v, want ErrNotWired twice", pageErr, remakeErr)
	}
}
