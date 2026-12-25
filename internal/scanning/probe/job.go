// Package probe fills ADR-39's measured half: a background sweep that ffprobes files with no measured_attributes_id, kept apart from scan (todo 4.2) so a scan's write transaction stays bounded and probing runs at the lowest priority without blocking identification.
package probe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path"
	"sync/atomic"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/platform/artwork"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/filekind"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/iogate"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/platform/previewstore"
)

// JobType is the registered type of the background probe sweep.
const JobType = jobs.Type("library.probe")

// ActionKey deduplicates the sweep: global, not per-root, since it walks
// every root's unmeasured files in one pass (Invariant 16).
const ActionKey = "library.probe"

// Definition declares how probing behaves: background, lowest priority,
// retried on transient failure, never blocking anything a user is waiting on.
var Definition = jobs.Definition{
	Name: "Reading file details and making video pictures",
	Type: JobType, Pool: jobs.PoolFiles, Mutating: true, MaxAttempts: 3, Task: "probe", Continues: true,
}

// batchSize bounds how many unmeasured files one pass asks the store for, as EnrichJob does: each file's writes are their own transaction, so a shutdown loses at most one batch of progress.
const batchSize = 100

// yieldAfter is how long a sweep runs before it gives up its slot to jobs waiting in the pool: a first sweep of a
// 200,000-file library held it for hours while download polling and rescans waited (found 2026-09-28). With nothing
// waiting it keeps going, so the run is one honest task rather than a new one every two minutes.
const yieldAfter = 2 * time.Minute

// shouldYield is whether the sweep, running since started, must make way for another job.
func (j *Job) shouldYield(ctx context.Context, started time.Time) bool {
	if j.clock.Now().Sub(started) < yieldAfter {
		return false
	}
	return j.waiting == nil || j.waiting(ctx)
}

// freshFile is how long a video counts as a new import, hashed at once whatever else uses its disk.
const freshFile = time.Hour

// whileDiskQuiet fills a batch with the videos to hash now: a new import always, an existing video only while nothing
// else uses its disk. The others stay unrecorded and are listed again by the next sweep.
func (j *Job) whileDiskQuiet(group nodes.Group, pageSize, afterID int64, list func(after, size int64) ([]library.UnmeasuredFile, error)) ([]library.UnmeasuredFile, error) {
	if j.diskQuiet == nil {
		return list(afterID, pageSize)
	}
	var batch []library.UnmeasuredFile
	for int64(len(batch)) < pageSize {
		page, err := list(afterID, pageSize)
		if err != nil || len(page) == 0 {
			return batch, err
		}
		for _, file := range page {
			if int64(len(batch)) < pageSize && (j.mayReadHere(file) || j.elsewhere(group, file.RootFolderID) > 0) {
				batch = append(batch, file)
			}
		}
		afterID = page[len(page)-1].MediaObjectID
		if int64(len(page)) < pageSize {
			break
		}
	}
	return batch, nil
}

// mayReadHere says a video may be hashed on this machine now: a new import always, another while its disk is quiet.
func (j *Job) mayReadHere(file library.UnmeasuredFile) bool {
	return j.diskQuiet == nil || file.FirstSeenAt >= j.clock.Now().Add(-freshFile).Unix() || j.diskQuiet(file.RootFolderID)
}

// elsewhere is how many files of a root other nodes can read at once for a group.
func (j *Job) elsewhere(group nodes.Group, root int64) int {
	if j.slots == nil {
		return 0
	}
	_, remote := j.slots(group, root)
	return remote
}

// parallelFiles is how many video files the hash backfills read at once.
func (j *Job) parallelFiles() int {
	if j.parallel == nil {
		return 1
	}
	return max(1, j.parallel())
}

// rootPath is the path of a root folder, empty when it is not configured.
func (j *Job) rootPath(rootID int64) string {
	if root, found := j.roots.RootFolder(rootID); found {
		return root.Path
	}
	return ""
}

// rootPressure is how much slower a root's disk is than it normally is; 1 when nothing is measured.
func (j *Job) rootPressure(rootPath string) float64 {
	if j.pressure == nil {
		return 1
	}
	return j.pressure(rootPath)
}

// Roots resolves a root folder by id. They are settings.db policy (ADR-25),
// so the job asks rather than reading the table -- the same interface
// internal/scanning/scan already asks of its own Roots dependency.
type Roots interface {
	RootFolder(id int64) (settings.RootFolder, bool)
}

