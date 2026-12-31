package apiserver_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/api/apiclient/gen"
	"github.com/makearr/Solarr/internal/api/apiserver"
	servergen "github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/auth"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/nodes/hub"
	"github.com/makearr/Solarr/internal/nodes/nodeagent"
	"github.com/makearr/Solarr/internal/nodes/runner"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/httpx"
	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/platform/pathmatch"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

// quickClock sleeps a thousandth of what is asked, so the agent's waits do not slow the test.
type quickClock struct{ clock.Clock }

func (c quickClock) Sleep(ctx context.Context, d time.Duration) error {
	return c.Clock.Sleep(ctx, d/1000)
}

// nodeTool answers tag reads; while block is set a read lasts until it is cancelled.
type nodeTool struct {
	runner.Tool
	block     atomic.Bool
	started   chan struct{}
	cancelled chan struct{}
	// last is the path the latest read was given.
	last atomic.Value
	// vanish, once set, is run during the next read, which then fails.
	vanish atomic.Pointer[func()]
}

func (t *nodeTool) ReadTags(ctx context.Context, names []string) ([]mediatool.Probe, error) {
	if t.block.Load() {
		t.started <- struct{}{}
		<-ctx.Done()
		t.cancelled <- struct{}{}
		return nil, ctx.Err()
	}
	t.last.Store(names[0])
	if remove := t.vanish.Swap(nil); remove != nil {
		(*remove)()
		return nil, errors.New("read error")
	}
	return []mediatool.Probe{{Path: names[0], Measured: mediatool.Measured{FormatName: "flac"}}}, nil
}

type nodeMain struct {
	authFixture
	hub  *hub.Hub
	url  string
	down atomic.Bool
	// cut breaks the next file off after a few bytes.
	cut  atomic.Bool
	key  secrets.Secret
	root int64
	// shelf is the root folder.
	shelf string
}

