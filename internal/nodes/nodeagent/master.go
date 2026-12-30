package nodeagent

import (
	"context"
	"errors"
	"maps"
	"path"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/makearr/Solarr/internal/api/apiclient/gen"
	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/internal/platform/pathmatch"
	"github.com/makearr/Solarr/internal/platform/procstat"
)

const (
	firstBackoff = time.Second
	lastBackoff  = 30 * time.Second
	// idleWait is how long a node that may not work waits before asking again.
	idleWait = 30 * time.Second
	// detectEvery is how often folders are looked for without being asked.
	detectEvery = 24 * time.Hour
	// detectNew is how soon a root folder without files yet is looked for again.
	detectNew = time.Minute
	// detectLost is how soon folders are looked for again after files were not where they had been.
	detectLost = 10 * time.Second
	// awayMargin is added to the instance's offline wait before running work is given up.
	awayMargin = 60 * time.Second
	// defaultGrace holds until the instance has said its own.
	defaultGrace = 180 * time.Second
)

// master is the node's session with one instance.
type master struct {
	agent *Agent
	name  string
	calls Calls
	temp  string

	mu sync.Mutex
	// mapping is where each root folder of this instance is here; writable says which may be changed.
	mapping  map[int64]string
	writable map[int64]bool
	runs     map[string]*run
	grace    time.Duration
	lastSeen time.Time

	rootsVersion string
	verified     string
	detected     time.Time
	// empty says a root folder had no files to be recognised by.
	empty bool
	// samples are the files each found root folder was recognised by; lost says some work did not find its files.
	samples map[int64][]pathmatch.Sample
	lost    atomic.Bool
	watcher *watching
	// usage reads this process between two polls, so each master needs its own.
	usage *procstat.Sampler
}

func newMaster(agent *Agent, one Master, temp string) *master {
	return &master{
		agent: agent, name: one.Name, calls: one.Calls, temp: temp,
		mapping: map[int64]string{}, writable: map[int64]bool{}, runs: map[string]*run{}, grace: defaultGrace,
		usage: procstat.New(agent.config.FS, agent.config.Clock),
	}
}

// serve registers and polls until ctx ends, then lets running work finish for a moment and reports the rest.
func (m *master) serve(ctx context.Context) {
	// Work outlives ctx by the shutdown grace, so it has a context of its own.
	working, stop := context.WithCancel(context.WithoutCancel(ctx))
	defer stop()
	defer m.stopWatching()

	backoff := firstBackoff
	registered := false
	m.lastSeen = m.agent.config.Clock.Now()
	for ctx.Err() == nil {
		var err error
		if !registered {
			if err = m.register(ctx); err == nil {
				registered = true
				m.detected = time.Time{}
			}
		}
		var orders gen.NodeOrders
		if err == nil {
			orders, err = m.calls.Poll(ctx, m.report())
		}
		switch {
		case ctx.Err() != nil:
			continue
		case errors.Is(err, instancelink.ErrConflict):
			// The instance no longer knows this node, or speaks another protocol.
			if registered {
				registered = false
				continue
			}
			m.agent.logger.Error("the instance does not take this node", "master", m.name, "error", err)
			m.sleep(ctx, idleWait)
			continue
		case err != nil:
			m.agent.logger.Warn("the instance is not answering", "master", m.name, "error", err, "retry_in", backoff)
			m.giveUpIfAway()
			m.sleep(ctx, backoff)
			backoff = min(2*backoff, lastBackoff)
			continue
		}
		backoff = firstBackoff
		m.lastSeen = m.agent.config.Clock.Now()
		m.agent.touchHealth()
		if orders.State != gen.NodeOrdersStateEnabled {
			m.cancelAll()
			m.stopWatching()
			m.sleep(ctx, idleWait)
			continue
		}
		m.apply(working, orders)
		if err := m.look(ctx, orders); err != nil && ctx.Err() == nil {
			m.agent.logger.Warn("folders not looked for", "master", m.name, "error", err)
		}
		m.watch(working, orders.Watch)
	}
	m.drain(working, stop)
}

func (m *master) sleep(ctx context.Context, wait time.Duration) {
	_ = m.agent.config.Clock.Sleep(ctx, wait)
}

func (m *master) register(ctx context.Context) error {
	config := m.agent.config
	encoders := make([]gen.NodeEncoder, len(config.Encoders))
	for index, one := range config.Encoders {
		encoders[index] = gen.NodeEncoder{Engine: one.Engine, Codec: one.Codec, TenBit: one.TenBit}
	}
	answer, err := m.calls.Register(ctx, gen.NodeRegistration{
		InstanceId: config.ID, Name: config.Name, Version: config.Version, Protocol: nodes.Protocol,
		Encoders: encoders, Tools: config.Tools, CpuCores: &config.Cores, GpuEngines: &config.EncodeEngines,
	})
	if err != nil {
		return err
	}
	m.agent.logger.Info("registered", "master", m.name, "state", answer.State)
	return nil
}

func (m *master) report() gen.NodePoll {
	m.mu.Lock()
	held := []gen.NodeHeld{}
	for _, token := range slices.Sorted(maps.Keys(m.runs)) {
		held = append(held, gen.NodeHeld{Token: token, Id: m.runs[token].id})
	}
	m.mu.Unlock()
	temp, err := m.agent.config.FreeBytes(m.agent.config.TempDir)
	if err != nil {
		temp = 0
	}
	poll := gen.NodePoll{InstanceId: m.agent.config.ID, Running: held, TempFree: temp, Free: m.agent.free()}
	if rates, ok := m.usage.Rates(); ok {
		poll.Usage = &gen.ProcessUsage{
			At: m.agent.config.Clock.Now(), CpuPercent: rates.CPUPercent, ResidentBytes: rates.ResidentBytes,
			DiskReadBytesPerSec: rates.DiskReadBytesPerSec, DiskWriteBytesPerSec: rates.DiskWriteBytesPerSec,
		}
	}
	return poll
}

// apply takes the mapping, the cancellations and the new errands of one answer.
func (m *master) apply(working context.Context, orders gen.NodeOrders) {
	m.mu.Lock()
	m.grace = time.Duration(orders.OfflineGraceSeconds) * time.Second
	m.mapping, m.writable = map[int64]string{}, map[int64]bool{}
	for _, one := range orders.Mappings {
		m.mapping[one.RootFolderId], m.writable[one.RootFolderId] = path.Clean(one.Path), one.Writable
	}
	for _, token := range orders.Cancel {
		if run, held := m.runs[token]; held {
			run.cancel()
		}
	}
	m.mu.Unlock()
	for _, errand := range orders.Errands {
		m.start(working, errand)
	}
}

// giveUpIfAway drops running work once the instance has been gone so long that it has handed it to someone else.
func (m *master) giveUpIfAway() {
	m.mu.Lock()
	away := m.agent.config.Clock.Now().Sub(m.lastSeen) > m.grace+awayMargin
	m.mu.Unlock()
	if away {
		m.cancelAll()
	}
}

func (m *master) cancelAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, run := range m.runs {
		run.cancel()
	}
}

// drain lets running work end, then stops it and tells the instance to hand it on at once.
func (m *master) drain(working context.Context, stop context.CancelFunc) {
	m.mu.Lock()
	runs := slices.Collect(maps.Values(m.runs))
	m.mu.Unlock()
	deadline, cancel := context.WithCancel(working)
	defer cancel()
	go func() {
		if m.agent.config.Clock.Sleep(deadline, shutdownGrace) == nil {
			for _, run := range runs {
				run.interrupt()
			}
		}
	}()
	for _, run := range runs {
		<-run.done
	}
	stop()
}