// Job probes every media_object with no measured half yet, in bounded,
// resumable batches, until none remain or the context is cancelled.
type Job struct {
	physical    library.Physical
	subtitles   library.Subtitles
	parallel    func() int
	pressure    func(rootPath string) float64
	coverage    library.ProbeCoverage
	roots       Roots
	tool        mediatool.Tool
	oshash      func(ctx context.Context, path string) (string, error)
	fs          fsx.FS
	hashing     func() bool
	verifying   func() bool
	previews    func() bool
	previewsDir string
	clock       clock.Clock
	logger      *slog.Logger
	waiting     func(ctx context.Context) bool
	diskQuiet   func(rootFolderID int64) bool
	slots       nodes.Slots
	stashRoots  func() []int64
	stashDone   func(ctx context.Context)
	peers       PeerFacts
	// stashTaken says a peer answered a stash phash in the stash pass, so the libraries are told of it.
	stashTaken atomic.Bool
	probed     func(ctx context.Context)
	audio      AudioChecker
	// forced is the pictures a person asked for from Settings (a PicturesMode), made whatever the settings say.
	forced atomic.Value
	// resumeAt is each list's place when a run yielded, so the continuation does not re-read the files that failed first.
	resumeAt [8]atomic.Int64
}

// Config is what a Job needs. Every field is required except Logger.
type Config struct {
	Physical library.Physical
	// Subtitles keeps each probed video's subtitle tracks; the zero value keeps none.
	Subtitles library.Subtitles
	Coverage  library.ProbeCoverage
	Roots     Roots
	Tool      mediatool.Tool
	// OSHash takes a file's OpenSubtitles hash, through the broker when one is wired; nil reads it through FS.
	OSHash func(ctx context.Context, path string) (string, error)
	// FS lists the folder of a video for subtitle files beside it; nil leaves those out.
	FS fsx.FS
	// PerceptualHashing says whether videos are hashed this run; nil means always.
	PerceptualHashing func() bool
	// VerifyFiles says whether the end of each probed file is decoded to find cut-short ones; nil means never.
	VerifyFiles func() bool
	// VideoPreviews says whether the hashing also keeps a single frame and a sheet of each video in PreviewsDir; nil means never.
	VideoPreviews func() bool
	PreviewsDir   string
	Clock         clock.Clock
	Logger        *slog.Logger
	// Slots says what worker nodes can read beside this machine; nil is none.
	Slots nodes.Slots
	// ParallelFiles is how many video files the hash backfills read at once; nil or below 2 reads one at a time.
	ParallelFiles func() int
	// RootPressure is how much slower a root folder's disk is than it normally is (1 is normal); the hash and preview
	// backfills read a root with more files at once only while it holds, and fewer when it slows. Nil never backs off.
	RootPressure func(rootPath string) float64
	// OthersWaiting says whether other jobs of the pool are queued behind this one; nil means always, so the sweep yields as it always did.
	OthersWaiting func(ctx context.Context) bool
	// DiskQuiet says whether nothing but this sweep uses the disk of a root folder; the backlog of existing videos waits for it, a new import does not. Nil means always quiet.
	DiskQuiet func(rootFolderID int64) bool
	// StashPhashRoots are the roots of the libraries whose type recognises a file by its Stash phash; nil means none.
	StashPhashRoots func() []int64
	// StashPhashed is told after a run hashed files, so their libraries ask about them again; nil tells no one.
	StashPhashed func(ctx context.Context)
	// Probed is told after a run measured files, so what depends on a measured file (subtitles) can look again; nil tells no one.
	Probed func(ctx context.Context)
	// Peers is asked about files before they are read; nil asks no one.
	Peers PeerFacts
	// Audio measures the audio files of libraries with audio checks on; nil measures nothing.
	Audio AudioChecker
}

// NewJob builds the handler.
func NewJob(config Config) *Job {
	logger := config.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Job{
		physical: config.Physical, subtitles: config.Subtitles, coverage: config.Coverage, roots: config.Roots,
		tool: config.Tool, oshash: config.OSHash, fs: config.FS, hashing: config.PerceptualHashing, verifying: config.VerifyFiles, previews: config.VideoPreviews, parallel: config.ParallelFiles, pressure: config.RootPressure, previewsDir: config.PreviewsDir, clock: config.Clock, logger: logger, waiting: config.OthersWaiting, diskQuiet: config.DiskQuiet, slots: config.Slots,
		stashRoots: config.StashPhashRoots, stashDone: config.StashPhashed, probed: config.Probed, audio: config.Audio, peers: config.Peers,
	}
}