func newNodeMain(t *testing.T) *nodeMain {
	t.Helper()
	fixture := newAuthFixture(t, apiserver.AuthLocal)
	wall := clock.NewSystem()
	shelf := t.TempDir()
	file, err := fsx.NewOS().Create(path.Join(shelf, "a.flac"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte("not really a track")); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	quick, err := library.QuickHash(fsx.NewOS(), path.Join(shelf, "a.flac"), 18)
	if err != nil {
		t.Fatal(err)
	}
	root, err := fixture.cache.CreateRootFolder(t.Context(), shelf, "")
	if err != nil {
		t.Fatal(err)
	}
	m := &nodeMain{authFixture: fixture, root: root.ID, shelf: shelf}
	m.hub = hub.New(hub.Config{
		Clock: wall, FS: fsx.NewOS(), Roots: func() map[int64]string { return map[int64]string{root.ID: shelf} },
		Waits: func() (time.Duration, time.Duration, time.Duration) {
			return 50 * time.Millisecond, 45 * time.Second, 180 * time.Second
		},
		QuickHash: func(name string, size int64) (string, error) { return library.QuickHash(fsx.NewOS(), name, size) },
		Changed:   func() {}, Seen: func(int64, time.Time) {},
	})
	server, err := apiserver.New(apiserver.Config{
		Bind: "127.0.0.1", BaseURL: "/", FS: fsx.NewOS(), Checker: fakeChecker{}, TVProviders: fakeTVProviders{}, Events: fixture.bus,
		Clock: fixture.clock, Logger: slog.New(slog.DiscardHandler),
		Auth: apiserver.AuthConfig{
			Mode: apiserver.AuthLocal, Sessions: auth.NewSessions([]byte("0123456789abcdef0123456789abcdef"), fixture.clock, time.Hour),
			Transport: testTransport(t), Settings: fixture.cache, Clock: fixture.clock,
		},
		Nodes: &apiserver.Nodes{
			Hub: m.hub,
			Samples: func(context.Context, int64) ([]pathmatch.Sample, error) {
				return []pathmatch.Sample{{RelPath: "a.flac", SizeBytes: 18, QuickHash: quick}}, nil
			},
			Prove: func(root settings.RootFolder) *pathmatch.Proof {
				proof, err := pathmatch.Prover{FS: fsx.NewOS(), Clock: wall, BinDir: library.RecycleBinDirectory}.Write(root.Path)
				if err != nil {
					t.Error(err)
				}
				return &proof
			},
			Changed:    func(context.Context, int64, []string, bool) error { return nil },
			Reschedule: func() {}, Tools: func() map[string]string { return map[string]string{} },
			Machine: func() apiserver.NodeMachine {
				return apiserver.NodeMachine{Engines: []string{"qsv"}, Cores: 8, GPUPlaces: 2, Lanes: map[string]int{"cpu": 1, "gpu": 2, "audio": 4, "books": 2}}
			}, Local: func(int64) []hub.Work { return nil }, ReadOnly: func() bool { return false },
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	handler := server.Handler()
	listening := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if m.down.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if strings.Contains(r.URL.Path, "/files/") && m.cut.Swap(false) {
			w.Header().Set("X-Solarr-Size", "18")
			w.Header().Set("Content-Length", "18")
			_, _ = w.Write([]byte("not r"))
			_ = http.NewResponseController(w).Flush()
			panic(http.ErrAbortHandler)
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(listening.Close)
	m.url = listening.URL
	key, hash, err := auth.GenerateAPIKey()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.cache.CreateAPIKey(t.Context(), wall, settings.NewAPIKey{
		UserID: fixture.admin.ID, Name: "node", Hash: hash, Key: key, Purpose: settings.KeyNode,
	}); err != nil {
		t.Fatal(err)
	}
	m.key = key
	return m
}

// startNode runs an agent against the mains until the returned stop is called.
func startNode(t *testing.T, tool runner.Tool, maxParallel int, mains ...*nodeMain) (stop func()) {
	t.Helper()
	wall := quickClock{clock.NewSystem()}
	limiter := httpx.NewLimiter(wall, httpx.Config{}, nil)
	breaker := httpx.NewBreaker(wall, httpx.BreakerConfig{FailureThreshold: 1 << 30})
	var masters []nodeagent.Master
	for _, m := range mains {
		link, err := instancelink.NewNode(instancelink.Config{BaseURL: m.url, Key: m.key, Clock: wall, Limiter: limiter, Breaker: breaker})
		if err != nil {
			t.Fatal(err)
		}
		masters = append(masters, nodeagent.Master{Name: m.url, Calls: link})
	}
	agent := nodeagent.New(nodeagent.Config{
		ID: "node-under-test", Name: "helper", Version: "test", TempDir: t.TempDir(), MaxParallel: maxParallel,
		Encoders: []nodeagent.Encoder{{Engine: "software", Codec: "hevc"}, {Engine: "nvenc", Codec: "hevc"}}, Cores: 8, EncodeEngines: 2,
		Tools: map[string]string{}, Masters: masters, FS: fsx.NewOS(), Clock: wall, Logger: slog.New(slog.DiscardHandler),
		Deps: func(mapping nodes.Mapping, _ func(int64) bool) runner.Deps {
			return runner.Deps{Mapping: mapping, Tool: tool}
		},
		Resolve: fsx.NewOS().Resolve, Hash: library.QuickHash, BinDir: library.RecycleBinDirectory,
		FreeBytes: func(string) (int64, error) { return 1 << 40, nil },
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- agent.Run(ctx) }()
	var once atomic.Bool
	stop = func() {
		if once.Swap(true) {
			return
		}
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("agent: %v", err)
			}
		case <-time.After(20 * time.Second):
			t.Error("the agent did not stop")
		}
	}
	t.Cleanup(stop)
	return stop
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) { //nolint:forbidigo // waiting on real goroutines
		if ok() {
			return
		}
	}
	t.Fatalf("never happened: %s", what)
}

func (m *nodeMain) node(t *testing.T) settings.Node {
	t.Helper()
	for _, node := range m.cache.Snapshot().Nodes() {
		if !node.Builtin {
			return node
		}
	}
	return settings.Node{}
}

// approve lets the registered node work, and waits until it says where the folder is.
func (m *nodeMain) approve(t *testing.T) int64 {
	t.Helper()
	eventually(t, "registration", func() bool { return m.node(t).ID != 0 })
	node := m.node(t)
	if node.State != settings.NodePending {
		t.Fatalf("a new node is %s", node.State)
	}
	if err := m.cache.SetNodeState(t.Context(), node.ID, settings.NodeEnabled); err != nil {
		t.Fatal(err)
	}
	m.hub.Wake(node.ID)
	eventually(t, "the folder found", func() bool {
		paths := m.cache.Snapshot().NodePaths(node.ID)
		return len(paths) == 1 && paths[0].State == settings.PathMapped && paths[0].Verified
	})
	return node.ID
}

func (m *nodeMain) readTags(ctx context.Context, node int64, id string) (*runner.ReadTags, chan error) {
	call := &runner.ReadTags{Refs: []nodes.Ref{{Root: m.root, Rel: "a.flac"}}}
	done := make(chan error, 1)
	go func() {
		done <- m.hub.Runner(node).Run(ctx, nodes.Errand{ID: id, Kind: nodes.KindTagsRead, Group: nodes.GroupProbe, Work: call})
	}()
	return call, done
}

func ended(t *testing.T, done chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(15 * time.Second):
		t.Fatal("the errand did not end")
		return nil
	}
}

// A node registers, is approved, finds the folder and runs an errand; a cancelled one is stopped, an instance that was
// away is found again, and work under way when the node stops is handed back at once.
func TestNodeAgent(t *testing.T) {
	main := newNodeMain(t)
	tool := &nodeTool{started: make(chan struct{}, 4), cancelled: make(chan struct{}, 4)}
	stop := startNode(t, tool, 1, main)
	node := main.approve(t)

	call, done := main.readTags(t.Context(), node, "tags:1")
	if err := ended(t, done); err != nil || len(call.Out) != 1 || call.Out[0].Measured.FormatName != "flac" {
		t.Fatalf("round trip: %v, %+v", err, call.Out)
	}

	tool.block.Store(true)
	ctx, cancel := context.WithCancel(t.Context())
	_, done = main.readTags(ctx, node, "tags:2")
	<-tool.started
	cancel()
	if err := ended(t, done); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	select {
	case <-tool.cancelled:
	case <-time.After(10 * time.Second):
		t.Fatal("the node kept working on a cancelled errand")
	}
	tool.block.Store(false)

	main.down.Store(true)
	time.Sleep(200 * time.Millisecond) //nolint:forbidigo // long enough for several failed polls
	main.down.Store(false)
	_, done = main.readTags(t.Context(), node, "tags:3")
	if err := ended(t, done); err != nil {
		t.Fatalf("after the instance was away: %v", err)
	}

	tool.block.Store(true)
	_, done = main.readTags(t.Context(), node, "tags:4")
	<-tool.started
	stop()
	if err := ended(t, done); !errors.Is(err, nodes.ErrLost) {
		t.Fatalf("interrupted: %v", err)
	}
}

// A share that dropped out is not an empty folder: nothing is read there, and work it dropped out under is handed on.
func TestNodeAgent_LostShare(t *testing.T) {
	main := newNodeMain(t)
	tool := &nodeTool{started: make(chan struct{}, 4), cancelled: make(chan struct{}, 4)}
	startNode(t, tool, 1, main)
	node := main.approve(t)
	away := main.shelf + "-away"
	disconnect := func() {
		if err := fsx.NewOS().Rename(main.shelf, away); err != nil {
			t.Error(err)
		}
	}

	tool.vanish.Store(&disconnect)
	_, done := main.readTags(t.Context(), node, "tags:1")
	if err := ended(t, done); !errors.Is(err, nodes.ErrLost) {
		t.Fatalf("the share dropped out during a read: %v", err)
	}
	tool.last.Store("")
	_, done = main.readTags(t.Context(), node, "tags:2")
	if err := ended(t, done); !errors.Is(err, nodes.ErrUnseen) || tool.last.Load() != "" {
		t.Fatalf("the share is away: %v, read %q", err, tool.last.Load())
	}
	walk := &runner.ReadDirectory{Root: main.root}
	err := main.hub.Runner(node).Run(t.Context(), nodes.Errand{ID: "dir:1", Kind: nodes.KindScanDirectory, Group: nodes.GroupScan, Work: walk})
	if !errors.Is(err, nodes.ErrUnseen) {
		t.Fatalf("a listing while the share is away: %v", err)
	}
}

// One cap holds across two instances, and one being down does not stop the other.
func TestNodeAgent_SeveralInstances(t *testing.T) {
	first, second := newNodeMain(t), newNodeMain(t)
	tool := &nodeTool{started: make(chan struct{}, 4), cancelled: make(chan struct{}, 4)}
	startNode(t, tool, 1, first, second)
	one, two := first.approve(t), second.approve(t)

	tool.block.Store(true)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, firstDone := first.readTags(ctx, one, "tags:1")
	<-tool.started
	_, secondDone := second.readTags(ctx, two, "tags:2")
	select {
	case <-tool.started:
		t.Fatal("two run under a cap of one")
	case <-time.After(300 * time.Millisecond):
	}
	eventually(t, "the second instance told there is no room", func() bool {
		status := second.hub.Status(two)
		return status.Capped && status.Free == 0
	})
	tool.block.Store(false)
	cancel()
	_, _ = ended(t, firstDone), ended(t, secondDone)

	first.down.Store(true)
	_, done := second.readTags(t.Context(), two, "tags:3")
	if err := ended(t, done); err != nil {
		t.Fatalf("with the other instance down: %v", err)
	}
}

// A node without the folder is sent the file, and carries on where a cut connection left off; a node is given only the
// files of its own errands.
func TestNodeAgent_Transfer(t *testing.T) {
	main := newNodeMain(t)
	tool := &nodeTool{started: make(chan struct{}, 4), cancelled: make(chan struct{}, 4)}
	startNode(t, tool, 0, main)
	node := main.approve(t)
	if err := main.cache.SetNodePath(t.Context(), node, main.root, "", true); err != nil {
		t.Fatal(err)
	}
	main.hub.Wake(node)

	main.cut.Store(true)
	eventually(t, "the file sent", func() bool {
		_, done := main.readTags(t.Context(), node, "tags:1")
		if err := ended(t, done); err != nil {
			t.Fatalf("transfer: %v", err)
		}
		got, _ := tool.last.Load().(string)
		return strings.Contains(got, "solarr-node")
	})
	if main.cut.Load() {
		t.Error("the connection was never cut")
	}
}

func TestNodeErrandFiles_AreTheOwnersOnly(t *testing.T) {
	main := newNodeMain(t)
	wall := clock.NewSystem()
	limiter := httpx.NewLimiter(wall, httpx.Config{}, nil)
	breaker := httpx.NewBreaker(wall, httpx.BreakerConfig{FailureThreshold: 1 << 30})
	link := func(key secrets.Secret) *instancelink.Node {
		out, err := instancelink.NewNode(instancelink.Config{BaseURL: main.url, Key: key, Clock: wall, Limiter: limiter, Breaker: breaker})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	other, hash, err := auth.GenerateAPIKey()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := main.cache.CreateAPIKey(t.Context(), wall, settings.NewAPIKey{
		UserID: main.admin.ID, Name: "another node", Hash: hash, Key: other, Purpose: settings.KeyNode,
	}); err != nil {
		t.Fatal(err)
	}
	owner, stranger := link(main.key), link(other)
	for id, one := range map[string]*instancelink.Node{"node-owner": owner, "node-stranger": stranger} {
		if _, err := one.Register(t.Context(), gen.NodeRegistration{InstanceId: id, Name: id, Protocol: nodes.Protocol, Encoders: []gen.NodeEncoder{}, Tools: map[string]string{}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, node := range main.cache.Snapshot().Nodes() {
		if !node.Builtin {
			if err := main.cache.SetNodeState(t.Context(), node.ID, settings.NodeEnabled); err != nil {
				t.Fatal(err)
			}
		}
	}
	var mine int64
	for _, node := range main.cache.Snapshot().Nodes() {
		if node.InstanceID == "node-owner" {
			mine = node.ID
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	main.readTags(ctx, mine, "tags:1")
	orders, err := owner.Poll(t.Context(), gen.NodePoll{InstanceId: "node-owner", Running: []gen.NodeHeld{}})
	for err == nil && len(orders.Errands) == 0 {
		orders, err = owner.Poll(t.Context(), gen.NodePoll{InstanceId: "node-owner", Running: []gen.NodeHeld{}})
	}
	if err != nil {
		t.Fatal(err)
	}
	token := orders.Errands[0].Token
	got, err := owner.Fetch(t.Context(), token, "ref-0", 0)
	if err != nil || got.Size != 18 {
		t.Fatalf("own file: %v", err)
	}
	_ = got.Body.Close()
	if _, err := stranger.Fetch(t.Context(), token, "ref-0", 0); !errors.Is(err, instancelink.ErrConflict) {
		t.Errorf("another node's file: %v", err)
	}
}

// This instance's own parallel work can be bounded or left unbounded; another node always has a bound.
func TestUpdateNode_OnlyThisInstanceMayBeUnbounded(t *testing.T) {
	main := newNodeMain(t)
	if err := main.cache.EnsureIdentity(t.Context(), main.clock, "here", []string{string(nodes.GroupProbe)}); err != nil {
		t.Fatal(err)
	}
	stop := startNode(t, &nodeTool{}, 1, main)
	defer stop()
	remote := main.approve(t)
	var builtin int64
	for _, node := range main.cache.Snapshot().Nodes() {
		if node.Builtin {
			builtin = node.ID
			if node.MaxParallel != 0 {
				t.Errorf("this instance starts with a limit of %d", node.MaxParallel)
			}
		}
	}
	key, hash, err := auth.GenerateAPIKey()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := main.cache.CreateAPIKey(t.Context(), main.clock, settings.NewAPIKey{UserID: main.admin.ID, Name: "me", Hash: hash, Key: key}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		node  int64
		limit int
		want  int
	}{{builtin, 3, http.StatusOK}, {builtin, 0, http.StatusOK}, {builtin, 65, http.StatusBadRequest}, {remote, 0, http.StatusBadRequest}, {remote, 2, http.StatusOK}} {
		request, err := http.NewRequestWithContext(t.Context(), http.MethodPatch, fmt.Sprintf("%s/api/v1/nodes/%d", main.url, c.node),
			strings.NewReader(fmt.Sprintf(`{"max_parallel":%d}`, c.limit)))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("X-Api-Key", key.Reveal())
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		_ = response.Body.Close()
		if response.StatusCode != c.want {
			t.Errorf("node %d limit %d: status %d, want %d", c.node, c.limit, response.StatusCode, c.want)
		}
	}
}

func patchNode(t *testing.T, main *nodeMain, key string, id int64, body string) servergen.Node {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPatch, fmt.Sprintf("%s/api/v1/nodes/%d", main.url, id), strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("X-Api-Key", key)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	var node servergen.Node
	if err := json.NewDecoder(response.Body).Decode(&node); err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("PATCH %s: %d %v", body, response.StatusCode, err)
	}
	return node
}

// Every node, this instance too, is renamed the same way, and its limits follow its hardware until a person sets one.
func TestUpdateNode_NamesAndLimits(t *testing.T) {
	main := newNodeMain(t)
	if err := main.cache.EnsureIdentity(t.Context(), main.clock, "here", nil); err != nil {
		t.Fatal(err)
	}
	stop := startNode(t, &nodeTool{}, 1, main)
	defer stop()
	remote := main.approve(t)
	key, hash, err := auth.GenerateAPIKey()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := main.cache.CreateAPIKey(t.Context(), main.clock, settings.NewAPIKey{UserID: main.admin.ID, Name: "me", Hash: hash, Key: key}); err != nil {
		t.Fatal(err)
	}
	builtin := main.cache.Snapshot().Nodes()[0].ID

	here := patchNode(t, main, key.Reveal(), builtin, `{}`)
	if here.Name != "Main" || here.CpuCores != 8 || here.GpuEngines != 2 || !reflect.DeepEqual(here.Lanes, map[string]int{"cpu": 1, "gpu": 2, "audio": 4}) {
		t.Errorf("this instance = %+v", here)
	}
	if here = patchNode(t, main, key.Reveal(), builtin, `{"name":"Study"}`); here.Name != "Study" || main.cache.Snapshot().InstanceName() != "Study" {
		t.Errorf("renamed = %q, instance %q", here.Name, main.cache.Snapshot().InstanceName())
	}
	node := patchNode(t, main, key.Reveal(), remote, `{"name":"Cellar"}`)
	if node.Name != "Cellar" || node.CpuCores != 8 || node.GpuEngines != 2 || len(node.LanesManual) != 0 || !reflect.DeepEqual(node.Lanes, map[string]int{"cpu": 1, "gpu": 2, "audio": 4}) {
		t.Errorf("node = %+v", node)
	}
	node = patchNode(t, main, key.Reveal(), remote, `{"lanes":{"gpu":1}}`)
	if !reflect.DeepEqual(node.Lanes, map[string]int{"cpu": 1, "gpu": 1, "audio": 4}) || !reflect.DeepEqual(node.LanesManual, map[string]int{"gpu": 1}) {
		t.Errorf("limits = %v, by hand %v", node.Lanes, node.LanesManual)
	}
}

func TestNodeHardware_AMachineWithoutAGPUHasNoPlaceForOne(t *testing.T) {
	software := []servergen.NodeEncoder{{Engine: "software", Codec: "hevc"}}
	for name, c := range map[string]struct {
		hardware apiserver.NodeHardware
		want     map[string]int
	}{
		"no encoder":                 {apiserver.NodeHardware{Encoders: software, Cores: 32}, map[string]int{"cpu": 2, "gpu": 0, "audio": 16}},
		"an encoder of unknown size": {apiserver.NodeHardware{Encoders: append(software, servergen.NodeEncoder{Engine: "vaapi"}), Cores: 4}, map[string]int{"cpu": 1, "gpu": 3, "audio": 2}},
	} {
		if got := c.hardware.Lanes(map[string]int{"gpu": 3}); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: lanes = %v, want %v", name, got, c.want)
		}
	}
}

// Whatever a node claims, a folder it found itself is written only when the claim comes with the proof.
func TestReportNodePaths_UnprovenFoldersAreReadOnly(t *testing.T) {
	m := newNodeMain(t)
	wall := clock.NewSystem()
	link, err := instancelink.NewNode(instancelink.Config{
		BaseURL: m.url, Key: m.key, Clock: wall, Limiter: httpx.NewLimiter(wall, httpx.Config{}, nil),
		Breaker: httpx.NewBreaker(wall, httpx.BreakerConfig{FailureThreshold: 1 << 30}),
	})
	if err != nil {
		t.Fatal(err)
	}
	cores, engines := 1, 0
	if _, err := link.Register(t.Context(), gen.NodeRegistration{
		InstanceId: "claiming", Name: "claiming", Version: "test", Protocol: nodes.Protocol,
		Encoders: []gen.NodeEncoder{}, Tools: map[string]string{}, CpuCores: &cores, GpuEngines: &engines,
	}); err != nil {
		t.Fatal(err)
	}
	for _, one := range []struct{ verified, manual, writable bool }{{false, false, false}, {true, false, true}, {false, true, true}} {
		if err := link.ReportPaths(t.Context(), gen.NodeFindings{InstanceId: "claiming", Findings: []gen.NodeFinding{{
			RootFolderId: m.root, State: gen.NodeFindingStateMapped, Path: "/there", Writable: true, Verified: one.verified, Manual: one.manual,
		}}}); err != nil {
			t.Fatal(err)
		}
		if paths := m.cache.Snapshot().NodePaths(m.node(t).ID); len(paths) != 1 || paths[0].Writable != one.writable {
			t.Errorf("verified %t, by hand %t: %+v", one.verified, one.manual, paths)
		}
	}
}
