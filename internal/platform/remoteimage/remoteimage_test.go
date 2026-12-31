package remoteimage_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/platform/artwork"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/remoteimage"
)

type fakeHTTP struct {
	body   []byte
	status int
	asked  []string
}

func (f *fakeHTTP) Get(_ context.Context, address string) (*http.Response, error) {
	f.asked = append(f.asked, address)
	status := f.status
	if status == 0 {
		status = http.StatusOK
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(f.body))}, nil
}

func picture(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 300, 450))
	for x := 0; x < 300; x++ {
		for y := 0; y < 450; y++ {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 90, A: 255})
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func newCache(t *testing.T, fake *fakeHTTP) (*remoteimage.Cache, *fsx.Mem) {
	t.Helper()
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	return &remoteimage.Cache{HTTP: fake, FS: fsys, Dir: "/cache/images", Hosts: remoteimage.DefaultHosts}, fsys
}

func TestAPictureIsFetchedOnceAndStoredAtEverySize(t *testing.T) {
	fake := &fakeHTTP{body: picture(t)}
	cache, fsys := newCache(t, fake)
	address := "https://image.tmdb.org/t/p/original/abc.jpg"
	key, err := cache.Ensure(t.Context(), address)
	if err != nil {
		t.Fatal(err)
	}
	again, err := cache.Ensure(t.Context(), address)
	if err != nil || again != key || len(fake.asked) != 1 {
		t.Fatalf("second ensure = %q, %v after %d fetches; want the cached one", again, err, len(fake.asked))
	}
	for _, size := range []string{"thumb", "small", "full"} {
		if _, err := fsys.Stat("/cache/images/" + key + "-" + size + ".webp"); err != nil {
			t.Errorf("%s not stored: %v", size, err)
		}
	}
	if !strings.HasPrefix(key, "remote-") || key != remoteimage.Key(address) {
		t.Errorf("key = %q", key)
	}
}

func TestOnlyTheProvidersHttpsImageHostsAreFetched(t *testing.T) {
	fake := &fakeHTTP{body: picture(t)}
	cache, _ := newCache(t, fake)
	for _, address := range []string{
		"http://image.tmdb.org/t/p/x.jpg", "https://evil.example/x.jpg", "https://image.tmdb.org.evil.example/x.jpg",
		"https://user@image.tmdb.org/x.jpg", "file:///etc/passwd", "http://10.0.0.1/x.jpg",
	} {
		if _, err := cache.Ensure(t.Context(), address); !errors.Is(err, remoteimage.ErrNotAllowed) {
			t.Errorf("%s: err = %v, want ErrNotAllowed", address, err)
		}
	}
	if len(fake.asked) != 0 {
		t.Errorf("fetched %v", fake.asked)
	}
	if _, err := cache.Ensure(t.Context(), "https://artworks.thetvdb.com/banners/posters/1-4.jpg"); err != nil {
		t.Errorf("a subdomain of an allowed host: %v", err)
	}
}

func TestAProviderErrorOrANonImageIsUnavailable(t *testing.T) {
	for _, fake := range []*fakeHTTP{{status: http.StatusNotFound}, {body: []byte("not a picture")}} {
		cache, _ := newCache(t, fake)
		if _, err := cache.Ensure(t.Context(), "https://image.tmdb.org/t/p/original/x.jpg"); !errors.Is(err, remoteimage.ErrUnavailable) {
			t.Errorf("err = %v, want ErrUnavailable", err)
		}
	}
}

type pathHTTP struct {
	fakeHTTP
	refuse string
}

func (f *pathHTTP) Get(ctx context.Context, address string) (*http.Response, error) {
	if strings.Contains(address, f.refuse) {
		f.asked = append(f.asked, address)
		return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(bytes.NewReader(nil))}, nil
	}
	return f.fakeHTTP.Get(ctx, address)
}