// Run implements jobs.Handler. Its passes are the priorities: probing and the end-of-file decode that finds broken files
// first, then oshash, then the Stash phash and previews, then audio fingerprints.
// It has no cursor across runs, only within one, so a file failing its probe cannot spin the batch; the next scheduled run asks the same question again.
func (j *Job) Run(ctx context.Context, request jobs.Job) error {
	started := j.clock.Now()
	total, failed := 0, 0
	hashPictures, previews, _ := j.picturesWanted()
	if remaining, err := j.physical.CountProbeWork(ctx, hashPictures, previews, started.Unix()); err == nil {
		request.Progress.Set(0, remaining)
	} else {
		j.logger.WarnContext(ctx, "count the probe work failed", slog.Any("error", err))
	}
	// Unmeasured files first; then those measured before the probe read lyrics languages.
	for index, list := range []func(context.Context, int64, int64, int64) ([]library.UnmeasuredFile, error){
		j.physical.ListUnmeasured, j.physical.ListStaleProbes, j.physical.ListStaleVideoProbes,
	} {
		afterID := j.resumeAt[index].Swap(0)
		for {
			if err := ctx.Err(); err != nil {
				return jobs.Retryablef("probe.context", string(JobType), err)
			}

			batch, err := list(ctx, afterID, batchSize, started.Unix())
			if err != nil {
				return fmt.Errorf("probe: %w", err)
			}
			if len(batch) == 0 {
				break
			}

			afterID = batch[len(batch)-1].MediaObjectID
			total += len(batch)
			request.Progress.Add(int64(len(batch)))
			failures := j.probeBatch(ctx, batch)
			// What a shutdown cut short, or a disk out of reach, says nothing about the files.
			if err := ctx.Err(); err != nil {
				return jobs.Retryablef("probe.context", string(JobType), err)
			}
			for _, failure := range failures {
				file, err := failure.file, failure.err
				// No node to read with says nothing about the file either.
				if errors.Is(err, nodes.ErrNoRunner) {
					return jobs.Retryablef("probe.no_node", string(JobType), err)
				}
				failed++
				if !j.withinReach(file) {
					j.logger.WarnContext(ctx, "probe failed, the file is out of reach", slog.Int64("media_object_id", file.MediaObjectID), slog.Any("error", err))
					continue
				}
				// One file failing is not a reason to stop the sweep; it is remembered and asked again after a wait.
				j.logger.WarnContext(ctx, "probe failed", slog.Int64("media_object_id", file.MediaObjectID), slog.Any("error", err))
				if rememberErr := j.physical.RecordProbeFailure(ctx, file.MediaObjectID, file.SizeBytes, err.Error(), failure.raw, j.clock.Now()); rememberErr != nil {
					j.logger.WarnContext(ctx, "remember probe failure failed", slog.Any("error", rememberErr))
				}
			}
			if len(batch) < batchSize {
				break
			}
			if j.shouldYield(ctx, started) {
				j.resumeAt[index].Store(afterID)
				j.logger.Info("probe sweep yielding", slog.Int("processed", total), slog.Int("failed", failed))
				return fmt.Errorf("probe: %d files in %s: %w", total, yieldAfter, jobs.ErrYield)
			}
		}
	}
	if total > 0 && j.probed != nil {
		j.probed(ctx)
	}
	if err := j.backfill(ctx, started, oshashPass, "oshash", nodes.GroupProbe, false, j.parallelFiles(), j.physical.ListVideoWithoutOshash, j.hashFile, request.Progress); err != nil {
		return err
	}
	if err := j.stashPhashPass(ctx, started, request.Progress); err != nil {
		return err
	}
	if err := j.picturesPass(ctx, started, request.Progress); err != nil {
		return err
	}
	if fingerprinter, canFingerprint := j.tool.(AudioFingerprinter); canFingerprint {
		err := j.backfill(ctx, started, audioFingerprintPass, "audio fingerprint", nodes.GroupFingerprint, false, 1, j.physical.ListAudioWithoutFingerprint,
			func(ctx context.Context, file library.UnmeasuredFile) error {
				return j.fingerprintAudio(ctx, fingerprinter, file)
			},
			request.Progress)
		if err != nil {
			return err
		}
	}
	if j.audio != nil {
		list := func(ctx context.Context, afterID, pageSize int64) ([]library.UnmeasuredFile, error) {
			return j.whileDiskQuiet(nodes.GroupProbe, pageSize, afterID, func(after, size int64) ([]library.UnmeasuredFile, error) {
				return j.audio.ListUnmeasured(ctx, after, size)
			})
		}
		if err := j.backfill(ctx, started, audioFactsPass, "audio measurement", nodes.GroupProbe, true, 1, list, j.audio.MeasureFile, request.Progress); err != nil {
			return err
		}
	}
	j.logger.Info("probe sweep finished", slog.Int("processed", total), slog.Int("failed", failed))

	// Best-effort: a coverage recompute failing is not a reason to fail a
	// sweep that otherwise measured real files -- the next run's own
	// reconcile tries again, the same drift-and-repair shape it is built on.
	if corrections, err := j.coverage.Reconcile(ctx); err != nil {
		j.logger.WarnContext(ctx, "probe coverage reconcile failed", slog.Any("error", err))
	} else if len(corrections) > 0 {
		j.logger.Info("probe coverage reconciled", slog.Int("corrections", len(corrections)))
	}
	return nil
}

