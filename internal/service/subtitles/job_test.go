package subtitles

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/metadata/subtitleprovider"
)

// A run writes the best subtitle for each wanted language of each file lacking one, leaves a file whose candidates all
// score under the profile's minimum, and a run that finds nothing missing writes nothing.
func TestJob_FetchesWhatTheProfileWantsAndNothingBelowTheMinimum(t *testing.T) {
	provider := &fakeProvider{key: "a", found: []subtitleprovider.Candidate{
		{Provider: "a", ID: "good", Language: "en", HashMatch: true, FeatureTitle: "Invented Film", FeatureYear: 2010},
	}}
	fetcher, tracks, fsys := newFetcher(t, provider)
	profile := settings.SubtitleProfile{CategoryID: 5, Enabled: true, Languages: []string{"en", "de"}, MinScore: 60}
	files := fakeFiles{film}
	job := &Job{
		Profiles: fakeProfiles{profile}, Fetcher: fetcher, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Lister: Lister{Profiles: fakeProfiles{profile}, Files: files, Roots: func(int64) []int64 { return []int64{1} }},
	}

	if err := job.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if _, err := fsys.Stat("/lib/Invented Film (2010)/Invented Film (2010).en.srt"); err != nil {
		t.Errorf("the wanted English subtitle was not written: %v", err)
	}
	if _, err := fsys.Stat("/lib/Invented Film (2010)/Invented Film (2010).de.srt"); err == nil {
		t.Error("a German subtitle was written though no candidate is German")
	}
	if len(tracks.replaced) != 1 || tracks.replaced[0].Language != "en" {
		t.Errorf("recorded tracks = %+v", tracks.replaced)
	}

	// Release likeness alone is below the minimum when the profile asks for more.
	strict := profile
	strict.MinScore = 90
	provider.found = []subtitleprovider.Candidate{{Provider: "a", ID: "weak", Language: "de", FeatureTitle: "Invented Film", FeatureYear: 2010}}
	job.Profiles, job.Lister.Profiles = fakeProfiles{strict}, fakeProfiles{strict}
	job.resume = nil
	other := fakeFiles{{MediaObjectID: 6, Title: "Invented Film", Year: 2010, RootFolderID: 1, RelPath: "Invented Film (2010)/Invented Film (2010).mkv", Tracks: []library.SubtitleTrack{{Language: "en"}}}}
	job.Lister.Files = other
	fetcher.cache = nil
	if err := job.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if _, err := fsys.Stat("/lib/Invented Film (2010)/Invented Film (2010).de.srt"); err == nil {
		t.Error("a candidate below the minimum was written")
	}
}

// After the missing pass the job looks again for a better subtitle than each Solarr-downloaded one and swaps it in.
func TestJob_UpgradesADownloadedSidecarOnABetterScore(t *testing.T) {
	provider := &fakeProvider{key: "a", found: []subtitleprovider.Candidate{
		{Provider: "a", ID: "better", Language: "en", HashMatch: true, FeatureTitle: "Invented Film", FeatureYear: 2010},
	}}
	fetcher, tracks, fsys := newFetcher(t, provider)
	writeSidecar(t, fsys, sidecarEnglish, "old")
	fetcher.Recycle = func(_ context.Context, _ library.VideoFile, sidecarPath string) error {
		return fsys.Remove(sidecarPath)
	}
	profile := settings.SubtitleProfile{CategoryID: 5, Enabled: true, Languages: []string{"en"}, MinScore: 20}
	file := film
	file.Tracks = []library.SubtitleTrack{{Sidecar: true, FileName: sidecarEnglish, Language: "en", Provider: "a", Score: 20}}
	job := &Job{
		Profiles: fakeProfiles{profile}, Fetcher: fetcher, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Lister: Lister{Profiles: fakeProfiles{profile}, Files: fakeFiles{file}, Roots: func(int64) []int64 { return []int64{1} }},
	}
	if err := job.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if got := readSidecar(t, fsys, sidecarEnglish); got != "subtitle better" {
		t.Errorf("sidecar holds %q, want the better subtitle", got)
	}
	if len(tracks.replaced) != 1 || tracks.replaced[0].Score != 60 {
		t.Errorf("recorded %+v", tracks.replaced)
	}
}

