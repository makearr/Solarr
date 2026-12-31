package app

import (
	"context"
	"log/slog"
	"slices"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/nodes/delegate"
	"github.com/makearr/Solarr/internal/nodes/hub"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/platform/pathmatch"
	"github.com/makearr/Solarr/internal/platform/transcode"
	"github.com/makearr/Solarr/internal/scanning/scan"
	"github.com/makearr/Solarr/internal/service/transcoder"
)

// The bounds of the pool conversions run in: one machine's, and with every node's lanes.
const (
	transcodeJobs    = 16
	maxTranscodeJobs = 64
)

// nodeSamples is how many known files of a root folder a node looks its own path up by.
const nodeSamples = 12

// newBroker hands errands to the nodes the settings list.
func (p *process) newBroker() *nodes.Broker {
	return nodes.NewBroker(p.nodeStates, func(node int64) nodes.Runner {
		if row, found := p.cache.Snapshot().NodeByID(node); found && !row.Builtin {
			return p.hub.Runner(node)
		}
		return nodes.Local{}
	})
}

func (p *process) newHub() *hub.Hub {
	cl := clock.NewSystem()
	return hub.New(hub.Config{
		Clock: cl, FS: p.fsys, Roots: p.rootPaths,
		Waits: func() (time.Duration, time.Duration, time.Duration) {
			snapshot := p.cache.Snapshot()
			return snapshot.NodePollWait(), snapshot.NodeUnreachable(), snapshot.NodeOfflineGrace()
		},
		QuickHash: func(name string, size int64) (string, error) { return library.QuickHash(p.fsys, name, size) },
		Changed: func() {
			if p.broker != nil {
				p.broker.Changed()
			}
		},
		Seen: func(node int64, at time.Time) {
			if err := p.cache.SetNodeSeen(p.background, node, at); err != nil {
				p.logger.Warn("node contact not noted", "node", node, "error", err)
			}
		},
	})
}

func (p *process) rootPaths() map[int64]string {
	folders := p.cache.Snapshot().RootFolders()
	roots := make(map[int64]string, len(folders))
	for _, folder := range folders {
		roots[folder.ID] = folder.Path
	}
	return roots
}

// lockedRoots are the root folders nothing may be written to; this instance's file system guard does not reach a node.
func (p *process) lockedRoots() map[int64]bool {
	return lockedOf(p.cache.Snapshot().RootFolders(), p.config.SafeMode || p.solarrMode().LibrariesReadOnly())
}

func lockedOf(folders []settings.RootFolder, all bool) map[int64]bool {
	locked := map[int64]bool{}
	for _, folder := range folders {
		locked[folder.ID] = all || folder.ReadOnly
	}
	return locked
}

// remoteState is a worker node as the broker sees it now.
func remoteState(row settings.Node, paths []settings.NodePath, status hub.Status, running int, tools map[string]string, locked map[int64]bool) nodes.NodeState {
	state := nodes.NodeState{
		ID: row.ID, Priority: row.Priority, Priorities: map[nodes.Group]int{}, Groups: map[nodes.Group]bool{},
		Enabled: row.State == settings.NodeEnabled && status.Presence != nodes.Offline, Paused: row.Paused,
		Online: status.Presence == nodes.Online && status.Ready, MaxParallel: max(1, row.MaxParallel), Lanes: apiserver.ParseNodeHardware(row.Hardware).Lanes(row.Lanes),
		AllowTransfer: row.AllowTransfer, TempFreeBytes: status.TempFree, Roots: map[int64]nodes.RootAccess{},
		Capped: status.Capped, Cap: running + status.Free,
	}
	for _, group := range nodes.Groups {
		// A group whose tools differ from this instance's would answer differently.
		state.Groups[group] = row.Groups[string(group)] && row.Tools[string(group)] == tools[string(group)]
		if priority, set := row.Priorities[string(group)]; set {
			state.Priorities[group] = priority
		}
	}
	for _, path := range paths {
		if path.State == settings.PathMapped {
			state.Roots[path.RootFolderID] = nodes.RootAccess{Mapped: true, Writable: path.Writable && !locked[path.RootFolderID], Local: path.Local}
		}
	}
	return state
}

func (p *process) nodeStates() []nodes.NodeState {
	snapshot := p.cache.Snapshot()
	var states []nodes.NodeState
	lanes := false
	for _, row := range snapshot.Nodes() {
		if row.Builtin {
			states = append(states, builtinState(row))
			continue
		}
		status := p.hub.Status(row.ID)
		state := remoteState(row, snapshot.NodePaths(row.ID), status, len(p.hub.Working(row.ID)), p.toolVersions(), p.lockedRoots())
		lanes = lanes || (state.Enabled && state.Groups[nodes.GroupTranscode])
		states = append(states, state)
	}
	// With another machine converting, this one's limits have to hold here too, not only in the transcoder's slots.
	if lanes && p.pipeline != nil {
		for index := range states {
			if states[index].Builtin {
				states[index].Lanes = p.localLanes()
			}
		}
	}
	return states
}

