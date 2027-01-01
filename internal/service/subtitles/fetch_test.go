package subtitles

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/subtitlefile"
	"github.com/makearr/Solarr/internal/metadata/subtitleprovider"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

type fakeProvider struct {
	key      string
	found    []subtitleprovider.Candidate
	searches int
	asked    subtitleprovider.Query
	fail     bool
	// refuse turns every download away, as a spent quota does.
	refuse bool
}

func (p *fakeProvider) Key() string { return p.key }
func (p *fakeProvider) Search(_ context.Context, query subtitleprovider.Query) ([]subtitleprovider.Candidate, error) {
	p.asked = query
	p.searches++
	if p.fail {
		return nil, errors.New("down")
	}
	return p.found, nil
}
func (p *fakeProvider) Download(_ context.Context, c subtitleprovider.Candidate) (subtitleprovider.Subtitle, error) {
	if p.refuse {
		return subtitleprovider.Subtitle{}, subtitleprovider.ErrUnauthorized
	}
	return subtitleprovider.Subtitle{Name: "x.srt", Data: []byte("subtitle " + c.ID)}, nil
}

type fakeProviders []subtitleprovider.Provider

func (f fakeProviders) Enabled(context.Context) ([]subtitleprovider.Provider, error) { return f, nil }

type fakeTracks struct {
	blocked  map[string]bool
	replaced []library.SubtitleTrack
}

func (f *fakeTracks) ReplaceTracks(_ context.Context, _ int64, tracks []library.SubtitleTrack) error {
	f.replaced = tracks
	return nil
}
func (f *fakeTracks) Blocked(context.Context, int64) (map[string]bool, error) { return f.blocked, nil }
func (f *fakeTracks) Block(_ context.Context, _ int64, provider, id string, _ int64) error {
	f.blocked[provider+"/"+id] = true
	return nil
}

func newFetcher(t *testing.T, providers ...subtitleprovider.Provider) (*Fetcher, *fakeTracks, fsx.FS) {
	t.Helper()
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	if err := fsys.MkdirAll("/lib/Invented Film (2010)", 0o755); err != nil {
		t.Fatal(err)
	}
	video, err := fsys.Create("/lib/Invented Film (2010)/Invented Film (2010).mkv")
	if err != nil {
		t.Fatal(err)
	}
	_ = video.Close()
	tracks := &fakeTracks{blocked: map[string]bool{}}
	return &Fetcher{
		Providers: fakeProviders(providers), Tracks: tracks, FS: fsys, Clock: clock.NewFakeAtEpoch(),
		AbsolutePath: func(_ int64, rel string) (string, bool) { return "/lib/" + rel, true },
	}, tracks, fsys
}

var film = library.VideoFile{MediaObjectID: 5, Title: "Invented Film", Year: 2010, RootFolderID: 1, IMDb: 12345, TMDb: 603, RelPath: "Invented Film (2010)/Invented Film (2010).mkv"}

