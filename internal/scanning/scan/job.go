package scan

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/filekind"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/iogate"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/platform/parallel"
)

// JobType is the registered type of a library scan.
const JobType = jobs.Type("library.scan")

// Definition declares how a scan behaves. It is bulk work: long, resumable, and it
// must never sit in front of anything a user is waiting on.
var Definition = jobs.Definition{
	Name: "Scanning the library",
	Type: JobType, Pool: jobs.PoolScan, Mutating: true, MaxAttempts: 3, Task: "scan", Continues: true,
}

// RescanJobType is the registered type of a rescan of named directories, run by the scan's own handler.
const RescanJobType = jobs.Type("library.rescan")

// RescanDefinition declares the folder rescan: the work of a few folders, in a pool of its own.
var RescanDefinition = jobs.Definition{
	Name: "Reading folders again",
	Type: RescanJobType, Pool: jobs.PoolRescan, Mutating: true, MaxAttempts: 3, Task: "scan",
}

// Payload is what a scan job carries.
type Payload struct {
	RootFolderID int64 `json:"root_folder_id"`
	// Full ignores the watermark and reads every directory, for a first scan or a
	// library whose timestamps are not to be trusted.
	Full bool `json:"full"`
	// CategoryID is the category this scan is scoped to, stated by the enqueuer because a root can belong to several; the consumer looks the category's policy up fresh at run time (ask, don't cache).
	CategoryID int64 `json:"category_id"`
	// Directories, when set, rescans only these directories (relative to the
	// root) and leaves the root's watermark and cursor alone. Used once an
	// album's tracklist exists, so files seen before it can be matched to tracks.
	Directories []string `json:"directories,omitempty"`
	// Realign says a refresh of these files' titles asked for this rescan, so OnSwept is not told and starts no other.
	Realign bool `json:"realign,omitempty"`
}

// ActionKeyFor deduplicates scans of one root: at most one may be active at a time
// (Invariant 16), because two sweeps of the same root would fight over one cursor.
func ActionKeyFor(rootFolderID int64) string {
	return fmt.Sprintf("%s:%d", JobType, rootFolderID)
}

// Observed is one file the sweep found, with what probing it reported. Probe.Err is
// set for a file that could not be read, which is not a reason to stop.
type Observed struct {
	File  Found
	Probe mediatool.Probe
}

// Consumer receives what a scan found, one committed batch at a time. Recording it
// in library.db is its job, not the scan's: the scan decides what changed, and
// deciding what a file *is* is the ADR-24 chain's question.
type Consumer interface {
	Observe(ctx context.Context, root settings.RootFolder, categoryID int64, batch []Observed) error
}

// Roots resolves a root folder. They are settings.db policy (ADR-25), so the job
// asks rather than reading the table.
type Roots interface {
	RootFolder(id int64) (settings.RootFolder, bool)
}

// Housekeeping is a library's File Management at disk scan (Sonarr's), implemented by the media
// type (ADR-23). It is best effort: a failure is logged and never fails the scan.
type Housekeeping interface {
	AfterSweep(ctx context.Context, root settings.RootFolder, categoryID int64, outcome SweepOutcome) error
}

// SweepOutcome is what a finished sweep hands to Housekeeping.
type SweepOutcome struct {
	// MissingSince is when a full sweep marked its missing paths; zero after an incremental one.
	MissingSince     time.Time
	EmptyDirectories []string
}

// Sweep is what a media type brings to the sweep of its libraries (ADR-23).
type Sweep struct {
	Consumer Consumer
	// Include decides which files are worth probing. Nil takes everything.
	Include func(relPath string) bool
	// Probe picks the included files ffprobe can read (a book library's audio, not its ebooks); nil probes all.
	Probe func(relPath string) bool
	// GatherFiles, above zero, hands folders of few files to the consumer together, about this many at a time.
	GatherFiles int
	// Claim says how firmly a file is this type's when a root holds several types of one library; nil claims weakly.
	Claim func(relPath string) Claim
	// Housekeeping is optional.
	Housekeeping Housekeeping
	// OnSwept is optional: told after every sweep of a root and every rescan of single directories, so what follows from
	// new files (counts, probing, a new title's details) does not wait for its periodic run.
	OnSwept func(context.Context)
}