// picturesWanted says whether videos are hashed and pictured now, by the settings or by what a person asked for (forced).
func (j *Job) picturesWanted() (hash, previews bool, forced PicturesMode) {
	forced, _ = j.forced.Load().(PicturesMode)
	previews = j.previewsDir != "" && (forced == PicturesWithPreviews || (j.previews != nil && j.previews()))
	_, canHash := j.tool.(StashPhasher)
	return canHash && (j.hashing == nil || j.hashing() || previews || forced != ""), previews, forced
}

// picturesPass hashes and pictures the videos that lack it, and goes round again when a person asked for more meanwhile.
func (j *Job) picturesPass(ctx context.Context, started time.Time, progress *jobs.Progress) error {
	for {
		wanted, previews, forced := j.picturesWanted()
		hasher, canHash := j.tool.(StashPhasher)
		if !wanted || !canHash {
			return nil
		}
		list := func(ctx context.Context, afterID, pageSize int64) ([]library.UnmeasuredFile, error) {
			return j.whileDiskQuiet(nodes.GroupPictures, pageSize, afterID, func(after, size int64) ([]library.UnmeasuredFile, error) {
				return j.physical.ListVideoWithoutHashOrPreview(ctx, after, size, previews)
			})
		}
		err := j.backfill(ctx, started, phashPass, "phash", nodes.GroupPictures, true, j.parallelFiles(), list,
			func(ctx context.Context, file library.UnmeasuredFile) error {
				return j.perceptualHash(ctx, hasher, file, previews)
			}, progress)
		if err != nil {
			return err
		}
		if asked, _ := j.forced.Load().(PicturesMode); asked == "" || j.forced.CompareAndSwap(forced, PicturesMode("")) {
			return nil
		}
	}
}

// withinReach says whether a file can be looked at: its root is online and the file is there.
func (j *Job) withinReach(file library.UnmeasuredFile) bool {
	root, found := j.roots.RootFolder(file.RootFolderID)
	if !found || !root.Online {
		return false
	}
	if j.fs == nil {
		return true
	}
	_, err := j.fs.Stat(path.Join(root.Path, file.RelPath))
	return err == nil
}

// oshashPass and phashPass index resumeAt for the video hash backfills, after the three probe lists.
const (
	oshashPass = 3
	phashPass  = 4
	// audioFingerprintPass is the music duplicates' raw fingerprint, one file at a time: fpcalc reads two minutes of each.
	audioFingerprintPass = 5
	// stashPhashPass is the Stash phash of unplaced files, one at a time: each is 25 seeks into the file.
	stashPhashPass = 6
	// audioFactsPass decodes each audio file whole, one at a time, after everything else.
	audioFactsPass = 7
)

// AudioChecker lists the audio files to measure and measures one.
type AudioChecker interface {
	ListUnmeasured(ctx context.Context, afterID, limit int64) ([]library.UnmeasuredFile, error)
	MeasureFile(ctx context.Context, file library.UnmeasuredFile) error
}

// AudioFingerprinter is the tool's raw Chromaprint; a Tool without it leaves audio unfingerprinted.
type AudioFingerprinter interface {
	AudioFingerprint(ctx context.Context, path string) (mediatool.AudioFingerprint, error)
}

// TailDecoder is the tool's check that the end of a file decodes; a Tool without it leaves files unverified.
type TailDecoder interface {
	DecodeTail(ctx context.Context, path string, duration time.Duration) error
}

// PreviewMaker is the tool's preview pictures of a video.
type PreviewMaker interface {
	HashAndPreview(ctx context.Context, path string, previews bool) (mediatool.VideoHash, mediatool.Preview, error)
}