// The best allowed subtitle across providers is written beside the video under the companion naming and recorded as a track;
// a rejected one is never chosen again, and a second search inside the cache window does not ask the provider again.
func TestFetcher_ChoosesTheBestAllowedWritesItAndSkipsWhatWasRejected(t *testing.T) {
	good := subtitleprovider.Candidate{Provider: "a", ID: "1", Language: "en", HashMatch: true, FeatureTitle: "Invented Film", FeatureYear: 2010}
	other := subtitleprovider.Candidate{Provider: "a", ID: "2", Language: "en", FeatureTitle: "Invented Film", FeatureYear: 2010}
	a := &fakeProvider{key: "a", found: []subtitleprovider.Candidate{other, good}}
	down := &fakeProvider{key: "b", fail: true}
	fetcher, tracks, fsys := newFetcher(t, a, down)

	candidates, failed, err := fetcher.Search(t.Context(), film, "en", false, subtitlefile.Policy{})
	if err != nil {
		t.Fatal(err)
	}
	if len(failed) != 1 || failed[0] != "b" {
		t.Errorf("failed = %v, want [b]", failed)
	}
	best, ok := Best(candidates, 60)
	if !ok || best.ID != "1" || best.Decision.Score != 60 {
		t.Fatalf("best = %+v ok=%v", best, ok)
	}
	if _, ok := Best(candidates, 70); ok {
		t.Error("nothing reaches 70")
	}
	fetcher.ReadOnly = func(int64) bool { return true }
	if _, err := fetcher.Fetch(t.Context(), film, best, nil); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("on a read-only root: err = %v, want ErrReadOnly", err)
	}
	fetcher.ReadOnly = nil
	track, err := fetcher.Fetch(t.Context(), film, best, nil)
	if err != nil {
		t.Fatal(err)
	}
	if track.FileName != "Invented Film (2010).en.srt" || !track.Sidecar || len(tracks.replaced) != 1 {
		t.Errorf("track = %+v, recorded %+v", track, tracks.replaced)
	}
	if _, err := fsys.Stat("/lib/Invented Film (2010)/Invented Film (2010).en.srt"); err != nil {
		t.Errorf("the sidecar is not beside the video: %v", err)
	}
	if _, err := fetcher.Fetch(t.Context(), film, best, nil); !errors.Is(err, ErrExists) {
		t.Errorf("fetching over an existing file: %v", err)
	}

	if err := fetcher.Reject(t.Context(), film.MediaObjectID, "a", "1"); err != nil {
		t.Fatal(err)
	}
	candidates, _, err = fetcher.Search(t.Context(), film, "en", false, subtitlefile.Policy{})
	if err != nil {
		t.Fatal(err)
	}
	if candidates[0].ID != "2" || candidates[len(candidates)-1].Decision.Rejected != RejectBlocked {
		t.Errorf("after the rejection: %+v", candidates)
	}
	if a.asked.IMDb != 12345 || a.asked.TMDb != 603 || a.asked.Year != 2010 {
		t.Errorf("query carried %+v, want the work's ids and year", a.asked)
	}
	if a.searches != 1 {
		t.Errorf("provider asked %d times, want once (cache)", a.searches)
	}
}

func TestSidecarName(t *testing.T) {
	if got := SidecarName("Show/S01/Show S01E01.mkv", "de", true, true, ".SRT"); got != "Show S01E01.de.forced.hi.srt" {
		t.Errorf("name = %q", got)
	}
}

func writeSidecar(t *testing.T, fsys fsx.FS, name, text string) {
	t.Helper()
	file, err := fsys.Create("/lib/Invented Film (2010)/" + name)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = file.Write([]byte(text))
	_ = file.Close()
}

func readSidecar(t *testing.T, fsys fsx.FS, name string) string {
	t.Helper()
	file, err := fsys.Open("/lib/Invented Film (2010)/" + name)
	if err != nil {
		return ""
	}
	defer func() { _ = file.Close() }()
	data := make([]byte, 64)
	count, _ := file.Read(data)
	return string(data[:count])
}

const sidecarEnglish = "Invented Film (2010).en.srt"

func upgradeFixture(t *testing.T) (*Fetcher, *fakeTracks, fsx.FS, *[]string) {
	t.Helper()
	fetcher, tracks, fsys := newFetcher(t, &fakeProvider{key: "a"})
	writeSidecar(t, fsys, sidecarEnglish, "old")
	var recycled []string
	fetcher.Recycle = func(_ context.Context, _ library.VideoFile, sidecarPath string) error {
		recycled = append(recycled, sidecarPath)
		return fsys.Remove(sidecarPath)
	}
	return fetcher, tracks, fsys, &recycled
}

var betterEnglish = Candidate{Candidate: subtitleprovider.Candidate{Provider: "a", ID: "new", Language: "en"}, Decision: Decision{Score: 80}}

// A Solarr-downloaded sidecar beaten strictly by score goes to the recycle bin and the new one takes its name.
func TestFetcher_UpgradeReplacesADownloadedSidecarThroughTheRecycleBin(t *testing.T) {
	fetcher, tracks, fsys, recycled := upgradeFixture(t)
	old := library.SubtitleTrack{Sidecar: true, FileName: sidecarEnglish, Language: "en", Provider: "a", Score: 60}

	track, err := fetcher.Upgrade(t.Context(), film, betterEnglish, []library.SubtitleTrack{old}, old)
	if err != nil {
		t.Fatal(err)
	}
	if got := readSidecar(t, fsys, sidecarEnglish); got != "subtitle new" {
		t.Errorf("sidecar holds %q, want the new subtitle", got)
	}
	if len(*recycled) != 1 || (*recycled)[0] != "/lib/Invented Film (2010)/"+sidecarEnglish {
		t.Errorf("recycled = %v", *recycled)
	}
	want := []library.SubtitleTrack{{Sidecar: true, FileName: sidecarEnglish, Language: "en", Format: "srt", Provider: "a", Score: 80}}
	if !reflect.DeepEqual(tracks.replaced, want) || track.Score != 80 {
		t.Errorf("recorded %+v, want %+v", tracks.replaced, want)
	}
}