// Sweeps answers the sweep of the media type a category holds; false when no media type scans it.
type Sweeps interface {
	SweepFor(categoryID int64) (Sweep, bool)
}

// Walker lists a root folder's files, on this machine or through the node broker.
type Walker interface {
	Sweep(ctx context.Context, root string, state State, options Options, emit func(context.Context, Batch) error) (Result, error)
	Directory(ctx context.Context, root, relative string, include func(relPath string) bool) (Batch, error)
}

// Job sweeps one root folder per run: the first job handler in the codebase.
type Job struct {
	sweeper Walker
	// local answers the quick looks main takes itself.
	local    Sweeper
	scans    library.Scans
	roots    Roots
	tool     mediatool.Tool
	sweeps   Sweeps
	physical library.Physical
	clock    clock.Clock
	logger   *slog.Logger
	// sliceBudget bounds one run of a root walk; the walk resumes from its cursor in the job that follows.
	measurements Measurements
	sliceBudget  time.Duration
	fsys         fsx.FS
	waiting      Waiting
	releaseName  func(relPath string) (library.NameRelease, bool)
	slots        nodes.Slots
	// reads holds a *rootReads per root folder that other nodes help read.
	reads sync.Map
}

// Config is what a Job needs. Every field is required except Logger.
type Config struct {
	FS       fsx.FS
	Scans    library.Scans
	Roots    Roots
	Tool     mediatool.Tool
	Sweeps   Sweeps
	Physical library.Physical
	Clock    clock.Clock
	Logger   *slog.Logger
	// Walker wraps the sweep, e.g. to run it as an errand; nil walks FS directly.
	Walker func(Sweeper) Walker
	// SliceBudget is how long one run walks a root before it yields its pool slot; zero takes DefaultSliceBudget.
	SliceBudget time.Duration
	// Measurements keeps what the scan's probe measured; nil leaves every file to the probe sweep.
	Measurements Measurements
	// Waiting lists the files ffprobe cannot read and asks again later; nil leaves them unrecorded.
	Waiting Waiting
	// Slots says what worker nodes can read beside this machine; nil is none.
	Slots nodes.Slots
	// ReleaseName reads the release a file name still states; nil reads none.
	ReleaseName func(relPath string) (library.NameRelease, bool)
}

// DefaultSliceBudget keeps a 200,000-file music walk from holding a scan slot for hours while small libraries wait.
const DefaultSliceBudget = 10 * time.Minute

// NewJob builds the handler.
func NewJob(config Config) *Job {
	logger := config.Logger
	if logger == nil {
		logger = slog.Default()
	}
	budget := config.SliceBudget
	if budget <= 0 {
		budget = DefaultSliceBudget
	}
	var walker Walker = NewSweeper(config.FS, config.Clock)
	if config.Walker != nil {
		walker = config.Walker(NewSweeper(config.FS, config.Clock))
	}
	return &Job{
		measurements: config.Measurements,
		waiting:      config.Waiting,
		releaseName:  config.ReleaseName,
		fsys:         config.FS,
		sliceBudget:  budget,
		sweeper:      walker,
		local:        NewSweeper(config.FS, config.Clock),
		scans:        config.Scans,
		roots:        config.Roots,
		tool:         config.Tool,
		sweeps:       config.Sweeps,
		physical:     config.Physical,
		clock:        config.Clock,
		logger:       logger,
	}
}