// backfill hashes the video files a pass still lists (the hash was not written at scan time); a file that cannot
// be read stays unhashed and is asked again next run. Up to workers files are read at once; the files are started in
// order, so a yield waits for the running ones and the cursor then stands at the last started file.
func (j *Job) backfill(
	ctx context.Context, started time.Time, pass int, name string, group nodes.Group, quietOnly bool, workers int,
	list func(context.Context, int64, int64) ([]library.UnmeasuredFile, error),
	hash func(context.Context, library.UnmeasuredFile) error, progress *jobs.Progress,
) error {
	if j.fs == nil {
		return nil
	}
	afterID := j.resumeAt[pass].Swap(0)
	var hashed atomic.Int64
	limits := newAdaptiveLimits(max(1, workers), j.rootPressure)
	spread := nodes.NewSpread()
	for {
		if err := ctx.Err(); err != nil {
			return jobs.Retryablef("probe.context", string(JobType), err)
		}
		batch, err := list(ctx, afterID, batchSize)
		if err != nil {
			spread.Wait()
			return fmt.Errorf("probe: %w", err)
		}
		known := j.borrow(ctx, pass, batch)
		for _, file := range batch {
			if known[file.MediaObjectID] {
				progress.Add(1)
				continue
			}
			// A shutdown must release the job, not finish it with the files it cut short still unhashed.
			limit := limits.of(file.RootFolderID, j.rootPath(file.RootFolderID))
			here := func() bool { return !quietOnly || j.mayReadHere(file) }
			share := nodes.Share{
				Slots: j.slots, Group: group, Away: iogate.Ungated,
				Try: func(context.Context) (func(), bool) {
					if !here() || !limit.tryAcquire() {
						return nil, false
					}
					return limit.release, true
				},
				Wait: func(ctx context.Context) (func(), bool) {
					// Without other nodes the listing has already left out what a busy disk must not be read for.
					if (j.elsewhere(group, file.RootFolderID) > 0 && !here()) || !limit.acquire(ctx) {
						return nil, false
					}
					return limit.release, true
				},
			}
			err := spread.Go(ctx, file.RootFolderID, share,
				func(ctx context.Context) error { return hash(ctx, file) },
				func(err error) {
					if err != nil {
						j.logger.WarnContext(ctx, name+" failed", slog.Int64("media_object_id", file.MediaObjectID), slog.Any("error", err))
					} else {
						hashed.Add(1)
					}
				})
			if err != nil {
				spread.Wait()
				return jobs.Retryablef("probe.context", string(JobType), err)
			}
			progress.Add(1)
			if j.shouldYield(ctx, started) {
				spread.Wait()
				j.resumeAt[pass].Store(file.MediaObjectID)
				return fmt.Errorf("probe: %d %s hashes in %s: %w", hashed.Load(), name, yieldAfter, jobs.ErrYield)
			}
		}
		spread.Wait()
		if len(batch) < batchSize {
			return nil
		}
		afterID = batch[len(batch)-1].MediaObjectID
	}
}

// perceptualHash takes a video's Stash phash when it has none at its size, and makes its previews when they are wanted.
func (j *Job) perceptualHash(ctx context.Context, hasher StashPhasher, file library.UnmeasuredFile, previews bool) error {
	if file.NeedsPhash {
		took, err := j.stashPhash(ctx, hasher, file)
		if err != nil || !took {
			return err
		}
	}
	maker, canPreview := j.tool.(PreviewMaker)
	if !previews || !canPreview {
		return nil
	}
	root, found := j.roots.RootFolder(file.RootFolderID)
	if !found {
		return fmt.Errorf("root folder %d is not configured", file.RootFolderID)
	}
	absolute := path.Join(root.Path, file.RelPath)
	var preview mediatool.Preview
	err := iogate.OnDisk(ctx, "", []string{absolute}, func() (readErr error) {
		_, preview, readErr = maker.HashAndPreview(ctx, absolute, true)
		return readErr
	})
	if err != nil {
		return err
	}
	return j.keepPreview(ctx, file.MediaObjectID, preview)
}

// keepPreview writes the pictures into the previews folder, then records which exist.
func (j *Job) keepPreview(ctx context.Context, mediaObjectID int64, preview mediatool.Preview) error {
	if err := j.fs.MkdirAll(previewstore.Folder(j.previewsDir, mediaObjectID), 0o755); err != nil {
		return err
	}
	for kind, data := range map[string][]byte{previewstore.Frame: preview.Frame, previewstore.Sheet: preview.Sheet} {
		if len(data) == 0 {
			continue
		}
		if err := j.writePreview(previewstore.Path(j.previewsDir, mediaObjectID, kind, artwork.Ext()), data); err != nil {
			return err
		}
		// A picture of the same kind in another format is the older one: the conversion has not reached it yet.
		for _, format := range artwork.Formats {
			if format.Ext() != artwork.Ext() {
				_ = j.fs.Remove(previewstore.Path(j.previewsDir, mediaObjectID, kind, format.Ext()))
			}
		}
	}
	return j.physical.SetVideoPreview(ctx, mediaObjectID, len(preview.Frame) > 0, len(preview.Sheet) > 0, j.clock.Now().Unix())
}

// writePreview lands a picture whole or not at all, so a reader never sees half of one.
func (j *Job) writePreview(target string, data []byte) error {
	partial := target + ".partial"
	out, err := j.fs.Create(partial)
	if err != nil {
		return err
	}
	if _, err := out.Write(data); err != nil {
		_ = out.Close()
		_ = j.fs.Remove(partial)
		return err
	}
	if err := out.Close(); err != nil {
		_ = j.fs.Remove(partial)
		return err
	}
	return j.fs.Rename(partial, target)
}

