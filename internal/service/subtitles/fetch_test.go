package subtitles

import (
	"context"
	"errors"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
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

	candidates, failed, err := fetcher.Search(t.Context(), film, "en", false, "any")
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
	candidates, _, err = fetcher.Search(t.Context(), film, "en", false, "any")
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
