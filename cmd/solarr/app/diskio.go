package app

import (
	"context"
	"encoding/json"
	"slices"
	"sort"
	"time"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/moving/moverjob"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/disklatency"
	"github.com/makearr/Solarr/internal/platform/iogate"
)

const (
	// unknownDiskGroup holds every job whose disk is not named in its payload.
	unknownDiskGroup = "*"
	// diskSlots is how many jobs use one disk at once; one of them is always kept free of bulk work.
	diskSlots = 2
	// unknownDiskSlots is wider because the group mixes several disks.
	unknownDiskSlots = 4
	// slowDiskLatency and stalledDiskLatency shrink a group's slots: a disk that answers slowly is already saturated.
	slowDiskLatency    = 250 * time.Millisecond
	stalledDiskLatency = time.Second
)

// jobClasses ranks the job types that read or write library disks; a type not listed is not held back.
var jobClasses = map[jobs.Type]iogate.Class{
	"import.run": iogate.ClassImport, "import.inspect": iogate.ClassImport,
	"import.place_unplaced": iogate.ClassImport, "import.download_watch": iogate.ClassImport,
	"music.tag_writeback": iogate.ClassTagWriteback,
	"move.apply":          iogate.ClassDrain, "link.identical": iogate.ClassProbe,
	"library.scan": iogate.ClassScan, "library.rescan": iogate.ClassScan,
	"library.probe":               iogate.ClassProbe,
	"library.statistics":          iogate.ClassStatistics,
	"library.recycle_bin_cleanup": iogate.ClassRecycleBin,
	"transcode.file":              iogate.ClassTranscode,
	"library.video_pictures":      iogate.ClassPreviews, "library.preview_cleanup": iogate.ClassPreviews,
}

// kindClasses overrides a job type's class for a batch that says what it is.
var kindClasses = map[string]iogate.Class{moverjob.DiskKindRename: iogate.ClassRename}

// stallPolicies sets when each job class counts as hung and its retry delay (user, 2026-11-10); floors are generous because a large copy reports nothing until it ends and cancelling restarts it from zero.
var stallPolicies = map[iogate.Class]jobs.StallPolicy{
	iogate.ClassImport:       {Floor: 45 * time.Minute, Restart: 15 * time.Second},
	iogate.ClassRename:       {Floor: 30 * time.Minute, Restart: 30 * time.Second},
	iogate.ClassTagWriteback: {Floor: 20 * time.Minute, Restart: 60 * time.Second},
	iogate.ClassDrain:        {Floor: 60 * time.Minute, Restart: 60 * time.Second},
	iogate.ClassScan:         {Floor: 30 * time.Minute, Restart: 5 * time.Minute},
	iogate.ClassProbe:        {Floor: 20 * time.Minute, Restart: 5 * time.Minute},
	iogate.ClassStatistics:   {Floor: 20 * time.Minute, Restart: 5 * time.Minute},
	iogate.ClassRecycleBin:   {Floor: 20 * time.Minute, Restart: 5 * time.Minute},
	iogate.ClassPreviews:     {Floor: 30 * time.Minute, Restart: 15 * time.Minute},
	iogate.ClassTranscode:    {Floor: 60 * time.Minute, Restart: 15 * time.Minute},
}

// StallPolicy is jobs.Watchdog: every job with a disk class is watched.
func (d *diskTurns) StallPolicy(job jobs.Job) (jobs.StallPolicy, bool) {
	class, gated := jobClasses[job.Type]
	if !gated {
		return jobs.StallPolicy{}, false
	}
	policy, watched := stallPolicies[class]
	return policy, watched
}

// diskLayout says which disk group a path or root folder is in; adapters.DiskManager answers it.
type diskLayout interface {
	GroupOfPath(path string) string
	GroupOfRoot(rootFolderID int64) (group, path string, found bool)
	PathOfGroup(group string) (string, bool)
}

// diskTurns makes each disk-bound job wait for its turn on its disk.
type diskTurns struct {
	gate    *iogate.Gate
	disks   diskLayout
	monitor *disklatency.Monitor
}

func newDiskTurns(disks diskLayout, monitor *disklatency.Monitor, c clock.Clock) *diskTurns {
	turns := &diskTurns{disks: disks, monitor: monitor}
	turns.gate = iogate.New(c, iogate.Options{Capacity: turns.slots, OnWait: turns.measure})
	return turns
}

// wholeRun are the job types that hold their disk for the entire run; every other listed type takes turns per batch.
var wholeRun = map[jobs.Type]bool{
	"library.statistics": true, "library.recycle_bin_cleanup": true, "library.preview_cleanup": true,
}