// fingerprintAudio takes one audio file's raw fingerprint; a file fpcalc cannot read is recorded as having none, so the
// sweep does not read it again until its bytes change.
func (j *Job) fingerprintAudio(ctx context.Context, fingerprinter AudioFingerprinter, file library.UnmeasuredFile) error {
	root, found := j.roots.RootFolder(file.RootFolderID)
	if !found {
		return fmt.Errorf("root folder %d is not configured", file.RootFolderID)
	}
	if !j.withinReach(file) {
		return nil
	}
	absolute := path.Join(root.Path, file.RelPath)
	var values []uint32
	var readErr error
	err := iogate.OnDisk(ctx, "", []string{absolute}, func() error {
		var fingerprint mediatool.AudioFingerprint
		fingerprint, readErr = fingerprinter.AudioFingerprint(ctx, absolute)
		values = fingerprint.Values
		return ctx.Err()
	})
	if err != nil {
		return err
	}
	// Recording "none" for a file nobody read would stop it ever being fingerprinted.
	if errors.Is(readErr, nodes.ErrNoRunner) {
		return readErr
	}
	if readErr != nil {
		j.logger.WarnContext(ctx, "audio fingerprint unreadable", slog.Int64("media_object_id", file.MediaObjectID), slog.Any("error", readErr))
	}
	return j.physical.SetAudioFingerprint(ctx, file.MediaObjectID, values)
}

func (j *Job) hashFile(ctx context.Context, file library.UnmeasuredFile) error {
	root, found := j.roots.RootFolder(file.RootFolderID)
	if !found {
		return fmt.Errorf("root folder %d is not configured", file.RootFolderID)
	}
	absolute := path.Join(root.Path, file.RelPath)
	var oshash string
	err := iogate.OnDisk(ctx, "", []string{absolute}, func() error {
		info, statErr := j.fs.Stat(absolute)
		if statErr != nil {
			return statErr
		}
		var hashErr error
		if j.oshash != nil {
			oshash, hashErr = j.oshash(ctx, absolute)
		} else {
			oshash, hashErr = library.OSHash(j.fs, absolute, info.Size)
		}
		return hashErr
	})
	if err != nil || oshash == "" {
		return err
	}
	return j.physical.SetOshash(ctx, file.MediaObjectID, oshash)
}

// probeBatch reads a whole batch at once (the tool runs its files side by side up to its own limit) and records what
// each answered; it returns the files that failed, each with why.
func (j *Job) probeBatch(ctx context.Context, files []library.UnmeasuredFile) []failedFile {
	paths := make([]string, 0, len(files))
	asked := make([]library.UnmeasuredFile, 0, len(files))
	var failures []failedFile
	for _, file := range files {
		// ffprobe cannot read an ebook, and asking again every run only fills the log.
		if filekind.Of(file.RelPath) == filekind.Book {
			continue
		}
		root, found := j.roots.RootFolder(file.RootFolderID)
		if !found {
			failures = append(failures, failedFile{file: file, err: fmt.Errorf("root folder %d is not configured", file.RootFolderID)})
			continue
		}
		paths = append(paths, path.Join(root.Path, file.RelPath))
		asked = append(asked, file)
	}
	read := j.readBatch(ctx, asked, paths)
	folders := folderListings{fsys: j.fs}
	for index, file := range asked {
		one := read[index]
		switch {
		case one.err != nil:
			failures = append(failures, failedFile{file: file, err: one.err})
		case one.probe.Err != nil:
			failures = append(failures, failedFile{file, one.probe.Err, one.probe.Raw})
		default:
			if recordErr := j.record(ctx, file, paths[index], one.probe, &folders, one.end); recordErr != nil {
				failures = append(failures, failedFile{file: file, err: recordErr})
			}
		}
	}
	return failures
}

// readFile is what reading one file of a batch gave.
type readFile struct {
	probe mediatool.Probe
	// err is why the file's part of the batch could not be read at all.
	err error
	// end is the check of the file's end where the reader made it already.
	end *endCheck
}

// awayChunk is how many files another node is given at a time.
const awayChunk = 8