// Run sweeps the root the payload names, probing each committed batch and handing it
// to the consumer. Progress is persisted per batch, so a restart resumes rather than
// rescanning (section 10.4, ADR-3).
func (j *Job) Run(ctx context.Context, job jobs.Job) error {
	var payload Payload
	if err := json.Unmarshal(job.Payload, &payload); err != nil {
		// A payload this process cannot read will not become readable on a retry.
		return jobs.Terminalf("scan.payload", string(job.Type), err)
	}

	root, found := j.roots.RootFolder(payload.RootFolderID)
	if !found {
		return jobs.Terminalf("scan.root", string(job.Type),
			fmt.Errorf("root folder %d is not configured", payload.RootFolderID))
	}
	if err := j.physical.FinishPendingRecounts(ctx); err != nil {
		j.logger.Warn("counts after files went missing not all brought right", slog.Any("error", err))
	}
	// An unmounted root is a reason to wait, never to conclude the library is gone
	// (section 10.4). Retrying is exactly right: the disk may come back.
	if !root.Online {
		return jobs.Retryablef("scan.root", string(job.Type),
			fmt.Errorf("root folder %d (%s) is offline", root.ID, root.Path))
	}

	sweep, found := j.sweeps.SweepFor(payload.CategoryID)
	if !found {
		// A library whose media type has no module will not gain one on a retry.
		return jobs.Terminalf("scan.media_type", string(job.Type),
			fmt.Errorf("no media type scans category %d", payload.CategoryID))
	}

	if len(payload.Directories) > 0 {
		return j.rescanDirectories(ctx, root, sweep, payload, job.Progress)
	}

	progress, err := j.scans.Progress(ctx, root.ID)
	if err != nil {
		return err
	}
	// A cursor is a sweep under way: this run continues it, in the mode it began in, from when it began.
	resumed := progress.Cursor != ""
	run := library.ScanRun{StartedAt: j.clock.Now(), Full: payload.Full}
	if resumed && !progress.RunStartedAt.IsZero() {
		run = library.ScanRun{StartedAt: progress.RunStartedAt, Full: progress.RunFull, FilesSeen: progress.FilesSeen}
	}
	if err := j.scans.Start(ctx, root.ID, j.clock.Now(), run); err != nil {
		return err
	}

	state := State{SweptThrough: progress.SweptThrough, Cursor: progress.Cursor}
	if payload.Full {
		// The last sweep's count is the best estimate of this one's, for the status bar's ETA.
		job.Progress.Set(run.FilesSeen, progress.FilesFound)
	}
	departed := &departures{job: j, root: root}
	spent := &timing{}
	defer j.logTiming(root.ID, spent, j.clock.Now())
	flow := pipeline{
		work: ctx,
		observe: func(ctx context.Context, batch Batch) error {
			if err := j.observe(ctx, root, sweep, payload.CategoryID, batch, spent, payload.Full); err != nil {
				return err
			}
			job.Progress.Add(int64(len(batch.Files)))
			return nil
		},
		extra: func() int { return j.elsewhere(root.ID) },
		advance: func(ctx context.Context, directory string, files int64) error {
			return j.scans.Advance(ctx, root.ID, directory, files)
		},
	}
	sliceCtx, endSlice := context.WithTimeout(ctx, j.sliceBudget)
	defer endSlice()
	result, err := j.sweeper.Sweep(sliceCtx, root.Path, state,
		Options{
			Full: payload.Full, Include: sweep.Include, GatherFiles: sweep.GatherFiles,
			OnDirectoryRead: departed.read, OnPassed: func(_ context.Context, directory string) error {
				flow.pass(directory)
				job.Progress.MarkAdvance()
				return nil
			},
			OnUnreadable: func(ctx context.Context, directory string, err error) error {
				return j.keepUnreadable(ctx, root, directory, err)
			},
			RemoveStaleInFlight: root.Writable && !root.ReadOnly,
		}, func(ctx context.Context, batch Batch) error {
			offered := j.clock.Now()
			defer func() { spent.handOn.Add(int64(j.clock.Now().Sub(offered))) }()
			return flow.submit(ctx, batch)
		})
	spent.listing.Store(int64(result.ListingWait))
	defer departed.finish(ctx, sweep, payload.CategoryID)
	if waited := flow.wait(ctx); err == nil || (sliceCtx.Err() != nil && waited != nil) {
		err = waited
	}
	if err != nil {
		// Directories passed without a read are not written one by one; a slice that ends keeps its place all the same.
		if persistErr := flow.persistSettled(ctx); persistErr != nil {
			j.logger.Warn("scan place not saved", slog.Int64("root_folder_id", root.ID), slog.Any("error", persistErr))
		}
	}
	if err != nil && ctx.Err() == nil && sliceCtx.Err() != nil && errors.Is(err, context.DeadlineExceeded) {
		j.logger.Info("library scan yielding", slog.Int64("root_folder_id", root.ID), slog.Duration("after", j.sliceBudget))
		return fmt.Errorf("scan of root %d: %s spent: %w", root.ID, j.sliceBudget, jobs.ErrYield)
	}
	if err != nil {
		// Nothing to record: each batch persisted its own cursor as it committed,
		// which is also what survives the process simply being killed.
		return err
	}

	// The watermark is when the whole sweep began: a directory changed behind an earlier run's walk is read next time.
	sweptThrough := run.StartedAt
	// Only a sweep that read everything knows the root's size; an incremental one counted what changed.
	filesFound := progress.FilesFound
	if readsAll := run.Full || progress.SweptThrough.IsZero(); readsAll {
		filesFound = run.FilesSeen + int64(result.FilesFound)
	}
	finished := library.FinishedScan{
		SweptThrough:    sweptThrough,
		FinishedAt:      j.clock.Now(),
		FilesFound:      filesFound,
		DirectoriesRead: int64(result.DirectoriesRead),
	}
	if err := j.scans.Finish(ctx, root.ID, finished); err != nil {
		return err
	}
	j.logger.Info("library scan finished",
		slog.Int64("root_folder_id", root.ID), slog.String("path", root.Path),
		slog.Int("files_read", result.FilesFound),
		slog.Int("directories_read", result.DirectoriesRead),
		slog.Int("directories_visited", result.DirectoriesVisited))

	// Only a full sweep visited every directory, so only it is evidence that an unobserved path is gone (section 10.4); an incremental sweep skips unchanged directories and would wrongly mark their contents missing.
	// A resumed sweep counts when all of it was full and began at run.StartedAt (earlier runs saw what lies before the cursor); one whose start was not kept, or a cursor an incremental sweep left, proves nothing gone.
	wholeRun := run.Full && (!resumed || !progress.RunStartedAt.IsZero())
	outcome := SweepOutcome{EmptyDirectories: result.EmptyDirectories}
	if wholeRun && j.markMissing(ctx, root, sweptThrough) {
		outcome.MissingSince = sweptThrough
	}
	if j.releaseName != nil {
		if _, err := j.physical.RecordNameReleases(ctx, root.ID, j.releaseName); err != nil {
			j.logger.Warn("releases not read from file names", slog.Int64("root_folder_id", root.ID), slog.Any("error", err))
		}
	}
	if sweep.Housekeeping != nil {
		if err := sweep.Housekeeping.AfterSweep(ctx, root, payload.CategoryID, outcome); err != nil {
			j.logger.Warn("scan housekeeping failed", slog.Int64("root_folder_id", root.ID), slog.Any("error", err))
		}
	}
	if sweep.OnSwept != nil {
		sweep.OnSwept(ctx)
	}
	return nil
}

