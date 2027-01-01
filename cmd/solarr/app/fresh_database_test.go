package app

import (
	"context"
	"crypto/sha256"
	"io/fs"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/platform/paginate"
)

// taggedTool answers what each file of the invented library carries and records every write asked of it.
type taggedTool struct {
	tags   map[string]mediatool.Tags
	mu     sync.Mutex
	edited []string
}

func (f *taggedTool) Available(context.Context) error { return nil }

func (f *taggedTool) ReadTags(_ context.Context, paths []string) ([]mediatool.Probe, error) {
	probes := make([]mediatool.Probe, 0, len(paths))
	for _, path := range paths {
		probes = append(probes, mediatool.Probe{Path: path, Tags: f.tags[path], Measured: mediatool.Measured{
			FormatName: "flac", AudioCodec: "flac", Duration: 3 * time.Minute, SampleRate: 44100, BitDepth: 16, Channels: 2,
		}})
	}
	return probes, nil
}

func (f *taggedTool) WriteTags(_ context.Context, edits []mediatool.TagEdit) ([]mediatool.TagResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, edit := range edits {
		f.edited = append(f.edited, edit.Path)
	}
	return make([]mediatool.TagResult, len(edits)), nil
}

func (f *taggedTool) AudioStreamMD5(context.Context, string) (string, error) { return "unchanged", nil }

func (f *taggedTool) Fingerprint(_ context.Context, paths []string) ([]mediatool.Fingerprint, error) {
	return make([]mediatool.Fingerprint, len(paths)), nil
}

type fileState struct {
	sum      [32]byte
	modified time.Time
}