// Acquire is jobs.DiskGate: the turn of a job that holds one disk for its whole run.
func (d *diskTurns) Acquire(ctx context.Context, job jobs.Job) (func(), error) {
	class, gated := jobClasses[job.Type]
	if !gated || !wholeRun[job.Type] {
		return func() {}, nil
	}
	return d.gate.Acquire(ctx, d.groupOf(job), class)
}

// TurnsFor is jobs.DiskGate.
func (d *diskTurns) TurnsFor(job jobs.Job) iogate.Turns { return jobTurns{d: d, job: job} }

type jobTurns struct {
	d   *diskTurns
	job jobs.Job
}

// AcquirePaths takes one batch's turn on every disk under the paths.
func (t jobTurns) AcquirePaths(ctx context.Context, kind string, paths []string) (func(), error) {
	class, gated := jobClasses[t.job.Type]
	if !gated {
		return func() {}, nil
	}
	if kindClass, named := kindClasses[kind]; named {
		class = kindClass
	}
	return t.d.acquireGroups(ctx, class, paths)
}

// PlaybackTurns is what a viewer's requests take their turns with: always the most urgent class, no job around.
func (d *diskTurns) PlaybackTurns() iogate.Turns { return playbackTurns{d: d} }

type playbackTurns struct{ d *diskTurns }

func (t playbackTurns) AcquirePaths(ctx context.Context, _ string, paths []string) (func(), error) {
	return t.d.acquireGroups(ctx, iogate.ClassPlayback, paths)
}

// acquireGroups takes a slot on every disk group under the paths, in group order so two batches that need the same
// pair of disks cannot each hold one and wait for the other.
func (d *diskTurns) acquireGroups(ctx context.Context, class iogate.Class, paths []string) (func(), error) {
	seen := map[string]bool{}
	var groups []string
	for _, path := range paths {
		if group := d.disks.GroupOfPath(path); !seen[group] {
			seen[group] = true
			groups = append(groups, group)
		}
	}
	sort.Strings(groups)
	var releases []func()
	releaseAll := func() {
		for _, release := range slices.Backward(releases) {
			release()
		}
	}
	acquire := d.gate.Acquire
	if class == iogate.ClassScan {
		// The probe tool bounds the processes; a slot per folder would read a library of one-file folders file by file.
		acquire = d.gate.AcquireShared
	}
	for _, group := range groups {
		release, err := acquire(ctx, group, class)
		if err != nil {
			releaseAll()
			return nil, err
		}
		releases = append(releases, release)
	}
	return releaseAll, nil
}

// groupOf is the disk a whole-run job works on: its root folder's group when the payload names one.
func (d *diskTurns) groupOf(job jobs.Job) string {
	var named struct {
		RootFolderID int64 `json:"root_folder_id"`
	}
	if json.Unmarshal(job.Payload, &named) == nil && named.RootFolderID != 0 {
		if group, _, found := d.disks.GroupOfRoot(named.RootFolderID); found {
			return group
		}
	}
	return unknownDiskGroup
}

// slots is the group's width, narrowed while its disk answers slowly.
func (d *diskTurns) slots(group string) int {
	base := diskSlots
	if group == unknownDiskGroup {
		base = unknownDiskSlots
	}
	latency, measured := d.monitor.Latest(group)
	switch {
	case !measured:
		return base
	case latency >= stalledDiskLatency:
		return 1
	case latency >= slowDiskLatency:
		return max(1, base/2)
	default:
		return base
	}
}

// rootIdleWindow is how long a root's disk must have gone unused before the scheduled polls leave it alone.
const rootIdleWindow = 30 * time.Minute

// rootIdle is true when polling the root would only wake its disk: it has been read once and nothing has used it since.
func (d *diskTurns) rootIdle(root settings.RootFolder) bool {
	if root.CapacityCheckedAt == nil {
		return false
	}
	group, _, found := d.disks.GroupOfRoot(root.ID)
	return found && d.gate.Idle(group, rootIdleWindow)
}

// rootQuietForProbe is true when no other kind of work holds or waits for the disk of the root: the probe's own
// backlog of existing videos may use it then, and not while an import, a stream or another job needs it.
func (d *diskTurns) rootQuietForProbe(rootFolderID int64) bool {
	group, _, found := d.disks.GroupOfRoot(rootFolderID)
	return !found || d.gate.QuietFor(group, iogate.ClassProbe)
}

// measure times the group's disk now that a job waits for it; the monitor rate limits repeated asks.
func (d *diskTurns) measure(group string) {
	if path, found := d.disks.PathOfGroup(group); found {
		go d.monitor.Probe(group, path)
	}
}
