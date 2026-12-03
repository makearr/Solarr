package music_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/artwork"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

// listedCoverArt answers canned pictures per "entity/mbid".
type listedCoverArt map[string][]musicbrainz.CoverImage

func (l listedCoverArt) List(_ context.Context, entity, mbid string) ([]musicbrainz.CoverImage, error) {
	return l[entity+"/"+mbid], nil
}

func TestArtworkChoice_ListsDistinctOptionsAndKeepsAPick(t *testing.T) {
	server := testImageServer(t)
	_, opened, memFS := newArtworkJob(t, &fakeCoverArt{}, server.URL)
	workID := refineWithReleaseMBIDForArtworkJob(t, library.NewIdentity(opened), "rg-1", "release-1")

	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	fake := clock.NewFakeAtEpoch()
	client := httpx.NewClient(fake, httpx.NewGuard(nil, nil, []string{parsed.Hostname()}),
		httpx.NewLimiter(fake, httpx.Config{}, func(time.Duration) time.Duration { return 0 }),
		httpx.NewBreaker(fake, httpx.BreakerConfig{}), httpx.ClientConfig{Provider: "test-image-server", UserAgent: "test"})
	cover := server.URL + "/cover.png"
	choice := music.NewArtworkChoice(music.ArtworkChoiceConfig{
		Artworks: library.NewArtworks(opened),
		CoverArt: listedCoverArt{
			"release-group/rg-1": {{URL: cover, ThumbURL: cover, Types: []string{"Front"}}},
			"release/release-1":  {{URL: cover, Types: []string{"Front"}}, {URL: server.URL + "/back.png", Types: []string{"Back", "Booklet"}}},
		},
		HTTP: client, FS: memFS, ImagesDir: "/cache/images", Clock: fake,
	})

	options, err := choice.WorkPictures(t.Context(), workID)
	if err != nil {
		t.Fatalf("WorkPictures: %v", err)
	}
	if len(options) != 2 || options[0].URL != cover || options[1].Label != "Back, Booklet" || options[1].ThumbURL != options[1].URL {
		t.Fatalf("options = %+v, want the shared front once and the back with both labels", options)
	}
	if err := choice.PickWorkPicture(t.Context(), workID, "https://elsewhere.invalid/x.png"); !errors.Is(err, media.ErrImageNotOffered) {
		t.Fatalf("PickWorkPicture of an unlisted address = %v, want ErrImageNotOffered", err)
	}
	if err := choice.PickWorkPicture(t.Context(), workID, cover); err != nil {
		t.Fatalf("PickWorkPicture: %v", err)
	}
	recorded, err := library.NewArtworks(opened).GetForWork(t.Context(), workID)
	if err != nil || !recorded.Found {
		t.Fatalf("GetForWork = %+v, %v; want the picked cover recorded", recorded, err)
	}
}