// rescanDirectories reads and observes only the named directories. It records
// no scan progress: it did not walk the root, so it is no evidence about the
// rest of it; it marks missing only the files of a directory it listed itself.
func (j *Job) rescanDirectories(
	ctx context.Context, root settings.RootFolder, sweep Sweep, payload Payload, progress *jobs.Progress,
) error {
	files := 0
	departed := &departures{job: j, root: root}
	defer departed.finish(ctx, sweep, payload.CategoryID)
	progress.SetTotal(int64(len(payload.Directories)))
	var changed []Batch
	for _, directory := range payload.Directories {
		if err := ctx.Err(); err != nil {
			return jobs.Retryablef("scan.context", string(JobType), err)
		}
		// A watched root also reports what is written into its recycle bin, and those files have left the library.
		if library.InRecycleBin(directory) {
			progress.Add(1)
			continue
		}
		batch, err := j.sweeper.Directory(ctx, root.Path, directory, sweep.Include)
		if err != nil {
			return err
		}
		if batch.Vanished {
			err = departed.vanished(ctx, directory)
		} else {
			err = departed.read(ctx, directory, batch.Listed)
		}
		if err != nil {
			return err
		}
		if len(batch.Files) == 0 {
			progress.Add(1)
			continue
		}
		changed = append(changed, batch)
		files += len(batch.Files)
	}
	// Identified side by side as a sweep's are: one lookup after another, a few dozen waiting folders took many minutes.
	failed := parallel.Do(ctx, len(changed), observeConcurrency+j.elsewhere(root.ID), func(ctx context.Context, index int) error {
		defer progress.Add(1)
		return j.observe(ctx, root, sweep, payload.CategoryID, changed[index], &timing{}, false)
	})
	if err := errors.Join(failed...); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return jobs.Retryablef("scan.context", string(JobType), err)
	}
	j.logger.Info("library directories rescanned",
		slog.Int64("root_folder_id", root.ID), slog.Int("directories", len(payload.Directories)),
		slog.Int("files", files))
	if sweep.OnSwept != nil && !payload.Realign {
		sweep.OnSwept(ctx)
	}
	return nil
}