func builtinState(row settings.Node) nodes.NodeState {
	state := nodes.NodeState{
		ID: row.ID, Builtin: true, Online: true, Enabled: row.State == settings.NodeEnabled, Paused: row.Paused,
		Priority: row.Priority, Priorities: map[nodes.Group]int{}, Groups: map[nodes.Group]bool{}, MaxParallel: row.MaxParallel,
	}
	for _, group := range nodes.Groups {
		state.Groups[group] = row.Groups[string(group)]
		if priority, set := row.Priorities[string(group)]; set {
			state.Priorities[group] = priority
		}
	}
	return state
}

// localLanes are this machine's conversion limits as they stand.
func (p *process) localLanes() map[string]int {
	global := transcodeSettings{cache: p.cache, hardware: p.transcoder}.Global()
	limits := global.Parallel
	if p.transcoder.Active() > 0 {
		limits = global.PlaybackParallel
	}
	return map[string]int{
		string(transcoder.LaneCPU): int(limits.CPU), string(transcoder.LaneGPU): int(limits.GPU),
		string(transcoder.LaneAudio): int(limits.Audio), string(transcoder.LaneBooks): int(limits.Books),
	}
}

// nodeLanes are the conversions worker nodes can run beside this machine's.
func (p *process) nodeLanes() map[transcoder.Lane]int {
	added := map[transcoder.Lane]int{}
	for _, state := range p.workerStates() {
		if !state.Enabled || state.Paused || !state.Online || !state.Groups[nodes.GroupTranscode] {
			continue
		}
		for lane, limit := range state.Lanes {
			added[transcoder.Lane(lane)] += limit
		}
	}
	return added
}

// workerStates are the worker nodes alone, without what depends on the transcoder.
func (p *process) workerStates() []nodes.NodeState {
	snapshot := p.cache.Snapshot()
	var states []nodes.NodeState
	for _, row := range snapshot.Nodes() {
		if !row.Builtin {
			states = append(states, remoteState(row, snapshot.NodePaths(row.ID), p.hub.Status(row.ID), 0, p.toolVersions(), p.lockedRoots()))
		}
	}
	return states
}

// convertsHere says this machine makes conversions itself.
func (p *process) convertsHere() bool {
	return slices.ContainsFunc(p.cache.Snapshot().Nodes(), func(row settings.Node) bool {
		return row.Builtin && row.State == settings.NodeEnabled && !row.Paused && row.Groups[string(nodes.GroupTranscode)]
	})
}

// hardwareOf is what a node said it can encode with.
func (p *process) hardwareOf(id int64) transcoder.Hardware {
	row, found := p.cache.Snapshot().NodeByID(id)
	if found && row.Builtin {
		return p.transcoder
	}
	hardware := apiserver.ParseNodeHardware(row.Hardware)
	// A node names only encoders that work.
	table := make(transcode.EncoderTable, len(hardware.Encoders))
	for index, one := range hardware.Encoders {
		table[index] = transcode.EncoderSupport{Engine: transcode.Accel(one.Engine), Codec: transcode.Codec(one.Codec), TenBit: one.TenBit, Working: true}
	}
	return table
}

// nodesConvert says a worker node may convert what this machine cannot.
func (p *process) nodesConvert() bool {
	return slices.ContainsFunc(p.workerStates(), func(state nodes.NodeState) bool {
		return state.Enabled && state.Groups[nodes.GroupTranscode]
	})
}

func (p *process) convertDelegated(ctx context.Context, conversion transcoder.Conversion) (transcoder.Product, error) {
	// A conversion a node makes takes none of this machine's slots, so it is counted here while one might.
	release := func() {}
	if len(p.nodeLanes()) > 0 {
		lane := transcoder.LaneAudio
		if conversion.Order.Plan.EncodesVideo {
			lane = transcoder.LaneCPU
			if here := conversion.Lanes(p.transcoder); len(here) > 0 {
				lane = here[0]
			}
		}
		release = p.pipeline.Slots.Reserve(lane)
	}
	defer release()
	return p.seam().Convert(ctx, conversion.Order.MediaObjectID, conversion, func(node int64) {
		row, found := p.cache.Snapshot().NodeByID(node)
		away := found && !row.Builtin
		if !away {
			row.Name = ""
		} else {
			release()
		}
		if conversion.Taken != nil {
			conversion.Taken(row.Name, p.hardwareOf(node))
		}
	}, p.pipeline.Convert)
}