func TestATMDBPictureIsFetchedSmallAndFullOnlyWhenTheSmallOneIsNotThere(t *testing.T) {
	smallOnly := &fakeHTTP{body: picture(t)}
	cache, _ := newCache(t, smallOnly)
	address := "https://image.tmdb.org/t/p/original/abc.jpg"
	if _, err := cache.Ensure(t.Context(), address); err != nil || len(smallOnly.asked) != 1 || !strings.Contains(smallOnly.asked[0], "/t/p/w500/") {
		t.Fatalf("asked %v, %v; want the 500-pixel rendition alone", smallOnly.asked, err)
	}
	if !cache.Cached(address) {
		t.Error("a stored picture is not reported cached")
	}

	profile := &pathHTTP{fakeHTTP: fakeHTTP{body: picture(t)}, refuse: "/t/p/w500/"}
	cache, _ = newCache(t, &profile.fakeHTTP)
	cache.HTTP = profile
	if _, err := cache.Ensure(t.Context(), address); err != nil || len(profile.asked) != 2 || !strings.Contains(profile.asked[1], "/t/p/original/") {
		t.Fatalf("asked %v, %v; want the original after the small one was refused", profile.asked, err)
	}
}

type fakeLocal struct{ prefix string }

func (f fakeLocal) Owns(_ context.Context, address string) bool {
	return strings.HasPrefix(address, f.prefix)
}
func (f fakeLocal) Fetch(_ context.Context, address string, _ int64) ([]byte, error) {
	return []byte("local " + address), nil
}

func TestLocalAddressesAreServedOnlyWhenOwned(t *testing.T) {
	cache := &remoteimage.Cache{Local: fakeLocal{prefix: "http://10.0.0.5:8096/Items/"}}
	ctx := context.Background()
	got, err := cache.Original(ctx, "http://10.0.0.5:8096/Items/x/Images/Primary")
	if err != nil || string(got) != "local http://10.0.0.5:8096/Items/x/Images/Primary" {
		t.Fatalf("owned address: %q, %v", got, err)
	}
	for _, address := range []string{"http://10.0.0.5:8096/Users/x", "http://10.0.0.6:8096/Items/x"} {
		if _, err := cache.Original(ctx, address); !errors.Is(err, remoteimage.ErrNotAllowed) {
			t.Fatalf("%s: err = %v, want ErrNotAllowed", address, err)
		}
	}
}

func TestAnAdoptedPictureOffTheProviderHostsIsFetchedOnceAndThenServed(t *testing.T) {
	fake := &fakeHTTP{body: picture(t)}
	cache, _ := newCache(t, fake)
	address := "https://cdn.show.example/cover.jpg"
	if _, err := cache.Ensure(t.Context(), address); !errors.Is(err, remoteimage.ErrNotAllowed) {
		t.Fatalf("before adoption: err = %v, want ErrNotAllowed", err)
	}
	key, err := cache.Adopt(t.Context(), address)
	if err != nil {
		t.Fatal(err)
	}
	served, err := cache.Ensure(t.Context(), address)
	if err != nil || served != key || len(fake.asked) != 1 {
		t.Errorf("after adoption = %q, %v after %d fetches; want the cached picture", served, err, len(fake.asked))
	}
	for _, address := range []string{"http://cdn.show.example/x.jpg", "https://user@cdn.show.example/x.jpg", "file:///etc/passwd"} {
		if _, err := cache.Adopt(t.Context(), address); !errors.Is(err, remoteimage.ErrNotAllowed) {
			t.Errorf("%s: err = %v, want ErrNotAllowed", address, err)
		}
	}
}

type fixedCrops struct {
	crop  artwork.Crop
	found bool
}

func (f *fixedCrops) CropOf(context.Context, string) (artwork.Crop, bool) { return f.crop, f.found }

func storedWidth(t *testing.T, fsys *fsx.Mem, key string) int {
	t.Helper()
	file, err := fsys.Open("/cache/images/" + key + "-full.webp")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := artwork.Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	return decoded.Bounds().Dx()
}