// A full sweep that would mark more than this many of a root's paths missing, and more than one in
// MassVanishShare of them, holds the marking back: a mount that failed for one sweep is not a deleted library.
const (
	massVanishFloor = 50
	MassVanishShare = 20
)

// A folder below the root with more than subtreeFloor files that loses more than half of them is held the same way,
// however small a share of the root that is: a file system mounted inside the root has gone missing.
const subtreeFloor = 100

// MassVanish reports whether vanishing paths out of a root's total are too many to believe without a person.
func MassVanish(vanishing, total int64) bool {
	return vanishing > massVanishFloor && vanishing*MassVanishShare > total
}

// lostSubtree names the outermost folder below the root that lost more than half of its more than subtreeFloor files,
// "" when none did. vanishing are the paths a sweep would mark, relative to the root.
func (j *Job) lostSubtree(ctx context.Context, rootID int64, vanishing []string) (string, error) {
	lost := map[string]int{}
	for _, relPath := range vanishing {
		for directory := path.Dir(relPath); directory != "."; directory = path.Dir(directory) {
			lost[directory]++
		}
	}
	// Losing half of more than subtreeFloor files takes more than half of subtreeFloor.
	candidates := slices.DeleteFunc(slices.Sorted(maps.Keys(lost)), func(directory string) bool { return lost[directory] <= subtreeFloor/2 })
	for _, directory := range candidates {
		below, err := j.physical.PresentPathsBelow(ctx, rootID, directory)
		if err != nil {
			return "", err
		}
		if len(below) > subtreeFloor && lost[directory]*2 > len(below) {
			return directory, nil
		}
	}
	return "", nil
}

// keepUnreadable notes the known files below a directory Solarr may not read as seen: it is no evidence that they are gone.
func (j *Job) keepUnreadable(ctx context.Context, root settings.RootFolder, directory string, reason error) error {
	j.logger.Warn("folder skipped, Solarr may not read it", slog.Int64("root_folder_id", root.ID), slog.String("directory", directory), slog.Any("error", reason))
	below, err := j.physical.PresentPathsBelow(ctx, root.ID, directory)
	if err != nil {
		return err
	}
	for chunk := range slices.Chunk(below, DefaultBatchSize) {
		relPaths := make([]string, len(chunk))
		for index, file := range chunk {
			relPaths[index] = file.RelPath
		}
		if err := j.physical.NoteSeen(ctx, root.ID, relPaths, j.clock.Now().Unix()); err != nil {
			return err
		}
	}
	return nil
}