// readBatch reads the files of a batch. Alone, this machine reads them in one call; with other nodes each takes parts of
// the batch beside it, and the ends are checked along the way so that only the recording is left to do in turn.
func (j *Job) readBatch(ctx context.Context, files []library.UnmeasuredFile, paths []string) []readFile {
	out := make([]readFile, len(files))
	chunk := func(ctx context.Context, indexes []int, checkEnds bool) error {
		asked := make([]string, len(indexes))
		for position, index := range indexes {
			asked[position] = paths[index]
		}
		var probes []mediatool.Probe
		err := iogate.OnDisk(ctx, "", asked, func() (readErr error) {
			probes, readErr = j.tool.ReadTags(ctx, asked)
			return readErr
		})
		for position, index := range indexes {
			switch {
			case err != nil:
				out[index] = readFile{err: fmt.Errorf("ffprobe: %w", err)}
			case position >= len(probes):
				out[index] = readFile{err: fmt.Errorf("ffprobe returned %d results for %d files", len(probes), len(asked))}
			default:
				out[index] = readFile{probe: probes[position]}
				if checkEnds && probes[position].Err == nil {
					out[index].end = j.checkEnd(ctx, paths[index], probes[position].Measured.Duration)
				}
			}
		}
		return err
	}

	byRoot := map[int64][]int{}
	var roots []int64
	shared := false
	for index, file := range files {
		if _, known := byRoot[file.RootFolderID]; !known {
			roots = append(roots, file.RootFolderID)
			shared = shared || j.elsewhere(nodes.GroupProbe, file.RootFolderID) > 0
		}
		byRoot[file.RootFolderID] = append(byRoot[file.RootFolderID], index)
	}
	if !shared {
		all := make([]int, len(files))
		for index := range all {
			all[index] = index
		}
		_ = chunk(ctx, all, false)
		return out
	}

	// This machine reads one part at a time, as it reads one batch at a time.
	turn := make(chan struct{}, 1)
	release := func() { <-turn }
	share := nodes.Share{
		Slots: j.slots, Group: nodes.GroupProbe, Away: iogate.Ungated,
		Try: func(context.Context) (func(), bool) {
			select {
			case turn <- struct{}{}:
				return release, true
			default:
				return nil, false
			}
		},
		Wait: func(ctx context.Context) (func(), bool) {
			select {
			case turn <- struct{}{}:
				return release, true
			case <-ctx.Done():
				return nil, false
			}
		},
	}
	spread := nodes.NewSpread()
	for _, root := range roots {
		indexes := byRoot[root]
		for start := 0; start < len(indexes); start += awayChunk {
			part := indexes[start:min(start+awayChunk, len(indexes))]
			err := spread.Go(ctx, root, share, func(ctx context.Context) error { return chunk(ctx, part, true) }, func(error) {})
			if err != nil {
				for _, index := range indexes[start:] {
					out[index] = readFile{err: err}
				}
				break
			}
		}
	}
	spread.Wait()
	return out
}

type failedFile struct {
	file library.UnmeasuredFile
	err  error
	// raw is what ffprobe printed, kept with the failure.
	raw string
}

func (j *Job) record(ctx context.Context, file library.UnmeasuredFile, absolute string, probe mediatool.Probe, folders *folderListings, end *endCheck) error {
	measured := probe.Measured
	measured.CRF = j.encoderCRF(absolute, measured)
	sidecars := sidecarSubtitleTracks(folders, absolute)
	claim := attributeClaimFromMeasured(measured, languagesOf(sidecars))

	// ADR-39: a claim that fails its probe is a signal; claimedFound is false for every file today (nothing writes the claimed side yet), but the comparison runs for real once something does.
	mismatchJSON := ""
	if claimed, claimedFound, err := j.physical.ClaimedAttributesFor(ctx, file.MediaObjectID); err != nil {
		j.logger.WarnContext(ctx, "read claimed attributes failed",
			slog.Int64("media_object_id", file.MediaObjectID), slog.Any("error", err))
	} else if claimedFound {
		mismatchJSON = library.MismatchJSON(library.CompareAttributes(claimed, claim))
	}

	defer func() {
		if end == nil {
			end = j.checkEnd(ctx, absolute, measured.Duration)
		}
		j.recordEnd(ctx, file, end)
	}()
	if err := j.recordSubtitles(ctx, file.MediaObjectID, measured, sidecars); err != nil {
		j.logger.WarnContext(ctx, "subtitle tracks not kept", slog.Int64("media_object_id", file.MediaObjectID), slog.Any("error", err))
	}
	return j.physical.RecordMeasured(ctx, file.MediaObjectID, claim, library.MeasuredScalars{
		DurationMs:     measured.Duration.Milliseconds(),
		Width:          measured.Width,
		Height:         measured.Height,
		VideoBitrate:   measured.VideoBitrate,
		AudioBitrate:   measured.AudioBitrate,
		OverallBitrate: measured.OverallBitrate,
		ProbeVersion:   library.ProbeVersionCurrent,
	}, mismatchJSON, j.clock.Now().Unix())
}

// encoderCRF reads the CRF an x264 or x265 encode states in its settings from the start of the file; 0 for any other
// picture, or when the file cannot be read (the probe already succeeded, so this one fact is simply absent).
func (j *Job) encoderCRF(absolute string, measured mediatool.Measured) float64 {
	if measured.Height == 0 || (measured.VideoCodec != "h264" && measured.VideoCodec != "hevc") {
		return 0
	}
	file, err := j.fs.Open(absolute)
	if err != nil {
		return 0
	}
	defer func() { _ = file.Close() }()
	header := make([]byte, mediatool.EncoderHeaderBytes)
	read, _ := io.ReadFull(file, header)
	return mediatool.EncoderCRF(header[:read])
}