func TestArtworkChoice_PacesTheDownloadAppliesTheChosenCropAndRecordsTheSourceAndRecropRemakesIt(t *testing.T) {
	server := testImageServer(t)
	_, opened, memFS := newArtworkJob(t, &fakeCoverArt{}, server.URL)
	workID := refineWithReleaseMBIDForArtworkJob(t, library.NewIdentity(opened), "rg-1", "release-1")
	parsed, _ := url.Parse(server.URL)
	fake := clock.NewFakeAtEpoch()
	client := httpx.NewClient(fake, httpx.NewGuard(nil, nil, []string{parsed.Hostname()}),
		httpx.NewLimiter(fake, httpx.Config{}, func(time.Duration) time.Duration { return 0 }),
		httpx.NewBreaker(fake, httpx.BreakerConfig{}), httpx.ClientConfig{Provider: "test-image-server", UserAgent: "test"})
	cover := server.URL + "/cover.png"
	var paced []string
	choice := music.NewArtworkChoice(music.ArtworkChoiceConfig{
		Artworks: library.NewArtworks(opened),
		CoverArt: listedCoverArt{"release-group/rg-1": {{URL: cover, Types: []string{"Front"}}}},
		HTTP:     client, FS: memFS, ImagesDir: "/cache/images", Clock: fake,
		Pace:  func(_ context.Context, address string) error { paced = append(paced, address); return nil },
		Crops: func(context.Context, string) (artwork.Crop, bool) { return artwork.Crop{}, false },
	})
	width := func() int {
		stored, found := artwork.FindFile(memFS, "/cache/images", fmt.Sprintf("work-%d-cover-full", workID))
		if !found {
			t.Fatal("no cover stored")
		}
		file, err := memFS.Open(stored)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = file.Close() }()
		data, _ := io.ReadAll(file)
		decoded, err := artwork.Decode(data)
		if err != nil {
			t.Fatal(err)
		}
		return decoded.Bounds().Dx()
	}
	if err := choice.PickWorkPicture(t.Context(), workID, cover); err != nil {
		t.Fatal(err)
	}
	whole := width()
	if len(paced) != 1 || paced[0] != cover {
		t.Errorf("paced = %v, want the cover's address once", paced)
	}
	artworks := library.NewArtworks(opened)
	if source, err := artworks.CurrentSource(t.Context(), "work", workID); err != nil || source != cover {
		t.Errorf("current source = %q, %v; want the cover's address", source, err)
	}

	half := artwork.Crop{X: 0.5, Y: 0, Width: 0.5, Height: 1}
	cropped := music.NewArtworkChoice(music.ArtworkChoiceConfig{
		Artworks: artworks, CoverArt: listedCoverArt{}, HTTP: client, FS: memFS, ImagesDir: "/cache/images", Clock: fake,
		Crops: func(context.Context, string) (artwork.Crop, bool) { return half, true },
	})
	if err := cropped.Recrop(t.Context(), cover); err != nil {
		t.Fatal(err)
	}
	if got := width(); got >= whole {
		t.Errorf("width after Recrop = %d, want less than the whole picture's %d", got, whole)
	}
}

func TestArtworkChoice_RecropSubjectRemakesThePictureInUseOnlyOfASubjectThatHasOne(t *testing.T) {
	server := testImageServer(t)
	_, opened, memFS := newArtworkJob(t, &fakeCoverArt{}, server.URL)
	workID := refineWithReleaseMBIDForArtworkJob(t, library.NewIdentity(opened), "rg-1", "release-1")
	parsed, _ := url.Parse(server.URL)
	fake := clock.NewFakeAtEpoch()
	client := httpx.NewClient(fake, httpx.NewGuard(nil, nil, []string{parsed.Hostname()}),
		httpx.NewLimiter(fake, httpx.Config{}, func(time.Duration) time.Duration { return 0 }),
		httpx.NewBreaker(fake, httpx.BreakerConfig{}), httpx.ClientConfig{Provider: "test-image-server", UserAgent: "test"})
	cover := server.URL + "/cover.png"
	artworks := library.NewArtworks(opened)
	config := music.ArtworkChoiceConfig{Artworks: artworks, CoverArt: listedCoverArt{"release-group/rg-1": {{URL: cover}}}, HTTP: client, FS: memFS, ImagesDir: "/cache/images", Clock: fake}
	if err := music.NewArtworkChoice(config).PickWorkPicture(t.Context(), workID, cover); err != nil {
		t.Fatal(err)
	}
	widthOf := func(id int64) (int, bool) {
		stored, found := artwork.FindFile(memFS, "/cache/images", fmt.Sprintf("work-%d-cover-full", id))
		if !found {
			return 0, false
		}
		file, _ := memFS.Open(stored)
		defer func() { _ = file.Close() }()
		data, _ := io.ReadAll(file)
		decoded, err := artwork.Decode(data)
		if err != nil {
			t.Fatal(err)
		}
		return decoded.Bounds().Dx(), true
	}
	whole, _ := widthOf(workID)
	config.Crops = func(context.Context, string) (artwork.Crop, bool) {
		return artwork.Crop{X: 0.5, Y: 0, Width: 0.5, Height: 1}, true
	}
	cropping := music.NewArtworkChoice(config)
	if err := cropping.RecropSubject(t.Context(), "work", workID+100, cover); err != nil {
		t.Fatalf("a work without a picture: %v", err)
	}
	if _, found := widthOf(workID + 100); found {
		t.Error("a picture was made for a work that had none")
	}
	if err := cropping.RecropSubject(t.Context(), "work", workID, cover); err != nil {
		t.Fatal(err)
	}
	if got, _ := widthOf(workID); got >= whole {
		t.Errorf("width after RecropSubject = %d, want less than %d", got, whole)
	}
}