// A provider whose quota is spent is left out for the rest of the run; the next best of another provider is taken.
func TestJob_GoesOnWithoutAProviderThatRefusesTheDownload(t *testing.T) {
	offer := func(provider string, hash bool) []subtitleprovider.Candidate {
		return []subtitleprovider.Candidate{{Provider: provider, ID: "x", Language: "en", HashMatch: hash, FeatureTitle: "Invented Film", FeatureYear: 2010}}
	}
	spent := &fakeProvider{key: "spent", found: offer("spent", true), refuse: true}
	other := &fakeProvider{key: "other", found: offer("other", false)}
	fetcher, tracks, _ := newFetcher(t, spent, other)
	profile := settings.SubtitleProfile{CategoryID: 5, Enabled: true, Languages: []string{"en"}, MinScore: 20}
	job := &Job{
		Profiles: fakeProfiles{profile}, Fetcher: fetcher, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Lister: Lister{Profiles: fakeProfiles{profile}, Files: fakeFiles{film}, Roots: func(int64) []int64 { return []int64{1} }},
	}
	if err := job.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if len(tracks.replaced) != 1 || tracks.replaced[0].Provider != "other" {
		t.Errorf("recorded %+v, want the other provider's subtitle", tracks.replaced)
	}
}

func TestRunState_EndsOnceEveryProviderRefused(t *testing.T) {
	run := &runState{providers: 2, refused: map[string]bool{"a": true}}
	if run.finished() {
		t.Error("ended with a provider left")
	}
	run.refused["b"] = true
	if !run.finished() {
		t.Error("went on with every provider refusing")
	}
}

// A downloaded subtitle of the kind the profile asks for second is replaced by the first kind, whatever the scores; the
// fallback rule takes a normal one over one for the hearing impaired that scores higher.
func TestJob_UpgradesToTheKindTheProfileAsksForFirst(t *testing.T) {
	provider := &fakeProvider{key: "a", found: []subtitleprovider.Candidate{
		{Provider: "a", ID: "hi", Language: "en", HearingImpaired: true, HashMatch: true, FeatureTitle: "Invented Film", FeatureYear: 2010},
		{Provider: "a", ID: "normal", Language: "en", FeatureTitle: "Invented Film", FeatureYear: 2010},
	}}
	fetcher, tracks, fsys := newFetcher(t, provider)
	const sidecarHearing = "Invented Film (2010).en.hi.srt"
	writeSidecar(t, fsys, sidecarHearing, "old")
	fetcher.Recycle = func(_ context.Context, _ library.VideoFile, sidecarPath string) error {
		return fsys.Remove(sidecarPath)
	}
	profile := settings.SubtitleProfile{CategoryID: 5, Enabled: true, Languages: []string{"en"}, MinScore: 20}
	file := film
	file.Tracks = []library.SubtitleTrack{{Sidecar: true, FileName: sidecarHearing, Language: "en", HearingImpaired: true, Provider: "a", Score: 60}}
	job := &Job{
		Profiles: fakeProfiles{profile}, Fetcher: fetcher, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Lister: Lister{Profiles: fakeProfiles{profile}, Files: fakeFiles{file}, Roots: func(int64) []int64 { return []int64{1} }, Policies: noForced},
	}
	if err := job.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if len(tracks.replaced) != 1 || tracks.replaced[0].HearingImpaired || tracks.replaced[0].Score >= 60 {
		t.Errorf("recorded %+v, want the normal one that scores lower", tracks.replaced)
	}
	if _, err := fsys.Stat("/lib/Invented Film (2010)/" + sidecarHearing); err == nil {
		t.Error("the replaced sidecar is still there")
	}
}
