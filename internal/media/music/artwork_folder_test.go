package music_test

import (
	"bytes"
	"image"
	"image/png"
	"io"
	"path"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

func squarePNG(t *testing.T, edge int) []byte {
	t.Helper()
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, edge, edge))); err != nil {
		t.Fatalf("encode test image: %v", err)
	}
	return encoded.Bytes()
}

func placeMusicFile(t *testing.T, files *fsx.Mem, name string, content []byte) {
	t.Helper()
	if err := files.MkdirAll(path.Dir(name), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := fsx.WriteAtomic(files, name, func(w io.Writer) error {
		_, err := w.Write(content)
		return err
	}); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

func TestArtworkJob_TakesTheCoverFileBesideTheTracks(t *testing.T) {
	for name, one := range map[string]struct {
		tracks  []string
		picture string
		edge    int
		want    bool
	}{
		"beside the tracks":       {[]string{"Artist/Album/01.flac"}, "Artist/Album/Folder.JPG", 300, true},
		"above the disc folders":  {[]string{"Artist/Album/CD1/01.flac"}, "Artist/Album/cover.jpg", 300, true},
		"inside a disc folder":    {[]string{"Artist/Album/CD1/01.flac"}, "Artist/Album/CD1/cover.jpg", 300, true},
		"a thumbnail":             {[]string{"Artist/Album/01.flac"}, "Artist/Album/cover.jpg", 299, false},
		"another name":            {[]string{"Artist/Album/01.flac"}, "Artist/Album/booklet.jpg", 300, false},
		"the root folder itself":  {[]string{"01.flac"}, "cover.jpg", 300, false},
		"a folder of two albums":  {[]string{"Artist/01.flac", "Artist/02.flac"}, "Artist/folder.jpg", 300, false},
		"an album above another":  {[]string{"Artist/01.flac", "Artist/Album/02.flac"}, "Artist/folder.jpg", 300, false},
		"a neighbour of the name": {[]string{"Artist/Album/01.flac", "Artist/Album II/02.flac"}, "Artist/Album/cover.jpg", 300, true},
	} {
		t.Run(name, func(t *testing.T) {
			job, opened, files := newArtworkJobReadingPictures(t, &fakeCoverArt{}, testImageServer(t).URL, &fakePictures{},
				settings.CoverSourceFolder)
			var works []int64
			for index, track := range one.tracks {
				works = append(works, resolveWorkFromFile(t, opened, "rg-folder-"+string(rune('a'+index)), track))
			}
			placeMusicFile(t, files, path.Join("/music", one.picture), squarePNG(t, one.edge))

			if err := job.Run(t.Context(), jobs.Job{Type: music.ArtworkJobType}); err != nil {
				t.Fatalf("Run: %v", err)
			}

			recorded, err := library.NewArtworks(opened).GetForWork(t.Context(), works[0])
			if err != nil {
				t.Fatalf("GetForWork: %v", err)
			}
			if recorded.Found != one.want {
				t.Errorf("cover found = %v, want %v", recorded.Found, one.want)
			}
		})
	}
}

func TestArtworkJob_TakesThePictureAnyTrackCarries(t *testing.T) {
	pictures := &fakePictures{byPath: map[string][]byte{"/music/Artist/Album/03.flac": squarePNG(t, 64)}}
	job, opened, _ := newArtworkJobReadingPictures(t, &fakeCoverArt{}, testImageServer(t).URL, pictures, settings.CoverSourceEmbedded)
	var work int64
	for _, track := range []string{"Artist/Album/01.flac", "Artist/Album/02.flac", "Artist/Album/03.flac", "Artist/Album/04.flac"} {
		work = resolveWorkFromFile(t, opened, "rg-later-picture", track)
	}

	if err := job.Run(t.Context(), jobs.Job{Type: music.ArtworkJobType}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	recorded, err := library.NewArtworks(opened).GetForWork(t.Context(), work)
	if err != nil {
		t.Fatalf("GetForWork: %v", err)
	}
	want := []string{"/music/Artist/Album/01.flac", "/music/Artist/Album/02.flac", "/music/Artist/Album/03.flac"}
	if !recorded.Found || !slices.Equal(pictures.asked, want) {
		t.Errorf("found = %v after %v, want the third file's picture", recorded.Found, pictures.asked)
	}
}

func TestArtworkJob_ADamagedTrackDoesNotHideTheOthersPicture(t *testing.T) {
	const first, second = "/music/Artist/Album/01.flac", "/music/Artist/Album/02.flac"
	for name, one := range map[string]struct {
		picture   []byte
		rootThere bool
		found     bool
		askedOnce bool
	}{
		"the second file has one":        {squarePNG(t, 64), true, true, true},
		"its picture cannot be decoded":  {[]byte("not an image"), true, false, true},
		"no file gives one":              {nil, true, false, true},
		"the share is away, asked again": {nil, false, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			pictures := &fakePictures{byPath: map[string][]byte{}, damaged: map[string]bool{first: true}}
			if one.picture != nil {
				pictures.byPath[second] = one.picture
			}
			job, opened, files := newArtworkJobReadingPictures(t, &fakeCoverArt{}, testImageServer(t).URL, pictures, settings.CoverSourceEmbedded)
			if one.rootThere {
				placeMusicFile(t, files, first, []byte("audio"))
			} else {
				pictures.damaged[second] = true
			}
			resolveWorkFromFile(t, opened, "rg-damaged", "Artist/Album/01.flac")
			work := resolveWorkFromFile(t, opened, "rg-damaged", "Artist/Album/02.flac")

			for range 2 {
				if err := job.Run(t.Context(), jobs.Job{Type: music.ArtworkJobType}); err != nil {
					t.Fatalf("Run: %v", err)
				}
			}

			recorded, err := library.NewArtworks(opened).GetForWork(t.Context(), work)
			if err != nil {
				t.Fatalf("GetForWork: %v", err)
			}
			if recorded.Found != one.found || (len(pictures.asked) == 2) != one.askedOnce {
				t.Errorf("found = %v after %v, want found %v, asked once %v", recorded.Found, pictures.asked, one.found, one.askedOnce)
			}
		})
	}
}

func TestArtworkJob_PassesOverACoverFileThatCannotBeDecoded(t *testing.T) {
	cut := squarePNG(t, 400)
	for name, one := range map[string]struct {
		second []byte
		want   bool
	}{
		"the next name is good": {squarePNG(t, 400), true},
		"there is no other":     {nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			job, opened, files := newArtworkJobReadingPictures(t, &fakeCoverArt{}, testImageServer(t).URL, &fakePictures{},
				settings.CoverSourceFolder)
			work := resolveWorkFromFile(t, opened, "rg-cut-cover", "Artist/Album/01.flac")
			// The header still reads, the pixels do not.
			placeMusicFile(t, files, "/music/Artist/Album/cover.jpg", cut[:40])
			if one.second != nil {
				placeMusicFile(t, files, "/music/Artist/Album/folder.jpg", one.second)
			}
			run := func() bool {
				if err := job.Run(t.Context(), jobs.Job{Type: music.ArtworkJobType}); err != nil {
					t.Fatalf("Run: %v", err)
				}
				recorded, err := library.NewArtworks(opened).GetForWork(t.Context(), work)
				if err != nil {
					t.Fatalf("GetForWork: %v", err)
				}
				return recorded.Found
			}
			if found := run(); found != one.want {
				t.Fatalf("cover found = %v, want %v", found, one.want)
			}
			if !one.want {
				// Remembered as missed: a file added later waits for the retry.
				placeMusicFile(t, files, "/music/Artist/Album/front.jpg", squarePNG(t, 400))
				if run() {
					t.Error("the album was read again at once")
				}
			}
		})
	}
}