func filesUnder(t *testing.T, root string) map[string]fileState {
	t.Helper()
	found := map[string]fileState{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		found[strings.TrimPrefix(path, root)] = fileState{sum: sha256.Sum256(content), modified: info.ModTime()}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	return found
}

// waitForTheQueue waits until no job is running or due; a job put off until later counts as done.
func waitForTheQueue(t *testing.T, queue *jobs.Queue) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Minute)
	for quiet := 0; quiet < 3; {
		busy := ""
		for _, state := range []jobs.State{jobs.StateLeased, jobs.StateRunning, jobs.StatePending} {
			page, err := queue.ListPage(t.Context(), jobs.Visibility{System: true}, state, paginate.Cursor{}, 500)
			if err != nil {
				t.Fatalf("list jobs: %v", err)
			}
			for _, job := range page.Items {
				if state != jobs.StatePending || !job.RunAfter.After(time.Now()) {
					busy = string(job.Type)
				}
			}
		}
		if busy == "" {
			quiet++
		} else {
			quiet = 0
		}
		if time.Now().After(deadline) {
			t.Fatalf("still busy with %s", busy)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// unreachableProviders stops asking a provider after its first failure, unpaced: nothing here can be reached, and the
// real pacing and backoff took most of the run and made it time out on a loaded machine.
func unreachableProviders(p *process) {
	p.outboundOnce.Do(func() {
		wall := clock.NewSystem()
		p.outboundShared = outbound{limiter: httpx.NewLimiter(wall, httpx.Config{}, nil), breaker: httpx.NewBreaker(wall, httpx.BreakerConfig{FailureThreshold: 1})}
	})
}

// Fresh databases over a library that is already in order move nothing: every registered task runs once and every
// file keeps its path, its bytes and its time (SoulSync #904).
func TestAFreshDatabaseOverAnOrganisedRootMovesNothing(t *testing.T) {
	root := t.TempDir()
	tool := &taggedTool{tags: map[string]mediatool.Tags{}}
	written := time.Date(2020, 3, 4, 5, 6, 7, 0, time.UTC)
	write := func(relative string, tags mediatool.Tags) {
		path := filepath.Join(root, relative)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("invented audio "+relative), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, written, written); err != nil {
			t.Fatal(err)
		}
		tool.tags[path] = tags
	}
	tagged := func(artist, album, title, number string) mediatool.Tags {
		return mediatool.Tags{"artist": artist, "albumartist": artist, "album": album, "title": title, "track": number, "date": "2011",
			"musicbrainz_releasegroupid": "aaaaaaaa-0000-4000-8000-000000000001", "musicbrainz_albumid": "aaaaaaaa-0000-4000-8000-000000000002",
			"musicbrainz_releasetrackid": "aaaaaaaa-0000-4000-8000-00000000000" + number, "musicbrainz_artistid": "aaaaaaaa-0000-4000-8000-000000000009"}
	}
	write("Zel Varan/Night Harbour (2011)/Zel Varan - 01 - Tide.flac", tagged("Zel Varan", "Night Harbour", "Tide", "1"))
	write("Zel Varan/Night Harbour (2011)/Zel Varan - 02 - Lantern.flac", tagged("Zel Varan", "Night Harbour", "Lantern", "2"))
	write("Zel Varan/Night Harbour (2011)/cover.jpg", nil)
	write("Orla Penn/Paper Kites (2014)/01 Kite.flac", mediatool.Tags{"artist": "Orla Penn", "album": "Paper Kites", "title": "Kite", "track": "1"})
	write("Orla Penn/Paper Kites (2014)/01 Kite.lrc", nil)
	write("loose/untagged_recording.flac", nil)
	// The two files the seeded album below places on its tracks: named unlike the naming format and carrying no tags.
	seeded := [2]string{"Amber Lanterns/first light.flac", "Amber Lanterns/low tide.flac"}
	write(seeded[0], nil)
	write(seeded[1], nil)
	before := filesUnder(t, root)

	server := newGoldenServerUsing(t, tool, unreachableProviders)
	running, ctx := server.process, t.Context()
	// Nothing may leave this test: every outbound call goes to a closed port.
	if err := running.cache.SetNetworkSettings(ctx, clock.NewSystem(), settings.NetworkSettings{Port: 8686, ProxyEnabled: true, ProxyURL: "http://127.0.0.1:1"}, netip.MustParseAddr("127.0.0.1")); err != nil {
		t.Fatalf("SetNetworkSettings: %v", err)
	}
	category, err := running.cache.CreateCategory(ctx, "music", "Music", 10)
	if err != nil {
		t.Fatal(err)
	}
	folder, err := running.cache.CreateRootFolder(ctx, root, "Music")
	if err != nil {
		t.Fatal(err)
	}
	if err := running.cache.AttachRootFolder(ctx, settings.CategoryRoot{CategoryID: category.ID, RootFolderID: folder.ID, Weight: 1, AcceptsNew: true}); err != nil {
		t.Fatal(err)
	}
	dispatching, stop := context.WithCancel(ctx)
	stopped := make(chan struct{})
	go func() { defer close(stopped); running.dispatcher.Run(dispatching) }()
	t.Cleanup(func() { stop(); <-stopped })

	tasks := running.buildTaskRegistry().InRegistrationOrder()
	runEveryTask := func() {
		t.Helper()
		for _, task := range tasks {
			enqueue := task.Enqueue
			if task.RunFull != nil {
				enqueue = task.RunFull
			} else if task.EnqueueManual != nil {
				enqueue = task.EnqueueManual
			}
			if _, err := enqueue(ctx); err != nil {
				t.Logf("task %s: %v", task.Key, err)
			}
			waitForTheQueue(t, running.queue)
		}
	}
	runEveryTask()
	// With no network the scan finds no tracklists; an album with placed tracks gives the second round something to rename.
	server.seedAlbum(ctx, t, goldenLibraries{music: category.ID, musicRoot: folder.ID, albumFiles: seeded, placeAlbumFiles: true})
	runEveryTask()

	works := server.get(t, "/works?category="+strconv.FormatInt(category.ID, 10))
	for _, adopted := range []string{"Night Harbour", "Quiet Orchards"} {
		if !strings.Contains(string(works), adopted) {
			t.Errorf("%s was not adopted, so the run proves nothing: %s", adopted, works)
		}
	}
	if after := filesUnder(t, root); !reflect.DeepEqual(after, before) {
		t.Errorf("the library changed:\nbefore %v\nafter  %v", slices.Sorted(maps.Keys(before)), slices.Sorted(maps.Keys(after)))
	}
	if len(tool.edited) != 0 {
		t.Errorf("tag writes were asked for %v", tool.edited)
	}
}
