package apiserver_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/api/auth"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/httpx"
	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/internal/platform/pathmatch"
	"github.com/makearr/Solarr/internal/platform/previewstore"
	"github.com/makearr/Solarr/internal/platform/secrets"
	"github.com/makearr/Solarr/internal/service/federation"
)

// instance is one in-process Solarr with its pairing side, served over a real listener.
type instance struct {
	authFixture
	service *federation.Service
	handler http.Handler
	url     string
	// key lets another instance in, as its administrator hands it over.
	key secrets.Secret
}

func newInstance(t *testing.T, id string, options ...func(*federation.Config, *apiserver.Config)) instance {
	t.Helper()
	fixture := newAuthFixture(t, apiserver.AuthLocal)
	cipher, err := secrets.New([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	fixture.cache.EnableSecrets(cipher)
	wall := clock.NewSystem()
	if err := fixture.cache.EnsureIdentity(t.Context(), wall, id, nil); err != nil {
		t.Fatal(err)
	}
	limiter := httpx.NewLimiter(wall, httpx.Config{}, nil)
	breaker := httpx.NewBreaker(wall, httpx.BreakerConfig{FailureThreshold: math.MaxInt32})
	paired := federation.Config{
		Settings: fixture.cache, Clock: wall, Name: func() string { return id },
		Dial: func(dialing federation.Dialing) (federation.Remote, error) {
			return instancelink.New(instancelink.Config{
				BaseURL: dialing.BaseURL, Key: dialing.Key, Clock: wall, Limiter: limiter, Breaker: breaker,
				Transport: dialing.Transport, Timeout: dialing.Timeout, InstanceID: id,
			})
		},
		NewKey: auth.GenerateAPIKey,
	}
	served := apiserver.Config{Clock: fixture.clock}
	for _, option := range options {
		option(&paired, &served)
	}
	service := federation.New(paired)
	server, err := apiserver.New(apiserver.Config{
		FS:       served.FS,
		Playback: served.Playback, PreviewsDir: served.PreviewsDir,
		Bind: "127.0.0.1", BaseURL: "/", Checker: fakeChecker{}, TVProviders: fakeTVProviders{}, Events: fixture.bus,
		Clock: served.Clock, Logger: slog.New(slog.DiscardHandler), Federation: service,
		Auth: apiserver.AuthConfig{
			Mode: apiserver.AuthLocal, Sessions: auth.NewSessions([]byte("0123456789abcdef0123456789abcdef"), fixture.clock, time.Hour),
			Transport: testTransport(t), Settings: fixture.cache, Clock: fixture.clock,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	listening := httptest.NewServer(server.Handler())
	t.Cleanup(listening.Close)
	key, hash, err := auth.GenerateAPIKey()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.cache.CreateAPIKey(t.Context(), wall, settings.NewAPIKey{
		UserID: fixture.admin.ID, Name: "for another instance", Hash: hash, Key: key, Purpose: settings.KeyFederation,
	}); err != nil {
		t.Fatal(err)
	}
	return instance{authFixture: fixture, service: service, handler: server.Handler(), url: listening.URL, key: key}
}

func (i instance) peer(t *testing.T) settings.Peer {
	t.Helper()
	peers := i.cache.Snapshot().Peers()
	if len(peers) != 1 {
		t.Fatalf("peers = %+v", peers)
	}
	return peers[0]
}

// One side adds, the other approves, and both are then active, online, and served.
func TestPairing(t *testing.T) {
	here, there := newInstance(t, "here"), newInstance(t, "there")
	if _, err := here.service.Add(t.Context(), there.url, there.key, here.url, here.admin.ID); err != nil {
		t.Fatal(err)
	}
	if here.peer(t).State != settings.PeerWaiting || there.peer(t).State != settings.PeerOffered {
		t.Fatalf("states %s / %s", here.peer(t).State, there.peer(t).State)
	}
	// Not approved yet: the key alone is served nothing but the hello.
	if _, found := there.service.PeerFor(there.peer(t).InboundKeyID, "here"); found {
		t.Error("an offered pairing is served")
	}
	if err := there.service.Approve(t.Context(), there.peer(t).ID); err != nil {
		t.Fatal(err)
	}
	if here.peer(t).State != settings.PeerActive || there.peer(t).State != settings.PeerActive {
		t.Fatalf("states %s / %s", here.peer(t).State, there.peer(t).State)
	}
	if !there.service.Online(there.peer(t).ID) {
		t.Error("the approving side reads as offline until the next presence round")
	}
	here.service.Presence(t.Context())
	there.service.Presence(t.Context())
	if !here.service.Online(here.peer(t).ID) || !there.service.Online(there.peer(t).ID) {
		t.Error("not online after a presence round")
	}
	if _, found := there.service.PeerFor(there.peer(t).InboundKeyID, "somebody-else"); found {
		t.Error("another instance id is served with the same key")
	}
	// Removing takes the key made for the pairing, and keeps the one a person made.
	before := here.peer(t).InboundKeyID
	if err := here.service.Remove(t.Context(), here.peer(t).ID); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := here.cache.InboundKey(t.Context(), before); err == nil {
		t.Error("the pairing's key outlived it")
	}
}

// Declining removes the request; adding oneself is refused.
func TestPairingRefusals(t *testing.T) {
	here, there := newInstance(t, "here"), newInstance(t, "there")
	if _, err := here.service.Add(t.Context(), here.url, here.key, "", here.admin.ID); !errors.Is(err, instancelink.ErrSelf) {
		t.Errorf("adding oneself = %v", err)
	}
	if _, err := here.service.Add(t.Context(), there.url, there.key, here.url, here.admin.ID); err != nil {
		t.Fatal(err)
	}
	if err := there.service.Remove(t.Context(), there.peer(t).ID); err != nil {
		t.Fatal(err)
	}
	if len(there.cache.Snapshot().Peers()) != 0 {
		t.Error("declined request stayed")
	}
	// Declining took the key that only this pairing used, so it lets nobody in any more.
	if _, err := here.service.Add(t.Context(), there.url, there.key, here.url, here.admin.ID); !errors.Is(err, instancelink.ErrRefused) {
		t.Errorf("adding with a declined key = %v", err)
	}
}

// One direction is enough (R6): the side that cannot be connected to adds, learns of the approval by asking, and then
// fetches the calls made to it.
func TestPairingOverOneDirection(t *testing.T) {
	hidden, reachable := newInstance(t, "hidden"), newInstance(t, "reachable")
	if _, err := hidden.service.Add(t.Context(), reachable.url, reachable.key, "", hidden.admin.ID); err != nil {
		t.Fatal(err)
	}
	if err := reachable.service.Approve(t.Context(), reachable.peer(t).ID); err != nil {
		t.Fatal(err)
	}
	if hidden.peer(t).State != settings.PeerWaiting {
		t.Fatalf("hidden is %s before asking again", hidden.peer(t).State)
	}
	hidden.service.Presence(t.Context())
	if hidden.peer(t).State != settings.PeerActive {
		t.Fatalf("hidden is %s", hidden.peer(t).State)
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		hidden.service.Run(ctx, hidden.handler)
	}()
	defer func() { stop(); <-done }()
	// No administrator's key is ever sent over the reverse link.
	if _, err := reachable.service.Secrets(t.Context(), reachable.peer(t).ID, "a-key", true); !errors.Is(err, instancelink.ErrNoDirect) {
		t.Errorf("secrets of a hidden instance = %v", err)
	}
	link := reachable.service.Link(reachable.peer(t).ID)
	for waited := 0; !link.Open(); waited++ {
		if waited > 500 {
			t.Fatal("the hidden side never polled")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// The first poll is greeted over at once, without waiting for a round of greetings.
	var status instancelink.PeerStatus
	for range 500 {
		if status = reachable.service.Status(reachable.peer(t).ID); status.Online {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !status.Online || !status.Reverse {
		t.Errorf("status = %+v", status)
	}
}

// The peer's folder is found here by its files, and its library is then suggested for the one on the same folder.
func TestPeerFoldersAndLibraries(t *testing.T) {
	content := []byte("some film")
	disk := fsx.NewMem(clock.NewFakeAtEpoch())
	if err := disk.MkdirAll("/library/films", 0o755); err != nil {
		t.Fatal(err)
	}
	file, err := disk.Create("/library/films/one.mkv")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	sum, err := library.QuickHash(disk, "/library/films/one.mkv", int64(len(content)))
	if err != nil {
		t.Fatal(err)
	}
	catalog := func(samples ...pathmatch.Sample) func(*federation.Config, *apiserver.Config) {
		return func(paired *federation.Config, served *apiserver.Config) {
			paired.Catalog, paired.FS, paired.Hash = fakeCatalog{samples}, disk, library.QuickHash
			served.FS, served.PreviewsDir = disk, "/previews"
			served.Playback = &fakePlayback{files: []apiserver.PlaybackFile{{MediaObjectID: 1, AbsolutePath: "/library/films/one.mkv", RootFolderID: 1}}}
		}
	}
	here := newInstance(t, "here", catalog())
	// Where "there" writes its proof: its /data/films is this /library/films until a case below says otherwise.
	mounted := "/library/films"
	there := newInstance(t, "there", catalog(pathmatch.Sample{RelPath: "one.mkv", SizeBytes: int64(len(content)), QuickHash: sum}),
		func(paired *federation.Config, served *apiserver.Config) {
			// It waits between two looks for a proof, which a stopped clock never ends.
			served.Clock = clock.NewSystem()
			paired.Prove = func(settings.RootFolder) *pathmatch.Proof {
				if mounted == "" {
					return nil
				}
				proof, err := pathmatch.Prover{FS: disk, Clock: clock.NewSystem(), BinDir: "recycle-bin"}.Write(mounted)
				if err != nil {
					t.Error(err)
				}
				return &proof
			}
		})
	attach := func(on instance, path string) int64 {
		t.Helper()
		category := on.cache.Snapshot().Categories()[0]
		root, err := on.cache.CreateRootFolder(t.Context(), path, "")
		if err != nil {
			t.Fatal(err)
		}
		if err := on.cache.AttachRootFolder(t.Context(), settings.CategoryRoot{CategoryID: category.ID, RootFolderID: root.ID, AcceptsNew: true}); err != nil {
			t.Fatal(err)
		}
		return category.ID
	}
	mine, theirs := attach(here, "/library/films"), attach(there, "/data/films")
	if _, err := here.service.Add(t.Context(), there.url, there.key, here.url, here.admin.ID); err != nil {
		t.Fatal(err)
	}
	if err := there.service.Approve(t.Context(), there.peer(t).ID); err != nil {
		t.Fatal(err)
	}
	here.service.Presence(t.Context())

	peerID := here.peer(t).ID
	paths, err := here.cache.PeerPaths(t.Context(), peerID)
	if err != nil || len(paths) != 1 || paths[0].State != settings.PeerPathShared || paths[0].LocalPath != "/library/films" {
		t.Fatalf("folders %+v, %v", paths, err)
	}
	// The same content in another folder is a copy; without a proof nobody can say either way.
	for _, one := range []struct {
		mounted string
		state   settings.PeerPathState
		local   string
	}{{"/data/films", settings.PeerPathUnique, ""}, {"", settings.PeerPathUnknown, ""}, {"/library/films", settings.PeerPathShared, "/library/films"}} {
		mounted = one.mounted
		if _, err := here.service.Detected(t.Context(), peerID, true); err != nil {
			t.Fatal(err)
		}
		paths, err := here.cache.PeerPaths(t.Context(), peerID)
		if err != nil || len(paths) != 1 || paths[0].State != one.state || paths[0].LocalPath != one.local || paths[0].Confirmed != (one.local != "") {
			t.Errorf("proof at %q: %+v, %v", one.mounted, paths, err)
		}
	}
	// A folder mapped by hand is the person's word, and says whether the proof bears it out.
	byHand := paths[0]
	byHand.Source, byHand.Confirmed = settings.PeerPathManual, false
	if err := here.cache.SetPeerPath(t.Context(), byHand); err != nil {
		t.Fatal(err)
	}
	for _, mounted = range []string{"/library/films", "/data/films"} {
		if _, err := here.service.Detected(t.Context(), peerID, true); err != nil {
			t.Fatal(err)
		}
		paths, err := here.cache.PeerPaths(t.Context(), peerID)
		if err != nil || len(paths) != 1 || paths[0].State != settings.PeerPathShared || paths[0].Confirmed != (mounted == "/library/films") {
			t.Errorf("by hand, proof at %q: %+v, %v", mounted, paths, err)
		}
	}
	mounted = "/library/films"
	// Asked over the link whether it sees what was just written beside our copy, the peer looks beside its own.
	for folder, want := range map[string]bool{"/library/films": true, "/data/films": false} {
		prover := pathmatch.Prover{FS: disk, Clock: clock.NewSystem()}
		proof, err := prover.Write(folder)
		if err != nil {
			t.Fatal(err)
		}
		if seen, err := here.service.SeesBeside(t.Context(), peerID, 1, proof); err != nil || seen != want {
			t.Errorf("beside, written in %s: %t, %v", folder, seen, err)
		}
		prover.Remove(folder, proof)
	}
	found, err := here.service.Detected(t.Context(), peerID, false)
	if err != nil {
		t.Fatal(err)
	}
	at := slices.IndexFunc(found.Libraries, func(one instancelink.RemoteLibrary) bool { return one.ID == theirs })
	if at < 0 {
		t.Fatalf("libraries %+v", found.Libraries)
	}
	want := []instancelink.Suggestion{{CategoryID: mine, Reasons: []string{"name", "folder"}}}
	if got := found.Libraries[at].Suggestions; !reflect.DeepEqual(got, want) {
		t.Errorf("suggestions %+v, want %+v", got, want)
	}
	if len(here.cache.Snapshot().PeerLibraries()) != 0 {
		t.Error("a suggestion linked something")
	}

	// File facts and preview pictures, over the wire.
	key := instancelink.FileKey{Size: 7, QuickHash: "aa"}
	phash := uint64(1<<63 + 5)
	facts := here.service.AskFacts(t.Context(), []instancelink.FileKey{key})
	wantFacts := []federation.PeerFact{{PeerID: peerID, FileFact: instancelink.FileFact{FileKey: key, MediaObjectID: 1, StashPhash: &phash, Fingerprint: []byte{1, 2}, StashPhashVersion: 1}}}
	if !reflect.DeepEqual(facts, wantFacts) {
		t.Errorf("facts = %+v", facts)
	}
	if err := disk.MkdirAll(previewstore.Folder("/previews", 1), 0o755); err != nil {
		t.Fatal(err)
	}
	picture, err := disk.Create(previewstore.Path("/previews", 1, previewstore.Frame, ".webp"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := picture.Write([]byte("a frame")); err != nil {
		t.Fatal(err)
	}
	if err := picture.Close(); err != nil {
		t.Fatal(err)
	}
	data, contentType, ok := here.service.FetchPreview(t.Context(), peerID, 1, previewstore.Frame)
	if !ok || string(data) != "a frame" || contentType != "image/webp" {
		t.Errorf("preview = %q %q %v", data, contentType, ok)
	}
	if _, _, ok := here.service.FetchPreview(t.Context(), peerID, 1, previewstore.Sheet); ok || !here.service.Online(peerID) {
		t.Errorf("a missing preview: found %v, online %v", ok, here.service.Online(peerID))
	}

	// What the peer has and is getting, with a release it is about to send counted as getting.
	options := here.peer(t)
	options.FetchFiles = true
	if err := here.cache.SetPeerOptions(t.Context(), options); err != nil {
		t.Fatal(err)
	}
	release := there.service.Claim(11, []string{"s01e03"})
	item := instancelink.Item{MediaType: "tv", ExternalIDs: map[string]string{"tmdb": "1"}, MediaRef: ""}
	want1 := []federation.PeerHaving{{PeerID: peerID, InstanceID: "there", Having: instancelink.Having{
		Files:        []instancelink.HeldFile{{MediaObjectID: 1, FileKey: instancelink.FileKey{Size: 7, QuickHash: "aa"}, RootFolderID: 1, RelPath: "one.mkv", Parts: []string{"s01e01"}}},
		GettingParts: []string{"s01e02", "s01e03"}}}}
	if got := here.service.AskHave(t.Context(), item); !reflect.DeepEqual(got, want1) {
		t.Errorf("having = %+v", got)
	}
	release()
	if got := here.service.AskHave(t.Context(), item); len(got) != 1 || !reflect.DeepEqual(got[0].GettingParts, []string{"s01e02"}) {
		t.Errorf("after the claim = %+v", got)
	}

	// The file itself, from the start and from a byte on.
	for from, wantBody := range map[int64]string{0: string(content), 2: string(content[2:])} {
		incoming, err := here.service.OpenFile(t.Context(), peerID, 1, from)
		if err != nil {
			t.Fatalf("from %d: %v", from, err)
		}
		body, err := io.ReadAll(incoming.Body)
		_ = incoming.Body.Close()
		if err != nil || string(body) != wantBody || incoming.Size != int64(len(content)) {
			t.Errorf("from %d: %q of %d, %v", from, body, incoming.Size, err)
		}
	}

	// Switched off on the answering side, nothing is told.
	paired := there.peer(t)
	paired.ShareFacts = false
	if err := there.cache.SetPeerOptions(t.Context(), paired); err != nil {
		t.Fatal(err)
	}
	if facts := here.service.AskFacts(t.Context(), []instancelink.FileKey{key}); len(facts) != 0 {
		t.Errorf("facts told though not shared: %+v", facts)
	}
}

type fakeCatalog struct{ samples []pathmatch.Sample }

func (c fakeCatalog) Sample(context.Context, int64, int) ([]pathmatch.Sample, error) {
	return c.samples, nil
}
func (fakeCatalog) WorkCount(context.Context, int64) (int64, error) { return 1, nil }
func (fakeCatalog) SampleWorks(context.Context, int64, int) ([]map[string]string, error) {
	return []map[string]string{{"tmdb": "1"}}, nil
}
func (fakeCatalog) Facts(_ context.Context, keys []instancelink.FileKey, roots []int64) ([]instancelink.FileFact, error) {
	if len(roots) == 0 {
		return nil, nil
	}
	facts := make([]instancelink.FileFact, len(keys))
	for at, key := range keys {
		phash := uint64(1<<63 + 5)
		facts[at] = instancelink.FileFact{FileKey: key, MediaObjectID: int64(at + 1), StashPhash: &phash, Fingerprint: []byte{1, 2}, StashPhashVersion: 1}
	}
	return facts, nil
}
func (fakeCatalog) Having(_ context.Context, item instancelink.Item, categories []int64) (instancelink.Having, []int64, error) {
	if len(categories) == 0 || item.ExternalIDs["tmdb"] != "1" {
		return instancelink.Having{}, nil, nil
	}
	return instancelink.Having{Files: []instancelink.HeldFile{{MediaObjectID: 1, FileKey: instancelink.FileKey{Size: 7, QuickHash: "aa"}, RootFolderID: 1, RelPath: "one.mkv", Parts: []string{"s01e01"}}},
		GettingParts: []string{"s01e02"}}, []int64{11}, nil
}
func (fakeCatalog) Changes(_ context.Context, _, after int64) ([]instancelink.ChangedWork, error) {
	if after >= 3 {
		return nil, nil
	}
	return []instancelink.ChangedWork{{ID: 9, Seq: 3}}, nil
}
func (fakeCatalog) Works(context.Context, int64, []int64) ([]instancelink.Work, error) {
	value := "Example"
	return []instancelink.Work{{ID: 9, MediaType: "music", Title: "Example", Year: 1999, ExternalIDs: map[string]string{"musicbrainz": "x"}, Monitored: true,
		Fields: []instancelink.Field{{Field: "title", Provider: "musicbrainz", Value: &value, FetchedAt: 5}}, Tags: []string{"kept"}}}, nil
}
func (fakeCatalog) Followed(context.Context, int64) ([]instancelink.Followed, error) {
	return []instancelink.Followed{{ExternalIDs: map[string]string{"musicbrainz": "p"}}}, nil
}
func (fakeCatalog) Removed(_ context.Context, _, after int64) ([]instancelink.Removal, error) {
	if after >= 4 {
		return nil, nil
	}
	return []instancelink.Removal{{Seq: 4, ExternalIDs: map[string]string{"musicbrainz": "r"}}}, nil
}
func (fakeCatalog) Waves(context.Context) ([]instancelink.HeldRemovals, error) { return nil, nil }
func (fakeCatalog) DecideWave(context.Context, instancelink.HeldRemovals, bool) (bool, error) {
	return false, nil
}
func (fakeCatalog) Watched(context.Context, int64, int64, int64) (instancelink.WatchPage, error) {
	return instancelink.WatchPage{Rows: []instancelink.Watch{{UserID: 1, ExternalIDs: map[string]string{"musicbrainz": "x"}, MediaRef: "1-1", Played: true, UpdatedAt: 5}}}, nil
}
func (fakeCatalog) Fetched(context.Context, int64) (int64, int64, error) { return 2, 30, nil }
func (fakeCatalog) Compare(context.Context, int64, int64, string, string, int64) (instancelink.Compared, error) {
	return instancelink.Compared{}, nil
}

func (fakeCatalog) Skipped(_ context.Context, _, _ int64, afterTitle string, afterID int64) (instancelink.Skipped, error) {
	return instancelink.Skipped{
		Titles: []instancelink.SkippedTitle{{PeerWorkID: afterID + 1, Title: afterTitle + "a title", Year: 2001, Reason: "declined"}}, Declined: 1, FilesPending: 2,
	}, nil
}
func (fakeCatalog) SkipAgain(_ context.Context, _, _, peerWorkID int64) error {
	if peerWorkID != 7 {
		return instancelink.ErrNoSkipped
	}
	return nil
}
func (fakeCatalog) PairFetches(context.Context, int64, int64) (instancelink.PairFetches, error) {
	return instancelink.PairFetches{Files: 4, Bytes: 900, Pending: 1}, nil
}
func (fakeCatalog) RetryTransfers(context.Context, int64) (int, error) { return 0, nil }

func (fakeCatalog) Transfers(context.Context) ([]instancelink.Transfer, error) {
	return []instancelink.Transfer{{WorkID: 4, Title: "The Lantern Keeper", File: "01.flac", SizeBytes: 10, ReceivedBytes: 3}}, nil
}
func (fakeCatalog) LibrariesHolding(_ context.Context, works []map[string]string) ([][]int64, error) {
	return make([][]int64, len(works)), nil
}

// A paired instance sees the libraries the account behind its key may read, and no other (G12).
func TestPeerSeesOnlyItsKeysLibraries(t *testing.T) {
	catalog := func(paired *federation.Config, _ *apiserver.Config) { paired.Catalog = fakeCatalog{} }
	here, there := newInstance(t, "here"), newInstance(t, "there", catalog)
	key, hash, err := auth.GenerateAPIKey()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := there.cache.CreateAPIKey(t.Context(), clock.NewSystem(), settings.NewAPIKey{
		UserID: there.housemate.ID, Name: "limited", Hash: hash, Key: key, Purpose: settings.KeyFederation,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := here.service.Add(t.Context(), there.url, key, here.url, here.admin.ID); err != nil {
		t.Fatal(err)
	}
	if err := there.service.Approve(t.Context(), there.peer(t).ID); err != nil {
		t.Fatal(err)
	}
	ask := func(path, instanceID string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodGet, "/api/v1"+path, nil)
		request.Header.Set("X-Api-Key", key.Reveal())
		request.Header.Set(instancelink.HeaderInstance, instanceID)
		recorded := httptest.NewRecorder()
		there.handler.ServeHTTP(recorded, request)
		return recorded
	}
	listed := ask("/federation/libraries", "here")
	var answer struct{ Libraries []struct{ Name string } }
	if err := json.Unmarshal(listed.Body.Bytes(), &answer); err != nil || listed.Code != http.StatusOK {
		t.Fatalf("%d %s", listed.Code, listed.Body)
	}
	if len(answer.Libraries) != 1 || answer.Libraries[0].Name != "Music" {
		t.Errorf("libraries %+v", answer.Libraries)
	}
	hidden := there.cache.Snapshot().Categories()[1]
	if got := ask(fmt.Sprintf("/federation/libraries/%d/sample", hidden.ID), "here"); got.Code != http.StatusNotFound {
		t.Errorf("a hidden library's sample = %d", got.Code)
	}
	for _, path := range []string{"changes", "followed", "removals"} {
		if got := ask(fmt.Sprintf("/federation/libraries/%d/%s", hidden.ID, path), "here"); got.Code != http.StatusNotFound {
			t.Errorf("a hidden library's %s = %d", path, got.Code)
		}
	}
	wall := clock.NewSystem()
	remote, err := instancelink.New(instancelink.Config{BaseURL: there.url, Key: key, Clock: wall, InstanceID: "here",
		Limiter: httpx.NewLimiter(wall, httpx.Config{}, nil), Breaker: httpx.NewBreaker(wall, httpx.BreakerConfig{FailureThreshold: math.MaxInt32})})
	if err != nil {
		t.Fatal(err)
	}
	music := there.cache.Snapshot().Categories()[0].ID
	changed, err := remote.Changes(t.Context(), music, 0)
	if err != nil || !reflect.DeepEqual(changed, []instancelink.ChangedWork{{ID: 9, Seq: 3}}) {
		t.Errorf("changes %+v, %v", changed, err)
	}
	if changed, err := remote.Changes(t.Context(), music, 3); err != nil || len(changed) != 0 {
		t.Errorf("changes after the last %+v, %v", changed, err)
	}
	works, err := remote.Works(t.Context(), music, []int64{9})
	want, _ := fakeCatalog{}.Works(t.Context(), music, nil)
	if err != nil || !reflect.DeepEqual(works, want) {
		t.Errorf("works %+v, %v", works, err)
	}
	people, err := remote.Followed(t.Context(), music)
	if err != nil || len(people) != 1 || people[0].ExternalIDs["musicbrainz"] != "p" {
		t.Errorf("followed %+v, %v", people, err)
	}
	removals, err := remote.Removals(t.Context(), music, 0)
	if err != nil || len(removals) != 1 || removals[0].Seq != 4 || removals[0].ExternalIDs["musicbrainz"] != "r" {
		t.Errorf("removals %+v, %v", removals, err)
	}
	// What this side chose for the pair: its new files are asked to be fetched, its removals stay here.
	if err := there.cache.SetPeerLibrary(t.Context(), settings.PeerLibrary{PeerID: there.peer(t).ID, CategoryID: music, PeerCategoryID: 2,
		Direction: settings.PeerDirectionServe, Files: settings.PeerFilesNone, Acquire: settings.PeerAcquireEither, SendNew: true, KeepRemovals: true}); err != nil {
		t.Fatal(err)
	}
	if changed, err := remote.Changes(t.Context(), music, 0); err != nil || !reflect.DeepEqual(changed, []instancelink.ChangedWork{{ID: 9, Seq: 3, Send: true}}) {
		t.Errorf("changes of a pair that sends %+v, %v", changed, err)
	}
	if removed, err := remote.Removals(t.Context(), music, 0); err != nil || len(removed) != 1 || removed[0].Seq != 4 || len(removed[0].ExternalIDs) != 0 {
		t.Errorf("removals kept here %+v, %v", removed, err)
	}
	// Watch state only where the pairing shares it.
	for _, path := range []string{"/federation/users", fmt.Sprintf("/federation/libraries/%d/playback", music)} {
		if got := ask(path, "here"); got.Code != http.StatusForbidden {
			t.Errorf("%s without the switch = %d", path, got.Code)
		}
	}
	shared := there.peer(t)
	shared.SyncWatch = true
	if err := there.cache.SetPeerOptions(t.Context(), shared); err != nil {
		t.Fatal(err)
	}
	accounts, err := remote.Accounts(t.Context())
	if err != nil || len(accounts) == 0 {
		t.Errorf("accounts %+v, %v", accounts, err)
	}
	page, err := remote.Watched(t.Context(), music, 0, 0)
	if err != nil || len(page.Rows) != 1 || !page.Rows[0].Played || page.Rows[0].MediaRef != "1-1" {
		t.Errorf("watched %+v, %v", page, err)
	}
	if got := ask(fmt.Sprintf("/federation/libraries/%d/playback", hidden.ID), "here"); got.Code != http.StatusNotFound {
		t.Errorf("a hidden library's watch state = %d", got.Code)
	}
	document, err := remote.Export(t.Context())
	if err != nil || !strings.Contains(document, "quality_profiles") || strings.Contains(document, "root_folders") || strings.Contains(document, "settings:") {
		t.Errorf("export %v:\n%s", err, document)
	}
	if err := remote.Notify(t.Context(), music); err != nil {
		t.Errorf("notify: %v", err)
	}
	if got := ask("/federation/libraries", "somebody-else"); got.Code != http.StatusForbidden {
		t.Errorf("an unpaired caller = %d", got.Code)
	}
}

// A miss here is answered by a peer's cache: at once when it has it, after a wait while it is still fetching, and not
// at all when the answer is older than asked for, sharing is off, or the peer is down (G16).
func TestPeerMetadata(t *testing.T) {
	stored := map[string]instancelink.CachedAnswer{"kept": {Source: "tmdb", Body: "{}", FetchedAt: time.Now().Add(-time.Hour)}}
	var mu sync.Mutex
	here := newInstance(t, "here")
	there := newInstance(t, "there", func(paired *federation.Config, served *apiserver.Config) {
		// Answers are only taken from a peer whose clock agrees.
		served.Clock = clock.NewSystem()
		paired.Answers = func(_ context.Context, _, id string) (instancelink.CachedAnswer, bool) {
			mu.Lock()
			defer mu.Unlock()
			answer, found := stored[id]
			return answer, found
		}
	})
	if _, err := here.service.Add(t.Context(), there.url, there.key, here.url, here.admin.ID); err != nil {
		t.Fatal(err)
	}
	if err := there.service.Approve(t.Context(), there.peer(t).ID); err != nil {
		t.Fatal(err)
	}
	here.service.Presence(t.Context())

	if answer, found := here.service.Ask(t.Context(), "kind", "kept", 2*time.Hour); !found || answer.Source != "tmdb" || answer.Body != "{}" {
		t.Errorf("kept = %+v %v", answer, found)
	}
	if _, found := here.service.Ask(t.Context(), "kind", "kept", time.Minute); found {
		t.Error("an answer older than asked for was taken")
	}
	if _, found := here.service.Ask(t.Context(), "kind", "absent", 0); found {
		t.Error("an absent key was answered")
	}
	done := there.service.Fetching("kind", "coming")
	go func() {
		time.Sleep(500 * time.Millisecond)
		mu.Lock()
		stored["coming"] = instancelink.CachedAnswer{Source: "tvdb", Body: "[]", FetchedAt: time.Now()}
		mu.Unlock()
		done()
	}()
	if answer, found := here.service.Ask(t.Context(), "kind", "coming", 0); !found || answer.Source != "tvdb" {
		t.Errorf("coming = %+v %v", answer, found)
	}
	if got := here.service.Borrowed(here.peer(t).ID); got != (federation.Borrowing{Answered: 2, Missed: 2, Waited: 1}) {
		t.Errorf("counted %+v", got)
	}

	peer := there.peer(t)
	peer.ShareMetadata = false
	if err := there.cache.SetPeerOptions(t.Context(), peer); err != nil {
		t.Fatal(err)
	}
	if _, found := here.service.Ask(t.Context(), "kind", "kept", 0); found {
		t.Error("answered although sharing is off there")
	}
	// Being told that one thing is not shared says nothing against the key.
	if status := here.service.Status(here.peer(t).ID); status.Refused || !status.Online {
		t.Errorf("after a refused question the pairing reads %+v", status)
	}
}

// The files on their way are an administrator's to see.
func TestPeerTransfers_AnAdministratorSeesThem(t *testing.T) {
	here := newInstance(t, "here", func(paired *federation.Config, _ *apiserver.Config) { paired.Catalog = fakeCatalog{} })
	as := func(username string) *httptest.ResponseRecorder {
		login := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"username":"`+username+`","password":"`+testPassword+`"}`))
		session := httptest.NewRecorder()
		here.handler.ServeHTTP(session, login)
		request := httptest.NewRequest(http.MethodGet, "/api/v1/peers/transfers", nil)
		for _, cookie := range session.Result().Cookies() {
			request.AddCookie(cookie)
		}
		recorded := httptest.NewRecorder()
		here.handler.ServeHTTP(recorded, request)
		return recorded
	}
	if listed := as("avs"); listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), `"received_bytes":3`) {
		t.Errorf("%d %s", listed.Code, listed.Body)
	}
	if got := as("housemate"); got.Code != http.StatusForbidden {
		t.Errorf("another user = %d", got.Code)
	}
}

// A folder attached to a library that copies a paired one starts a sync; any other attach does not.
func TestAttachRootFolder_SyncsACopiedLibrary(t *testing.T) {
	for files, want := range map[settings.PeerFiles]int{settings.PeerFilesAll: 1, settings.PeerFilesWanted: 0} {
		t.Run(string(files), func(t *testing.T) {
			started := 0
			here := newInstance(t, "here", func(paired *federation.Config, _ *apiserver.Config) {
				paired.Notified = func(int64) { started++ }
			})
			there := newInstance(t, "there")
			if _, err := here.service.Add(t.Context(), there.url, there.key, here.url, here.admin.ID); err != nil {
				t.Fatal(err)
			}
			category := here.cache.Snapshot().Categories()[0].ID
			if err := here.cache.SetPeerLibrary(t.Context(), settings.PeerLibrary{PeerID: here.peer(t).ID, CategoryID: category, PeerCategoryID: 1,
				PeerName: "Music", Direction: settings.PeerDirectionPull, Files: files, Acquire: settings.PeerAcquireEither}); err != nil {
				t.Fatal(err)
			}
			root, err := here.cache.CreateRootFolder(t.Context(), "/library/copied", "")
			if err != nil {
				t.Fatal(err)
			}
			login := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"username":"avs","password":"`+testPassword+`"}`))
			session := httptest.NewRecorder()
			here.handler.ServeHTTP(session, login)
			request := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/v1/categories/%d/rootfolders", category),
				strings.NewReader(fmt.Sprintf(`{"root_folder_id":%d}`, root.ID)))
			for _, cookie := range session.Result().Cookies() {
				request.AddCookie(cookie)
			}
			recorded := httptest.NewRecorder()
			here.handler.ServeHTTP(recorded, request)
			if recorded.Code != http.StatusOK || started != want {
				t.Errorf("%d %s, started %d", recorded.Code, recorded.Body, started)
			}
		})
	}
}

// A peer that starts answering is noticed once per absence, and what it reads is remembered.
func TestPresence_NoticesAReturningPeerAndItsPulls(t *testing.T) {
	returned := 0
	here := newInstance(t, "here", func(paired *federation.Config, _ *apiserver.Config) {
		paired.Returned = func(int64) { returned++ }
	})
	there := newInstance(t, "there", func(paired *federation.Config, _ *apiserver.Config) { paired.Catalog = fakeCatalog{} })
	if _, err := here.service.Add(t.Context(), there.url, there.key, here.url, here.admin.ID); err != nil {
		t.Fatal(err)
	}
	if err := there.service.Approve(t.Context(), there.peer(t).ID); err != nil {
		t.Fatal(err)
	}
	here.service.Presence(t.Context())
	here.service.Presence(t.Context())
	if returned != 1 {
		t.Fatalf("noticed %d times", returned)
	}
	for range 2 {
		_ = here.service.Call(t.Context(), here.peer(t).ID, func(context.Context, federation.Remote) error { return errors.New("gone") })
	}
	here.service.Presence(t.Context())
	if returned != 2 {
		t.Errorf("back again, noticed %d times", returned)
	}

	if pulls := there.service.Pulls(); len(pulls) != 0 {
		t.Fatalf("before reading %+v", pulls)
	}
	music := there.cache.Snapshot().Categories()[0].ID
	if err := here.service.Call(t.Context(), here.peer(t).ID, func(ctx context.Context, remote federation.Remote) error {
		_, err := remote.(*instancelink.Client).Changes(ctx, music, 0)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if pulls := there.service.Pulls(); !reflect.DeepEqual(pulls, []federation.Pair{{PeerID: there.peer(t).ID, CategoryID: music}}) {
		t.Errorf("pulls %+v", pulls)
	}
}

// Linking a library that reads from the other side starts its first pass; one that only serves has nothing to read.
func TestLinkPeerLibrary_ReadsAtOnce(t *testing.T) {
	asked := 0
	here := newInstance(t, "here", func(paired *federation.Config, _ *apiserver.Config) {
		paired.Notified = func(int64) { asked++ }
		paired.Catalog = fakeCatalog{}
	})
	there := newInstance(t, "there", func(paired *federation.Config, _ *apiserver.Config) { paired.Catalog = fakeCatalog{} })
	if _, err := here.service.Add(t.Context(), there.url, there.key, here.url, here.admin.ID); err != nil {
		t.Fatal(err)
	}
	if err := there.service.Approve(t.Context(), there.peer(t).ID); err != nil {
		t.Fatal(err)
	}
	here.service.Presence(t.Context())
	key, hash, err := auth.GenerateAPIKey()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := here.cache.CreateAPIKey(t.Context(), here.clock, settings.NewAPIKey{UserID: here.admin.ID, Name: "script", Hash: hash, Key: key}); err != nil {
		t.Fatal(err)
	}
	theirs, ours := there.cache.Snapshot().Categories()[0].ID, here.cache.Snapshot().Categories()[0].ID
	for _, one := range []struct {
		direction string
		want      int
	}{{"serve", 0}, {"pull", 1}} {
		body := fmt.Sprintf(`{"category_id":%d,"direction":%q,"files":"wanted","acquire":"either","sync_removals":false,"sync_watch":false}`, ours, one.direction)
		request := httptest.NewRequest(http.MethodPut, fmt.Sprintf("/api/v1/peers/%d/libraries/%d", here.peer(t).ID, theirs), strings.NewReader(body))
		request.Header.Set("X-Api-Key", key.Reveal())
		request.Header.Set("Content-Type", "application/json")
		recorded := httptest.NewRecorder()
		here.handler.ServeHTTP(recorded, request)
		if recorded.Code != http.StatusNoContent || asked != one.want {
			t.Errorf("%s: %d %s, asked for %d passes, want %d", one.direction, recorded.Code, recorded.Body, asked, one.want)
		}
	}
}

// A paired instance's key reaches the node routes only while the pairing is active and its owner administers here.
func TestPeerWorksAsANode(t *testing.T) {
	for _, owner := range []string{"admin", "housemate"} {
		t.Run(owner, func(t *testing.T) {
			here, there := newInstance(t, "here"), newInstance(t, "there")
			key, hash, err := auth.GenerateAPIKey()
			if err != nil {
				t.Fatal(err)
			}
			user := there.admin.ID
			if owner == "housemate" {
				user = there.housemate.ID
			}
			if _, err := there.cache.CreateAPIKey(t.Context(), clock.NewSystem(), settings.NewAPIKey{
				UserID: user, Name: "worker", Hash: hash, Key: key, Purpose: settings.KeyFederation,
			}); err != nil {
				t.Fatal(err)
			}
			register := func() int {
				request := httptest.NewRequest(http.MethodPost, "/api/v1/node/register",
					strings.NewReader(`{"instance_id":"here-worker","name":"here","version":"1","protocol":1,"encoders":[],"tools":{}}`))
				request.Header.Set("X-Api-Key", key.Reveal())
				request.Header.Set("Content-Type", "application/json")
				response := httptest.NewRecorder()
				there.handler.ServeHTTP(response, request)
				return response.Code
			}
			if code := register(); code != http.StatusForbidden {
				t.Fatalf("a key with no pairing = %d", code)
			}
			if _, err := here.service.Add(t.Context(), there.url, key, here.url, here.admin.ID); err != nil {
				t.Fatal(err)
			}
			if code := register(); code != http.StatusForbidden {
				t.Errorf("an offered pairing = %d", code)
			}
			if err := there.service.Approve(t.Context(), there.peer(t).ID); err != nil {
				t.Fatal(err)
			}
			// This fixture takes no nodes, so a caller let through is told that instead.
			want := http.StatusServiceUnavailable
			if owner == "housemate" {
				want = http.StatusForbidden
			}
			if code := register(); code != want {
				t.Errorf("an active pairing = %d, want %d", code, want)
			}
			if err := there.cache.SetPeerState(t.Context(), there.peer(t).ID, settings.PeerDisabled); err != nil {
				t.Fatal(err)
			}
			if code := register(); code != http.StatusForbidden {
				t.Errorf("a disabled pairing = %d", code)
			}
		})
	}
}

// Work for a peer is off until switched on here, runs with its address and key, and ends when switched off.
func TestPeerWorkSwitch(t *testing.T) {
	started, ended := make(chan string, 4), make(chan struct{}, 4)
	here := newInstance(t, "here", func(paired *federation.Config, _ *apiserver.Config) {
		paired.Work = func(ctx context.Context, _ int64, address string, key secrets.Secret) {
			started <- address + " " + key.Reveal()
			<-ctx.Done()
			ended <- struct{}{}
		}
	})
	there := newInstance(t, "there")
	if _, err := here.service.Add(t.Context(), there.url, there.key, here.url, here.admin.ID); err != nil {
		t.Fatal(err)
	}
	if err := there.service.Approve(t.Context(), there.peer(t).ID); err != nil {
		t.Fatal(err)
	}
	run := func(on bool) context.CancelFunc {
		peer := here.peer(t)
		if peer.WorkFor != on {
			peer.WorkFor = on
			if err := here.cache.SetPeerOptions(t.Context(), peer); err != nil {
				t.Fatal(err)
			}
		}
		ctx, stop := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			here.service.Run(ctx, here.handler)
		}()
		return func() { stop(); <-done }
	}
	stop := run(false)
	select {
	case got := <-started:
		t.Fatalf("working while switched off: %s", got)
	case <-time.After(200 * time.Millisecond):
	}
	stop()
	stop = run(true)
	select {
	case got := <-started:
		if want := there.url + " " + there.key.Reveal(); got != want {
			t.Errorf("started with %q, want %q", got, want)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("never started")
	}
	stop()
	select {
	case <-ended:
	default:
		t.Error("the run outlived the service")
	}
}

// Password hashes go only to an active pairing with user sync on here, never over plain HTTP beyond a private network;
// the other side applies only with its own switch on.
func TestPeerUserSync(t *testing.T) {
	here, there := newInstance(t, "here"), newInstance(t, "there")
	if _, err := here.service.Add(t.Context(), there.url, there.key, here.url, here.admin.ID); err != nil {
		t.Fatal(err)
	}
	if err := there.service.Approve(t.Context(), there.peer(t).ID); err != nil {
		t.Fatal(err)
	}
	share := func(i instance, on bool) {
		peer := i.peer(t)
		peer.SyncUsers = on
		if err := i.cache.SetPeerOptions(t.Context(), peer); err != nil {
			t.Fatal(err)
		}
	}
	key, err := here.cache.PeerKey(here.peer(t).ID)
	if err != nil {
		t.Fatal(err)
	}
	ask := func(remoteAddr string) int {
		request := httptest.NewRequest(http.MethodGet, "/api/v1/federation/accounts", nil)
		request.Header.Set("X-Api-Key", key.Reveal())
		request.Header.Set(instancelink.HeaderInstance, "here")
		request.RemoteAddr = remoteAddr
		response := httptest.NewRecorder()
		there.handler.ServeHTTP(response, request)
		return response.Code
	}
	if code := ask("10.0.0.5:4000"); code != http.StatusForbidden {
		t.Errorf("switched off there = %d", code)
	}
	share(there, true)
	if code := ask("10.0.0.5:4000"); code != http.StatusOK {
		t.Errorf("switched on there = %d", code)
	}
	if code := ask("203.0.113.9:4000"); code != http.StatusForbidden {
		t.Errorf("plain HTTP from a public address = %d", code)
	}
	there.service.Presence(t.Context())
	public := there.peer(t)
	address := public.URL
	public.URL = "http://solarr.example.org"
	if err := there.cache.SetPeerOptions(t.Context(), public); err != nil {
		t.Fatal(err)
	}
	if code := ask("10.0.0.5:4000"); code != http.StatusForbidden {
		t.Errorf("with a plain public address for the other side = %d", code)
	}
	public.URL = address
	if err := there.cache.SetPeerOptions(t.Context(), public); err != nil {
		t.Fatal(err)
	}
	wall := clock.NewSystem()
	for name, role := range map[string]settings.Role{"newcomer": settings.RoleUser, "boss": settings.RoleAdmin} {
		if _, err := there.cache.CreateAccount(t.Context(), wall, settings.NewAccount{
			Username: name, PasswordHash: "hash-of-" + name, Role: role, Limits: there.cache.DefaultLimits(role),
		}); err != nil {
			t.Fatal(err)
		}
	}
	sync := func() {
		if err := here.service.SyncUsers(t.Context(), here.peer(t).ID); err != nil {
			t.Fatal(err)
		}
	}
	role := func(name string) (settings.Role, bool) {
		for _, user := range here.cache.Snapshot().Users() {
			if user.Username == name {
				return user.Role, true
			}
		}
		return "", false
	}
	sync()
	if _, found := role("newcomer"); found {
		t.Fatal("applied with the switch off here")
	}
	share(here, true)
	sync()
	if got, _ := role("newcomer"); got != settings.RoleUser {
		t.Errorf("newcomer = %q", got)
	}
	if got, _ := role("boss"); got != settings.RoleUser {
		t.Errorf("an administrator there became %q without consent", got)
	}
	if hash, err := here.cache.PasswordHash(t.Context(), "newcomer"); err != nil || hash != "hash-of-newcomer" {
		t.Errorf("hash = %q, %v", hash, err)
	}
	offered, err := here.service.OfferedRoles(t.Context(), here.peer(t).ID)
	if err != nil || len(offered) != 1 {
		t.Fatalf("offered = %v, %v", offered, err)
	}
	for id := range offered {
		if err := here.service.AcceptRole(t.Context(), here.peer(t).ID, id); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := role("boss"); got != settings.RoleAdmin {
		t.Errorf("accepted role = %q", got)
	}

	// The one administrator here is left alone, also one the sync made.
	if err := here.cache.UpdateAccount(t.Context(), here.admin.ID, settings.AccountPatch{Role: new(settings.RoleUser)}); err != nil {
		t.Fatal(err)
	}
	changed := "changed-there"
	if err := there.cache.UpdateAccount(t.Context(), idOf(there, "boss"), settings.AccountPatch{PasswordHash: &changed}); err != nil {
		t.Fatal(err)
	}
	sync()
	if hash, err := here.cache.PasswordHash(t.Context(), "boss"); err != nil || hash != "hash-of-boss" {
		t.Errorf("the only administrator's password became %q, %v", hash, err)
	}
}

func idOf(i instance, name string) int64 {
	for _, user := range i.cache.Snapshot().Users() {
		if user.Username == name {
			return user.ID
		}
	}
	return 0
}
