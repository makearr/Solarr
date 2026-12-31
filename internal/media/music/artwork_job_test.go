package music_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/artwork"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/httpx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/migrations"
)

// fakeCoverArt answers one canned URL (or musicbrainz.ErrNoCoverArt) per release,
// so a test never depends on the real Cover Art Archive.
type fakeCoverArt struct {
	urlByMBID         map[string]string
	urlByReleaseGroup map[string]string
	failing           error
	calls             int
	releaseGroupCalls int
	lock              sync.Mutex
	// arrived, when set, holds each Fetch until another is in flight; most records the peak.
	arrived   chan struct{}
	arrivedAt sync.Once
	inFlight  int
	most      int
}

func (f *fakeCoverArt) FetchReleaseGroup(_ context.Context, releaseGroupMBID string) (string, error) {
	f.lock.Lock()
	defer f.lock.Unlock()
	f.releaseGroupCalls++
	url, ok := f.urlByReleaseGroup[releaseGroupMBID]
	if !ok {
		return "", musicbrainz.ErrNoCoverArt
	}
	return url, nil
}

func (f *fakeCoverArt) Fetch(_ context.Context, releaseMBID string) (string, error) {
	if f.arrived != nil {
		f.lock.Lock()
		f.inFlight++
		f.most = max(f.most, f.inFlight)
		if f.inFlight >= 2 {
			f.arrivedAt.Do(func() { close(f.arrived) })
		}
		f.lock.Unlock()
		select {
		case <-f.arrived:
		case <-time.After(2 * time.Second):
		}
		f.lock.Lock()
		f.inFlight--
		f.lock.Unlock()
	}
	f.lock.Lock()
	defer f.lock.Unlock()
	f.calls++
	if f.failing != nil {
		return "", f.failing
	}
	url, ok := f.urlByMBID[releaseMBID]
	if !ok {
		return "", musicbrainz.ErrNoCoverArt
	}
	return url, nil
}

// testImageServer serves one small, real, decodable PNG at /cover.png -- large
// enough (64x64, non-flat) that resizing has something real to do.
func testImageServer(t *testing.T) *httptest.Server {
	t.Helper()
	encoded := testPNG(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/cover.png" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(encoded)
	}))
	t.Cleanup(server.Close)
	return server
}

// testPNG is a small, real, decodable, non-flat PNG.
func testPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := range 64 {
		for x := range 64 {
			img.Set(x, y, color.RGBA{R: uint8(x * 4), G: uint8(y * 4), B: 128, A: 255})
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, img); err != nil {
		t.Fatalf("encode test image: %v", err)
	}
	return encoded.Bytes()
}

func newArtworkJob(t *testing.T, coverArt *fakeCoverArt, imageServerURL string) (*music.ArtworkJob, *store.Store, *fsx.Mem) {
	t.Helper()
	return newArtworkJobReadingPictures(t, coverArt, imageServerURL, nil)
}

// fakePictures answers a canned embedded picture per absolute path, or
// mediatool.ErrNoEmbeddedPicture for any other.
type fakePictures struct {
	byPath  map[string][]byte
	damaged map[string]bool
	asked   []string
	lock    sync.Mutex
}

func (f *fakePictures) EmbeddedPicture(_ context.Context, path string) ([]byte, error) {
	f.lock.Lock()
	defer f.lock.Unlock()
	f.asked = append(f.asked, path)
	if f.damaged[path] {
		return nil, errors.New("invalid data found when processing input")
	}
	picture, ok := f.byPath[path]
	if !ok {
		return nil, mediatool.ErrNoEmbeddedPicture
	}
	return picture, nil
}

// fakeArtworkRoots knows one root folder, id 1, at /music.
type fakeArtworkRoots struct{}

func (fakeArtworkRoots) RootFolder(id int64) (settings.RootFolder, bool) {
	if id != 1 {
		return settings.RootFolder{}, false
	}
	return settings.RootFolder{ID: 1, Path: "/music"}, true
}