func TestAChosenCropIsAppliedWhenTheSizesAreMadeAndRecropMakesThemAgain(t *testing.T) {
	fake := &fakeHTTP{body: picture(t)}
	cache, fsys := newCache(t, fake)
	crops := &fixedCrops{}
	cache.Crops = crops
	address := "https://image.tmdb.org/t/p/original/abc.jpg"

	key, err := cache.Ensure(t.Context(), address)
	if err != nil || storedWidth(t, fsys, key) != 300 {
		t.Fatalf("without a crop the picture is whole: %v", err)
	}
	crops.crop, crops.found = artwork.Crop{X: 0.5, Y: 0, Width: 0.5, Height: 1}, true
	if again, _ := cache.Ensure(t.Context(), address); storedWidth(t, fsys, again) != 300 || len(fake.asked) != 1 {
		t.Fatal("a crop chosen later must not change a picture already made until Recrop")
	}
	if err := cache.Recrop(t.Context(), address); err != nil {
		t.Fatal(err)
	}
	key, err = cache.Ensure(t.Context(), address)
	if err != nil || storedWidth(t, fsys, key) != 150 || len(fake.asked) != 2 {
		t.Errorf("after Recrop the width is %d with %d fetches, %v; want the right half (150) from a second fetch", storedWidth(t, fsys, key), len(fake.asked), err)
	}
	crops.found = false
	if err := cache.Recrop(t.Context(), address); err != nil {
		t.Fatal(err)
	}
	if key, _ = cache.Ensure(t.Context(), address); storedWidth(t, fsys, key) != 300 {
		t.Error("removing the crop must bring the whole picture back")
	}
}

type heldSet map[string]bool

func (h heldSet) Holds(_ context.Context, address string) (bool, error) { return h[address], nil }

func TestAnAddressTheLibraryHoldsIsFetchedWhateverItsHostButOnlyOverHTTPS(t *testing.T) {
	fake := &fakeHTTP{body: picture(t)}
	cache, _ := newCache(t, fake)
	cache.Held = heldSet{"https://cdn.studio.example/a.jpg": true, "http://cdn.studio.example/b.jpg": true, "https://user@cdn.studio.example/c.jpg": true}
	if _, err := cache.Ensure(t.Context(), "https://cdn.studio.example/a.jpg"); err != nil {
		t.Fatalf("a held address: %v", err)
	}
	for _, address := range []string{"https://cdn.studio.example/other.jpg", "http://cdn.studio.example/b.jpg", "https://user@cdn.studio.example/c.jpg"} {
		if _, err := cache.Ensure(t.Context(), address); !errors.Is(err, remoteimage.ErrNotAllowed) {
			t.Errorf("%s: err = %v, want ErrNotAllowed", address, err)
		}
	}
	if len(fake.asked) != 1 {
		t.Errorf("fetched %v, want only the held address", fake.asked)
	}
	if _, err := cache.Original(t.Context(), "https://cdn.studio.example/a.jpg"); err != nil {
		t.Errorf("Original of a held address: %v", err)
	}
}

type peersHave map[string][]byte

func (p peersHave) Picture(_ context.Context, address string) ([]byte, bool) {
	data, found := p[address]
	return data, found
}

// A picture a paired instance keeps is not fetched again, and only what is stored here is handed on.
func TestPeerPictures(t *testing.T) {
	address := "https://image.tmdb.org/t/p/original/abc.jpg"
	fake := &fakeHTTP{body: picture(t)}
	cache, _ := newCache(t, fake)
	if _, found := cache.Kept(t.Context(), address); found {
		t.Fatal("a picture never fetched was handed on")
	}
	cache.Peers = peersHave{address: picture(t)}
	if _, err := cache.Ensure(t.Context(), address); err != nil || len(fake.asked) != 0 {
		t.Fatalf("ensure from a peer: %v, asked %v", err, fake.asked)
	}
	if data, found := cache.Kept(t.Context(), address); !found || len(data) == 0 {
		t.Error("the stored picture is not handed on")
	}
}