// Enqueue submits one probe sweep, deduplicated by ActionKey.
func Enqueue(ctx context.Context, queue *jobs.Queue) (jobs.EnqueueResult, error) {
	return queue.Enqueue(ctx, jobs.Request{
		Type: JobType, ActionKey: ActionKey, Priority: jobs.PriorityLow, Repeat: true,
		Payload: []byte("{}"),
	})
}

// PicturesJobType is the old on-demand sweep behind Settings, General's "generate" buttons. Those buttons now ask the
// probe sweep to make the pictures (RequestPictures), so reading file details and making pictures are one task and never
// run side by side; the type stays registered for jobs queued before.
const PicturesJobType = jobs.Type("library.video_pictures")

// PicturesDefinition declares the old sweep: the same pool as the probe.
var PicturesDefinition = jobs.Definition{
	Type: PicturesJobType, Pool: jobs.PoolFiles, Mutating: true, MaxAttempts: 3, Task: "probe",
}

// PicturesMode is what an on-demand request makes; both hash, whatever the settings say.
type PicturesMode string

// The two on-demand requests.
const (
	PicturesWithPreviews PicturesMode = "previews"
	PicturesHashesOnly   PicturesMode = "hashes"
)

// PicturesJob hands a job queued under the old type over to the one sweep, which runs it instead; running it here too
// would be a second copy of the sweep beside the first.
type PicturesJob struct {
	job   *Job
	queue *jobs.Queue
}

// NewPicturesJob wraps a probe job and the queue its sweep is submitted to.
func NewPicturesJob(job *Job, queue *jobs.Queue) *PicturesJob {
	return &PicturesJob{job: job, queue: queue}
}

// Run implements jobs.Handler.
func (p *PicturesJob) Run(ctx context.Context, request jobs.Job) error {
	var payload struct {
		Mode PicturesMode `json:"mode"`
	}
	if err := json.Unmarshal(request.Payload, &payload); err != nil {
		return fmt.Errorf("probe: pictures payload: %w", err)
	}
	_, err := p.job.RequestPictures(ctx, p.queue, payload.Mode)
	return err
}

// RequestPictures makes the next (or the running) sweep hash and, for previews, picture every video still lacking them,
// whatever the settings say, and queues the sweep; one already queued or running takes the request up itself.
func (j *Job) RequestPictures(ctx context.Context, queue *jobs.Queue, mode PicturesMode) (jobs.EnqueueResult, error) {
	if err := j.Force(mode); err != nil {
		return jobs.EnqueueResult{}, err
	}
	return Enqueue(ctx, queue)
}

// Force makes the next sweep make the pictures of mode, whatever the settings say.
func (j *Job) Force(mode PicturesMode) error {
	if mode == PicturesWithPreviews && j.previewsDir == "" {
		return fmt.Errorf("probe: no previews folder is configured")
	}
	j.forced.Store(mode)
	return nil
}

// endCheck is what decoding the end of a file said; a nil failure is a sound one.
type endCheck struct {
	failure error
	// undecided is a check that did not happen, which leaves the file as it was.
	undecided bool
}

// checkEnd decodes the end of a file, where files are verified: a cut-short download does not.
func (j *Job) checkEnd(ctx context.Context, absolute string, duration time.Duration) *endCheck {
	undecided := &endCheck{undecided: true}
	if j.verifying == nil || !j.verifying() {
		return undecided
	}
	decoder, ok := j.tool.(TailDecoder)
	if !ok {
		return undecided
	}
	var failure error
	if err := iogate.OnDisk(ctx, "", []string{absolute}, func() error {
		failure = decoder.DecodeTail(ctx, absolute, duration)
		return ctx.Err()
	}); err != nil || errors.Is(failure, mediatool.ErrTailUndecided) {
		return undecided
	}
	return &endCheck{failure: failure}
}

// recordEnd marks a file defective when its end did not decode, and clears an earlier mark when it did; best effort.
func (j *Job) recordEnd(ctx context.Context, file library.UnmeasuredFile, end *endCheck) {
	if end.undecided {
		return
	}
	if end.failure == nil {
		if err := j.physical.ClearDefect(ctx, file.MediaObjectID); err != nil {
			j.logger.WarnContext(ctx, "clear defect failed", slog.Int64("media_object_id", file.MediaObjectID), slog.Any("error", err))
		}
		return
	}
	if err := j.physical.RecordDefect(ctx, file.MediaObjectID, file.SizeBytes, library.DefectDecodeError, end.failure.Error(), j.clock.Now()); err != nil {
		j.logger.WarnContext(ctx, "record defect failed", slog.Int64("media_object_id", file.MediaObjectID), slog.Any("error", err))
	}
}