// A tie keeps the incumbent, and a person's own sidecar of the same name is never replaced, by the job or a manual pick.
func TestFetcher_UpgradeKeepsTiesAndNeverTouchesAPersonsOwnSidecar(t *testing.T) {
	fetcher, _, fsys, recycled := upgradeFixture(t)
	old := library.SubtitleTrack{Sidecar: true, FileName: sidecarEnglish, Language: "en", Provider: "a", Score: 80}
	if _, err := fetcher.Upgrade(t.Context(), film, betterEnglish, []library.SubtitleTrack{old}, old); !errors.Is(err, ErrExists) {
		t.Errorf("a tie: %v, want ErrExists", err)
	}
	own := library.SubtitleTrack{Sidecar: true, FileName: sidecarEnglish, Language: "en"}
	if _, err := fetcher.Fetch(t.Context(), film, betterEnglish, []library.SubtitleTrack{own}); !errors.Is(err, ErrExists) {
		t.Errorf("a person's own sidecar: %v, want ErrExists", err)
	}
	manual := betterEnglish
	manual.Manual = true
	if _, err := fetcher.Fetch(t.Context(), film, manual, []library.SubtitleTrack{own}); !errors.Is(err, ErrExists) {
		t.Errorf("a manual pick over a person's own sidecar: %v, want ErrExists", err)
	}
	if _, err := fetcher.Fetch(t.Context(), film, betterEnglish, []library.SubtitleTrack{{Sidecar: true, FileName: sidecarEnglish, Language: "en"}}); !errors.Is(err, ErrExists) {
		t.Errorf("unrecorded provider: %v", err)
	}
	if got := readSidecar(t, fsys, sidecarEnglish); got != "old" || len(*recycled) != 0 {
		t.Errorf("sidecar %q recycled %v, want untouched", got, *recycled)
	}
}

// A manual pick replaces a downloaded sidecar whatever the scores, and is recorded as never to be upgraded.
func TestFetcher_AManualPickReplacesADownloadedSidecarAndIsNotUpgradedLater(t *testing.T) {
	fetcher, tracks, _, _ := upgradeFixture(t)
	old := library.SubtitleTrack{Sidecar: true, FileName: sidecarEnglish, Language: "en", Provider: "a", Score: 90}
	manual := betterEnglish
	manual.Manual = true
	manual.Decision.Score = 0
	if _, err := fetcher.Fetch(t.Context(), film, manual, []library.SubtitleTrack{old}); err != nil {
		t.Fatal(err)
	}
	if len(tracks.replaced) != 1 || tracks.replaced[0].Score != maxScore {
		t.Errorf("recorded %+v", tracks.replaced)
	}
}

// If the old file cannot be recycled nothing is written over it, and the half-written partial is gone.
func TestFetcher_UpgradeNeverLosesTheOldSubtitleBeforeTheNewIsInPlace(t *testing.T) {
	fetcher, tracks, fsys, _ := upgradeFixture(t)
	fetcher.Recycle = func(context.Context, library.VideoFile, string) error { return errors.New("bin full") }
	old := library.SubtitleTrack{Sidecar: true, FileName: sidecarEnglish, Language: "en", Provider: "a", Score: 60}
	if _, err := fetcher.Upgrade(t.Context(), film, betterEnglish, []library.SubtitleTrack{old}, old); err == nil {
		t.Fatal("upgrade succeeded though the old file could not be recycled")
	}
	if got := readSidecar(t, fsys, sidecarEnglish); got != "old" {
		t.Errorf("sidecar holds %q, want the old subtitle", got)
	}
	if _, err := fsys.Stat("/lib/Invented Film (2010)/" + sidecarEnglish + ".part"); err == nil {
		t.Error("a partial file was left behind")
	}
	if tracks.replaced != nil {
		t.Errorf("tracks recorded %+v", tracks.replaced)
	}
}