// markMissing answers whether it marked: best-effort cleanup, not the sweep's core job, so a failure is logged. A mass
// vanish is held for someone to accept (Root folders) and nothing changes until then.
func (j *Job) markMissing(ctx context.Context, root settings.RootFolder, sweptThrough time.Time) bool {
	vanishing, total, err := j.physical.Vanishing(ctx, root.ID, sweptThrough)
	if err != nil {
		j.logger.Warn("mark missing failed", slog.Int64("root_folder_id", root.ID), slog.Any("error", err))
		return false
	}
	var subtree string
	if vanishing > subtreeFloor/2 && !MassVanish(vanishing, total) {
		paths, err := j.physical.VanishingPaths(ctx, root.ID, sweptThrough)
		if err == nil {
			subtree, err = j.lostSubtree(ctx, root.ID, paths)
		}
		if err != nil {
			j.logger.Warn("mark missing failed", slog.Int64("root_folder_id", root.ID), slog.Any("error", err))
			return false
		}
	}
	if subtree != "" || MassVanish(vanishing, total) {
		if err := j.scans.HoldVanished(ctx, root.ID, vanishing, sweptThrough); err != nil {
			j.logger.Warn("hold vanished files failed", slog.Int64("root_folder_id", root.ID), slog.Any("error", err))
		}
		j.logger.Error("a full scan found most of a root folder's or one of its folders' files gone and marked none of them missing; "+
			"if they were deleted on purpose, accept it under Storage -> Root folders",
			slog.Int64("root_folder_id", root.ID), slog.String("path", root.Path),
			slog.Int64("vanished", vanishing), slog.Int64("of", total), slog.String("folder", subtree))
		return false
	}
	if err := j.scans.ClearVanished(ctx, root.ID); err != nil {
		j.logger.Warn("clear vanished files failed", slog.Int64("root_folder_id", root.ID), slog.Any("error", err))
	}
	marked, err := j.physical.MarkMissing(ctx, root.ID, sweptThrough)
	if err != nil {
		j.logger.Warn("mark missing failed",
			slog.Int64("root_folder_id", root.ID), slog.String("path", root.Path),
			slog.Any("error", err))
		return false
	}
	j.logger.Info("library paths marked missing",
		slog.Int64("root_folder_id", root.ID), slog.String("path", root.Path),
		slog.Int("marked", marked))
	return true
}

// observe probes one batch in a single mediatool call and hands it to the consumer; a file the sweep does not probe
// goes with an empty probe.
func (j *Job) observe(ctx context.Context, root settings.RootFolder, sweep Sweep, categoryID int64, batch Batch, spent *timing, skipUnchanged bool) error {
	batch, err := j.withoutSettled(ctx, root, batch, skipUnchanged)
	if err != nil || len(batch.Files) == 0 {
		return err
	}
	var paths []string
	var probed []int
	for index, file := range batch.Files {
		if sweep.Probe == nil || sweep.Probe(file.RelPath) {
			paths, probed = append(paths, path.Join(root.Path, file.RelPath)), append(probed, index)
		}
	}

	var probes []mediatool.Probe
	asked := j.clock.Now()
	err = j.shared(ctx, root.ID, func(ctx context.Context) error {
		return iogate.OnDisk(ctx, "", paths, func() (readErr error) {
			started := j.clock.Now()
			spent.diskWait.Add(int64(started.Sub(asked)))
			probes, readErr = j.tool.ReadTags(ctx, paths)
			spent.probing.Add(int64(j.clock.Now().Sub(started)))
			return readErr
		})
	})
	if err != nil {
		return fmt.Errorf("scan: probe %s: %w", batch.Directory, err)
	}
	if len(probes) != len(paths) {
		return fmt.Errorf("scan: probed %d of %d files in %s",
			len(probes), len(paths), batch.Directory)
	}

	observed := make([]Observed, len(batch.Files))
	for index, file := range batch.Files {
		observed[index] = Observed{File: file}
	}
	unreadable := 0
	var firstFailure error
	for at, index := range probed {
		observed[index].Probe = probes[at]
		if probes[at].Err != nil {
			unreadable++
			firstFailure = cmp.Or(firstFailure, probes[at].Err)
		}
	}
	if unreadable > 0 {
		// Named, never silent: a directory of files nothing can read is how a
		// misconfigured library looks.
		j.logger.Warn("files could not be probed",
			slog.Int64("root_folder_id", root.ID),
			slog.String("directory", batch.Directory),
			slog.Int("unreadable", unreadable), slog.Int("of", len(batch.Files)), slog.Any("first_error", firstFailure))
	}

	started := j.clock.Now()
	err = sweep.Consumer.Observe(ctx, root, categoryID, observed)
	if err == nil && j.measurements != nil {
		j.keepProbes(ctx, root.ID, observed)
	}
	if err == nil && unreadable > 0 {
		j.recordUnreadable(ctx, root, observed)
	}
	if err == nil {
		j.rememberMtimes(ctx, root, batch.Files)
	}
	took := j.clock.Now().Sub(started)
	spent.identifying.Add(int64(took))
	spent.batches.Add(1)
	spent.files.Add(int64(len(batch.Files)))
	if took >= slowDirectory {
		j.logger.Info("slow directory", slog.Int64("root_folder_id", root.ID), slog.String("directory", batch.Directory),
			slog.Int("files", len(batch.Files)), slog.Duration("identifying", took.Round(time.Second)))
	}
	return err
}