// sizeTranscodePool lets as many conversion jobs run as every lane of every node holds.
func (p *process) sizeTranscodePool() {
	if p.dispatcher == nil {
		return
	}
	total := 0
	for _, limit := range p.nodeLanes() {
		total += limit
	}
	p.dispatcher.SetLimit(jobs.PoolTranscode, min(maxTranscodeJobs, transcodeJobs+total))
}

// toolVersions are what a node's answers have to match, by group of work; they are asked of the tools once.
func (p *process) toolVersions() map[string]string {
	p.toolsOnce.Do(func() { p.tools = toolVersions(context.Background(), mediatool.ExecRunner{}) })
	return p.tools
}

// prove lets another instance tell this very folder from a copy of it, which only a folder that may be written can.
func (p *process) prove(root settings.RootFolder) *pathmatch.Proof {
	if !root.Online || !root.Writable || root.ReadOnly || p.solarrMode().LibrariesReadOnly() {
		return nil
	}
	proof, err := pathmatch.Prover{FS: p.fsys, Clock: clock.NewSystem(), BinDir: library.RecycleBinDirectory}.Write(root.Path)
	if err != nil {
		p.logger.Warn("no proof written for a root folder", slog.Int64("root_folder", root.ID), slog.Any("error", err))
		return nil
	}
	return &proof
}

// nodeServices is the worker node side of the API.
func (p *process) nodeServices() *apiserver.Nodes {
	return &apiserver.Nodes{
		Hub:   p.hub,
		Prove: p.prove,
		Samples: func(ctx context.Context, root int64) ([]pathmatch.Sample, error) {
			return library.NewPhysical(p.library).SampleFilesForRoot(ctx, root, nodeSamples)
		},
		Changed: func(ctx context.Context, root int64, directories []string, full bool) error {
			for _, categoryID := range p.scannedRoots()[root] {
				var err error
				if full {
					_, err = scan.Enqueue(ctx, p.queue, root, categoryID, false)
				} else {
					_, err = scan.EnqueueDirectories(ctx, p.queue, root, categoryID, directories)
				}
				if err != nil {
					return err
				}
			}
			return nil
		},
		Reschedule: func() {
			p.broker.Changed()
			p.sizeTranscodePool()
		},
		Tools: p.toolVersions,
		Machine: func() apiserver.NodeMachine {
			return apiserver.NodeMachine{
				Engines: engineNames(p.transcoder), Cores: p.transcoder.CPUCores(), GPUPlaces: p.transcoder.EncodeEngines(), Lanes: p.localLanes(),
			}
		},
		Local: func(builtin int64) []hub.Work {
			var works []hub.Work
			for _, one := range p.broker.Running()[builtin] {
				works = append(works, hub.WorkOf(one.Kind, one.Group, one.Lane, one.Work))
			}
			return works
		},
		ReadOnly: func() bool { return p.solarrMode().LibrariesReadOnly() },
	}
}

// engineNames are the engines that work on this machine.
func engineNames(service *transcode.Service) []string {
	names := []string{}
	for _, row := range service.Encoders() {
		if row.Working && !slices.Contains(names, string(row.Engine)) {
			names = append(names, string(row.Engine))
		}
	}
	return names
}

// seam is where jobs hand their file work to the broker.
func (p *process) seam() delegate.Seam {
	return delegate.Seam{
		Sweeping: &p.sweeping,
		Broker:   func() *nodes.Broker { return p.broker },
		Roots:    p.rootPaths,
		Hardware: p.hardwareOf,
	}
}

// fileTool is the media tool every job reads and writes library files with.
func (p *process) fileTool() *delegate.Tool { return p.seam().Tool(mediatool.New(nil, 0)) }

// scanningTool is the tool as the scan uses it, so a node's scan group covers the scan's tag reads.
func scanningTool(tool mediatool.Tool) mediatool.Tool {
	if delegated, ok := tool.(*delegate.Tool); ok {
		return delegated.Scanning()
	}
	return tool
}

// localOSHash is how this machine takes a file's OpenSubtitles hash.
func (p *process) localOSHash(_ context.Context, name string) (string, error) {
	info, err := p.fsys.Stat(name)
	if err != nil {
		return "", err
	}
	return library.OSHash(p.fsys, name, info.Size)
}

// localPlace is how this machine copies a file.
func (p *process) localPlace(ctx context.Context, sourcePath, destPath string, sizeBytes int64, ladder []mover.PlaceMethod) (mover.PlaceMethod, error) {
	return mover.PlaceOne(ctx, p.fsys, sourcePath, destPath, sizeBytes, ladder)
}

// nodeSlots says who could take a job's reads of a root now.
func (p *process) nodeSlots(group nodes.Group, root int64) (builtin bool, remote int) {
	if p.broker == nil {
		return true, 0
	}
	return p.broker.Slots(group, root)
}