func newArtworkJobReadingPictures(
	t *testing.T, coverArt *fakeCoverArt, imageServerURL string, pictures *fakePictures, coverSources ...string,
) (*music.ArtworkJob, *store.Store, *fsx.Mem) {
	t.Helper()
	return newArtworkJobAt(t, clock.NewFakeAtEpoch(), coverArt, imageServerURL, pictures, coverSources...)
}

func newArtworkJobAt(
	t *testing.T, fake *clock.Fake, coverArt *fakeCoverArt, imageServerURL string, pictures *fakePictures, coverSources ...string,
) (*music.ArtworkJob, *store.Store, *fsx.Mem) {
	t.Helper()
	directory := t.TempDir()
	backups := filepath.Join(directory, "backups")
	if err := os.MkdirAll(backups, 0o755); err != nil {
		t.Fatalf("create backup directory: %v", err)
	}

	libraryStore, err := storetest.Open(t, fake, store.Config{
		Name: "library", Path: filepath.Join(directory, "library.db"),
		Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("Open library: %v", err)
	}
	t.Cleanup(func() { _ = libraryStore.Close() })
	owner, err := migrations.Library()
	if err != nil {
		t.Fatalf("migrations.Library: %v", err)
	}
	if err := store.Migrate(t.Context(), libraryStore, backups, owner); err != nil {
		t.Fatalf("Migrate library: %v", err)
	}

	// The image server is httptest (loopback); the SSRF guard's allowlist has to
	// name it explicitly, the same way coverart_test.go's hermetic tests do.
	parsed, err := url.Parse(imageServerURL)
	if err != nil {
		t.Fatalf("parse image server URL: %v", err)
	}
	guard := httpx.NewGuard(nil, nil, []string{parsed.Hostname()})
	limiter := httpx.NewLimiter(fake, httpx.Config{}, func(time.Duration) time.Duration { return 0 })
	breaker := httpx.NewBreaker(fake, httpx.BreakerConfig{})
	client := httpx.NewClient(fake, guard, limiter, breaker, httpx.ClientConfig{
		Provider: "test-image-server", UserAgent: "test",
	})

	jobStore, err := storetest.Open(t, fake, store.Config{Name: "jobs", Path: filepath.Join(directory, "jobs.db"), Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatalf("Open jobs: %v", err)
	}
	t.Cleanup(func() { _ = jobStore.Close() })
	jobsOwner, err := migrations.Jobs()
	if err != nil {
		t.Fatalf("migrations.Jobs: %v", err)
	}
	if err := store.Migrate(t.Context(), jobStore, backups, jobsOwner); err != nil {
		t.Fatalf("Migrate jobs: %v", err)
	}
	memFS := fsx.NewMem(fake)
	config := music.ArtworkJobConfig{
		Patience:  jobs.NewPatience(jobs.NewItemRetries(jobStore), fake),
		Artworks:  library.NewArtworks(libraryStore),
		CoverArt:  coverArt,
		HTTP:      client,
		FS:        memFS,
		ImagesDir: "/cache/images",
		Clock:     fake,
		Logger:    slog.New(slog.DiscardHandler),
	}
	if pictures != nil {
		config.Pictures, config.Roots = pictures, fakeArtworkRoots{}
	}
	if coverSources != nil {
		config.CoverSources = func() []string { return coverSources }
	}
	return music.NewArtworkJob(config), libraryStore, memFS
}

func TestArtworkJob_FetchesResizesAndRecordsEndToEnd(t *testing.T) {
	server := testImageServer(t)
	coverArt := &fakeCoverArt{urlByMBID: map[string]string{"release-1": server.URL + "/cover.png"}}
	job, opened, memFS := newArtworkJob(t, coverArt, server.URL)

	identity := library.NewIdentity(opened)
	workID := refineWithReleaseMBIDForArtworkJob(t, identity, "rg-1", "release-1")

	if err := job.Run(t.Context(), jobs.Job{Type: music.ArtworkJobType}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if coverArt.calls != 1 {
		t.Errorf("CoverArt fetched %d times, want 1", coverArt.calls)
	}

	artworks := library.NewArtworks(opened)
	remaining, err := artworks.NeedingArtwork(t.Context(), library.ArtworkAsk{Source: "release"}, 0, 10)
	if err != nil {
		t.Fatalf("NeedingArtwork: %v", err)
	}
	if len(remaining) != 0 {
		t.Errorf("NeedingArtwork after Run = %+v, want none left", remaining)
	}

	for _, size := range []string{"thumb", "small", "full"} {
		path := artwork.CoverPath("/cache/images", fmt.Sprintf("work-%d-cover-%s.webp", workID, size))
		info, err := memFS.Stat(path)
		if err != nil {
			t.Errorf("Stat(%s): %v, want the file written by the job", path, err)
			continue
		}
		if info.Size == 0 {
			t.Errorf("%s is empty, want real WebP bytes", path)
		}
	}
}

// A release Cover Art Archive has nothing for must not be treated as a failure
// worth retrying -- it is recorded nowhere, and simply asked about again later.
func TestArtworkJob_SkipsAReleaseWithNoCoverArtWithoutFailing(t *testing.T) {
	server := testImageServer(t)
	coverArt := &fakeCoverArt{urlByMBID: map[string]string{}}
	job, opened, _ := newArtworkJob(t, coverArt, server.URL)

	identity := library.NewIdentity(opened)
	refineWithReleaseMBIDForArtworkJob(t, identity, "rg-2", "release-2")

	if err := job.Run(t.Context(), jobs.Job{Type: music.ArtworkJobType}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if coverArt.calls != 1 {
		t.Errorf("CoverArt fetched %d times, want 1", coverArt.calls)
	}
}

func refineWithReleaseMBIDForArtworkJob(t *testing.T, identity library.Identity, releaseGroupMBID, releaseMBID string) int64 {
	t.Helper()
	_, err := identity.ResolveWorks(t.Context(), firstSeen, []library.WorkLink{{
		Provider: music.ProviderReleaseGroup, ExternalID: releaseGroupMBID, Confidence: 1.0,
		Work: library.WorkIdentity{MediaType: "music", CanonicalTitle: "KI Pecezinu", SortTitle: "ki pecezinu"},
		Edition: &library.EditionLink{
			Provider: music.ProviderRelease, ExternalID: releaseMBID, Confidence: 1.0,
			Edition: library.EditionIdentity{Kind: "unknown", Label: releaseMBID},
		},
	}})
	if err != nil {
		t.Fatalf("ResolveWorks: %v", err)
	}
	found, err := identity.PlaceholderEditions(t.Context(), 0, 10)
	if err != nil {
		t.Fatalf("PlaceholderEditions: %v", err)
	}
	for _, edition := range found {
		if edition.ExternalID != releaseMBID {
			continue
		}
		if err := identity.RefineEdition(t.Context(), firstSeen.Unix(), edition.EditionID, edition.WorkID,
			nil, "", "", library.EditionRefinement{Kind: "official"}, nil); err != nil {
			t.Fatalf("RefineEdition: %v", err)
		}
		return edition.WorkID
	}
	t.Fatalf("no placeholder edition found for %s", releaseMBID)
	return 0
}

// The sweep re-read the lowest twenty works still without a cover. Twenty
// releases the archive has no art for therefore came back forever, and nothing
// after them was ever reached -- why only 516 of a library's albums ever got
// covers. Bounded by a deadline so the old behaviour fails rather than hangs.
// A source with nothing for an album is not asked again every run: 680 coverless albums cost seven minutes a run.
func TestArtworkJob_AsksASourceThatHadNoCoverAgainOnlyAfterAWeek(t *testing.T) {
	server := testImageServer(t)
	coverArt := &fakeCoverArt{urlByMBID: map[string]string{}}
	pictures := &fakePictures{}
	fake := clock.NewFakeAtEpoch()
	job, opened, _ := newArtworkJobAt(t, fake, coverArt, server.URL, pictures)
	resolveWorkFromFile(t, opened, "rg-quiet", "Vela Morn/Quiet/01.flac")

	run := func() {
		t.Helper()
		if err := job.Run(t.Context(), jobs.Job{Type: music.ArtworkJobType}); err != nil {
			t.Fatalf("Run: %v", err)
		}
	}
	run()
	fake.Advance(6 * 24 * time.Hour)
	run()
	if got := [2]int{coverArt.releaseGroupCalls, len(pictures.asked)}; got != [2]int{1, 1} {
		t.Fatalf("within a week the archive and the file were asked %v times, want once each", got)
	}
	fake.Advance(2 * 24 * time.Hour)
	run()
	if got := [2]int{coverArt.releaseGroupCalls, len(pictures.asked)}; got != [2]int{2, 2} {
		t.Errorf("after a week the archive and the file were asked %v times in all, want twice each", got)
	}
}

func TestArtworkJob_ReachesPastAFullPageOfReleasesWithNoArt(t *testing.T) {
	server := testImageServer(t)
	coverArt := &fakeCoverArt{urlByMBID: map[string]string{"release-with-art": server.URL + "/cover.png"}}
	job, opened, _ := newArtworkJob(t, coverArt, server.URL)

	identity := library.NewIdentity(opened)
	for index := range 20 {
		refineWithReleaseMBIDForArtworkJob(t, identity, fmt.Sprintf("rg-bare-%d", index), fmt.Sprintf("release-bare-%d", index))
	}
	lastWorkID := refineWithReleaseMBIDForArtworkJob(t, identity, "rg-with-art", "release-with-art")

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := job.Run(ctx, jobs.Job{Type: music.ArtworkJobType}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if coverArt.calls != 21 {
		t.Errorf("CoverArt fetched %d times, want each of the 21 releases asked exactly once", coverArt.calls)
	}
	recorded, err := library.NewArtworks(opened).GetForWork(t.Context(), lastWorkID)
	if err != nil {
		t.Fatalf("GetForWork: %v", err)
	}
	if !recorded.Found {
		t.Fatal("the work after a full page of art-less releases never got its cover")
	}
}

// A wanted album discovered from a discography has a release group but no
// edition, so it has no release id to ask the archive about.
func TestArtworkJob_CoversAWorkWithOnlyAReleaseGroup(t *testing.T) {
	server := testImageServer(t)
	coverArt := &fakeCoverArt{urlByReleaseGroup: map[string]string{"rg-wanted": server.URL + "/cover.png"}}
	job, opened, _ := newArtworkJob(t, coverArt, server.URL)

	identity := library.NewIdentity(opened)
	resolved, err := identity.ResolveWorks(t.Context(), firstSeen, []library.WorkLink{{
		Provider: music.ProviderReleaseGroup, ExternalID: "rg-wanted", Confidence: 1.0,
		Work: library.WorkIdentity{MediaType: "music", CanonicalTitle: "Dumucamoko", SortTitle: "dumucamoko"},
	}})
	if err != nil {
		t.Fatalf("ResolveWorks: %v", err)
	}
	workID := resolved[0]

	if err := job.Run(t.Context(), jobs.Job{Type: music.ArtworkJobType}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	recorded, err := library.NewArtworks(opened).GetForWork(t.Context(), workID)
	if err != nil {
		t.Fatalf("GetForWork: %v", err)
	}
	if !recorded.Found {
		t.Fatal("a work with only a release group got no cover")
	}
}

// A release the archive has no art for may still belong to a release group
// that does, taken from one of its other releases.
func TestArtworkJob_FallsBackToTheReleaseGroupWhenTheReleaseHasNoArt(t *testing.T) {
	server := testImageServer(t)
	coverArt := &fakeCoverArt{urlByReleaseGroup: map[string]string{"rg-fallback": server.URL + "/cover.png"}}
	job, opened, _ := newArtworkJob(t, coverArt, server.URL)
	workID := refineWithReleaseMBIDForArtworkJob(t, library.NewIdentity(opened), "rg-fallback", "release-no-art")

	if err := job.Run(t.Context(), jobs.Job{Type: music.ArtworkJobType}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if coverArt.calls != 1 || coverArt.releaseGroupCalls != 1 {
		t.Errorf("calls = %d release, %d release group; want the release asked first, then its group",
			coverArt.calls, coverArt.releaseGroupCalls)
	}
	recorded, err := library.NewArtworks(opened).GetForWork(t.Context(), workID)
	if err != nil {
		t.Fatalf("GetForWork: %v", err)
	}
	if !recorded.Found {
		t.Fatal("the release group's art was never used")
	}
}

// resolveWorkFromFile stands in for a scan: one file on disk under root 1, and
// a work identification resolved from it.
func resolveWorkFromFile(t *testing.T, opened *store.Store, releaseGroupMBID, relPath string) int64 {
	t.Helper()
	registered, err := library.NewPhysical(opened).RegisterBatch(t.Context(), 1, []library.PhysicalFile{
		{RelPath: relPath, SizeBytes: 1, QuickHash: "hash-" + relPath, FirstSeenAt: firstSeen},
	})
	if err != nil {
		t.Fatalf("RegisterBatch: %v", err)
	}
	workIDs, err := library.NewIdentity(opened).ResolveWorks(t.Context(), firstSeen, []library.WorkLink{{
		Provider: music.ProviderReleaseGroup, ExternalID: releaseGroupMBID, Confidence: 1.0,
		Work:         library.WorkIdentity{MediaType: "music", CanonicalTitle: relPath, SortTitle: relPath},
		RootFolderID: 1, MediaObjectID: registered[0].MediaObjectID,
	}})
	if err != nil {
		t.Fatalf("ResolveWorks: %v", err)
	}
	return workIDs[0]
}

// The files carry their own cover art, including the ones with no MusicBrainz
// id at all; when the archive has nothing, that is the picture to show.
func TestArtworkJob_UsesTheCoverArtEmbeddedInTheFile(t *testing.T) {
	server := testImageServer(t)
	pictures := &fakePictures{byPath: map[string][]byte{"/music/Heka/Detisisu Binip/02.m4a": testPNG(t)}}
	job, opened, memFS := newArtworkJobReadingPictures(t, &fakeCoverArt{}, server.URL, pictures)
	workID := resolveWorkFromFile(t, opened, "rg-no-archive-art", "Heka/Detisisu Binip/02.m4a")

	if err := job.Run(t.Context(), jobs.Job{Type: music.ArtworkJobType}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	recorded, err := library.NewArtworks(opened).GetForWork(t.Context(), workID)
	if err != nil {
		t.Fatalf("GetForWork: %v", err)
	}
	if !recorded.Found {
		t.Fatal("the embedded picture was never used")
	}
	for _, size := range []string{"thumb", "small", "full"} {
		path := artwork.CoverPath("/cache/images", recorded.CacheKey+"-"+size+".webp")
		if _, err := memFS.Stat(path); err != nil {
			t.Errorf("%s was not written: %v", path, err)
		}
	}
}

// Archive art is the more exact image, so a work it covers never has its file read.
func TestArtworkJob_PrefersTheArchiveOverTheEmbeddedPicture(t *testing.T) {
	server := testImageServer(t)
	pictures := &fakePictures{byPath: map[string][]byte{}}
	coverArt := &fakeCoverArt{urlByReleaseGroup: map[string]string{"rg-archived": server.URL + "/cover.png"}}
	job, opened, _ := newArtworkJobReadingPictures(t, coverArt, server.URL, pictures)
	resolveWorkFromFile(t, opened, "rg-archived", "P!po/Kovalune/01.m4a")

	if err := job.Run(t.Context(), jobs.Job{Type: music.ArtworkJobType}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(pictures.asked) != 0 {
		t.Errorf("embedded pictures read for %v, want none once the archive covered the work", pictures.asked)
	}
}

// The configured cover order (2026-09-24): with the files first and the archive switched off, a
// work's embedded picture is used and the archive is never asked.
func TestArtworkJob_FollowsTheConfiguredCoverSources(t *testing.T) {
	server := testImageServer(t)
	pictures := &fakePictures{byPath: map[string][]byte{"/music/P!po/Kovalune/01.m4a": testPNG(t)}}
	coverArt := &fakeCoverArt{urlByReleaseGroup: map[string]string{"rg-archived": server.URL + "/cover.png"}}
	job, opened, _ := newArtworkJobReadingPictures(t, coverArt, server.URL, pictures, settings.CoverSourceEmbedded)
	resolveWorkFromFile(t, opened, "rg-archived", "P!po/Kovalune/01.m4a")

	if err := job.Run(t.Context(), jobs.Job{Type: music.ArtworkJobType}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if coverArt.calls+coverArt.releaseGroupCalls != 0 {
		t.Errorf("the archive was asked %d times while switched off", coverArt.calls+coverArt.releaseGroupCalls)
	}
	if len(pictures.asked) != 1 {
		t.Errorf("embedded pictures read for %v, want the one file", pictures.asked)
	}
}

// Each cover is a lookup and a download of several megabytes: a batch's lookups overlap.
func TestArtworkJob_FetchesABatchsCoversConcurrently(t *testing.T) {
	server := testImageServer(t)
	// No archive art: the lookups overlap without downloads, which would wait on the fake clock.
	coverArt := &fakeCoverArt{urlByMBID: map[string]string{}, arrived: make(chan struct{})}
	job, opened, _ := newArtworkJob(t, coverArt, server.URL)
	identity := library.NewIdentity(opened)
	for index := range 4 {
		refineWithReleaseMBIDForArtworkJob(t, identity, fmt.Sprintf("rg-%d", index), fmt.Sprintf("release-%d", index))
	}

	if err := job.Run(t.Context(), jobs.Job{Type: music.ArtworkJobType}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if coverArt.most < 2 || coverArt.calls != 4 {
		t.Errorf("at most %d lookups at once over %d calls, want overlapping lookups, each release once", coverArt.most, coverArt.calls)
	}
}

// An image the decoder rejects fails the same way next time, so it waits out the week.
func TestArtworkJob_AnUndecodableImageIsRememberedAsAMiss(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("this is not a picture"))
	}))
	t.Cleanup(server.Close)
	coverArt := &fakeCoverArt{urlByMBID: map[string]string{"release-1": server.URL + "/garbage.png"}}
	job, opened, _ := newArtworkJob(t, coverArt, server.URL)
	refineWithReleaseMBIDForArtworkJob(t, library.NewIdentity(opened), "rg-1", "release-1")

	// A run that keeps asking for the same picture never ends; the deadline turns that into a failure.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for range 2 {
		if err := job.Run(ctx, jobs.Job{Type: music.ArtworkJobType}); err != nil {
			t.Fatalf("Run: %v", err)
		}
	}
	if coverArt.calls != 1 {
		t.Errorf("the archive was asked %d times over two runs, want once", coverArt.calls)
	}
}

// A credited artist whose picture address is known but whose picture is not there yet gets it from the sweep; an address
// that no longer answers is noted as looked for, so the sweep moves on.
func TestArtworkJob_SweepFetchesTheKnownPortraitsOfArtistsWithoutOneAndMarksADeadAddress(t *testing.T) {
	server := testImageServer(t)
	job, opened, _ := newArtworkJob(t, &fakeCoverArt{}, server.URL)
	for _, statement := range []string{
		`INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (1, 'music', 'Album', 'album', 0, 0)`,
		`INSERT INTO person (id, name, sort_name, fields_json, added_at) VALUES
		  (1, 'Alive', 'alive', '{"image_url":"` + server.URL + `/cover.png"}', 0),
		  (2, 'Dead', 'dead', '{"image_url":"` + server.URL + `/missing.png"}', 0)`,
		`INSERT INTO credit (person_id, work_id, role) VALUES (1, 1, 'artist'), (2, 1, 'artist')`,
	} {
		if _, err := opened.WriteDB().ExecContext(t.Context(), statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	if err := job.Run(t.Context(), jobs.Job{Type: music.ArtworkJobType}); err != nil {
		t.Fatal(err)
	}
	artworks := library.NewArtworks(opened)
	if alive, err := artworks.GetForPerson(t.Context(), 1); err != nil || !alive.Found {
		t.Errorf("the reachable portrait = %+v, %v; want it recorded", alive, err)
	}
	if source, _ := artworks.SourceOf(t.Context(), "person", 1); source != server.URL+"/cover.png" {
		t.Errorf("recorded source = %q, want the portrait's address", source)
	}
	if dead, err := artworks.GetForPerson(t.Context(), 2); err != nil || dead.Found {
		t.Errorf("the dead address = %+v, %v; want no picture", dead, err)
	}
	if left, err := artworks.MusicPeopleWithUnfetchedImage(t.Context(), 0, 10); err != nil || len(left) != 0 {
		t.Errorf("still to fetch = %+v, %v; want none, the dead one marked", left, err)
	}
}

// A host that refuses a portrait for now says nothing about the picture: it is asked again a day later, not written off.
func TestArtworkJob_ARefusedPortraitIsAskedAgainADayLater(t *testing.T) {
	asked := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked++
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(server.Close)
	fake := clock.NewFakeAtEpoch()
	job, opened, _ := newArtworkJobAt(t, fake, &fakeCoverArt{}, server.URL, nil)
	for _, statement := range []string{
		`INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (1, 'music', 'Album', 'album', 0, 0)`,
		`INSERT INTO person (id, name, sort_name, fields_json, added_at) VALUES (1, 'Heka', 'heka', '{"image_url":"` + server.URL + `/photo.png"}', 0)`,
		`INSERT INTO credit (person_id, work_id, role) VALUES (1, 1, 'artist')`,
	} {
		if _, err := opened.WriteDB().ExecContext(t.Context(), statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	for run, want := range []int{1, 1, 2} {
		if run == 2 {
			fake.Advance(25 * time.Hour)
		}
		if err := job.Run(t.Context(), jobs.Job{Type: music.ArtworkJobType}); err != nil {
			t.Fatal(err)
		}
		if asked != want {
			t.Errorf("after run %d the portrait was asked for %d times, want %d", run+1, asked, want)
		}
	}
}

func TestArtworkJob_AnAlbumWhoseLookupFailedWaitsADayBeforeItIsAskedAgain(t *testing.T) {
	server := testImageServer(t)
	coverArt := &fakeCoverArt{urlByMBID: map[string]string{}, failing: errors.New("archive is down")}
	fake := clock.NewFakeAtEpoch()
	job, opened, _ := newArtworkJobAt(t, fake, coverArt, server.URL, nil)
	refineWithReleaseMBIDForArtworkJob(t, library.NewIdentity(opened), "rg-3", "release-3")
	run := func() {
		t.Helper()
		if err := job.Run(t.Context(), jobs.Job{Type: music.ArtworkJobType}); err != nil {
			t.Fatalf("Run: %v", err)
		}
	}
	run()
	run()
	if coverArt.calls != 1 {
		t.Fatalf("the failing album was asked %d times in a row, want once", coverArt.calls)
	}
	fake.Advance(25 * time.Hour)
	run()
	if coverArt.calls != 2 {
		t.Errorf("the failing album was asked %d times a day later, want twice in all", coverArt.calls)
	}
}

// A paused source has said nothing, so nothing is noted as having no cover.
func TestArtworkJob_APausedSourceRecordsNoMiss(t *testing.T) {
	server := testImageServer(t)
	coverArt := &fakeCoverArt{failing: &httpx.OpenError{Provider: "coverartarchive"}}
	job, opened, _ := newArtworkJob(t, coverArt, server.URL)
	refineWithReleaseMBIDForArtworkJob(t, library.NewIdentity(opened), "rg-paused", "release-paused")

	for range 2 {
		if err := job.Run(t.Context(), jobs.Job{Type: music.ArtworkJobType}); err != nil {
			t.Fatal(err)
		}
	}
	// Asked again at once: neither a miss nor a failure holds the album back.
	if coverArt.calls != 2 {
		t.Errorf("calls = %d, want the album asked on both runs", coverArt.calls)
	}
}