// IsAudio reports a path worth probing as music: an Include function rather than a list in the sweep, because a media
// type decides what its own files look like (ADR-23); the kinds themselves are filekind's one table.
func IsAudio(relPath string) bool { return filekind.Of(relPath) == filekind.Audio }

// EnqueueDirectories submits a rescan of only these directories; its action key names them, not the root, so it never touches the root's cursor (Invariant 16) and is not dropped when an ordinary scan is active.
func EnqueueDirectories(
	ctx context.Context, queue *jobs.Queue, rootFolderID, categoryID int64, directories []string,
) (jobs.EnqueueResult, error) {
	return enqueueDirectories(ctx, queue, Payload{RootFolderID: rootFolderID, CategoryID: categoryID, Directories: directories})
}

// EnqueueRealign is EnqueueDirectories for files whose title was just refreshed: see Payload.Realign.
func EnqueueRealign(
	ctx context.Context, queue *jobs.Queue, rootFolderID, categoryID int64, directories []string,
) (jobs.EnqueueResult, error) {
	return enqueueDirectories(ctx, queue, Payload{RootFolderID: rootFolderID, CategoryID: categoryID, Directories: directories, Realign: true})
}

func enqueueDirectories(ctx context.Context, queue *jobs.Queue, rescan Payload) (jobs.EnqueueResult, error) {
	sorted := slices.DeleteFunc(slices.Clone(rescan.Directories), library.InRecycleBin)
	// A payload that names no directory would scan the whole root.
	if len(sorted) == 0 && len(rescan.Directories) > 0 {
		return jobs.EnqueueResult{}, nil
	}
	slices.Sort(sorted)
	sorted = slices.Compact(sorted)
	rescan.Directories = sorted
	payload, err := json.Marshal(rescan)
	if err != nil {
		return jobs.EnqueueResult{}, fmt.Errorf("scan: encode payload: %w", err)
	}
	digest := sha256.Sum256([]byte(strings.Join(sorted, "\x00")))
	return queue.Enqueue(ctx, jobs.Request{
		Type:      RescanJobType,
		ActionKey: fmt.Sprintf("%s:directories:%x", ActionKeyFor(rescan.RootFolderID), digest[:8]),
		Priority:  jobs.PriorityLow,
		Payload:   payload,
	})
}

// Enqueue submits a scan of one root, scoped to categoryID, deduplicated by
// ActionKeyFor.
func Enqueue(ctx context.Context, queue *jobs.Queue, rootFolderID, categoryID int64, full bool) (jobs.EnqueueResult, error) {
	payload, err := json.Marshal(Payload{RootFolderID: rootFolderID, CategoryID: categoryID, Full: full})
	if err != nil {
		return jobs.EnqueueResult{}, fmt.Errorf("scan: encode payload: %w", err)
	}
	return queue.Enqueue(ctx, jobs.Request{
		Type:      JobType,
		ActionKey: ActionKeyFor(rootFolderID),
		Priority:  jobs.PriorityLow,
		Payload:   payload,
	})
}
