package transcoder

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	places "github.com/makearr/Solarr/internal/moving/placement"
	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/iogate"
	"github.com/makearr/Solarr/internal/platform/transcode"
)

// FileJobType converts one file.
const FileJobType = jobs.Type("transcode.file")

// FileDefinition declares the conversion of one file; the pipeline owns its retries, so the queue never repeats it.
var FileDefinition = jobs.Definition{Name: "Converting a file", Type: FileJobType, Pool: jobs.PoolTranscode, Mutating: true, MaxAttempts: 1}

// FilePayload names the file.
type FilePayload struct {
	MediaObjectID int64 `json:"media_object_id"`
}

// EnqueueFile submits the conversion of one file.
func EnqueueFile(ctx context.Context, queue Queue, mediaObjectID, categoryID int64, priority jobs.Priority) (jobs.EnqueueResult, error) {
	payload, err := json.Marshal(FilePayload{MediaObjectID: mediaObjectID})
	if err != nil {
		return jobs.EnqueueResult{}, describe("file payload", err)
	}
	return queue.Enqueue(ctx, jobs.Request{
		Type: FileJobType, ActionKey: "transcode:" + strconv.FormatInt(mediaObjectID, 10), Priority: priority, Payload: payload, CategoryID: categoryID,
	})
}

// FileHandler adapts the conversion of one file to the job queue.
type FileHandler struct{ Service *Service }

// Run converts the file the payload names, then asks for the next ones.
func (h FileHandler) Run(ctx context.Context, job jobs.Job) error {
	var payload FilePayload
	if err := json.Unmarshal(job.Payload, &payload); err != nil {
		return describe("file payload", err)
	}
	err := h.Service.RunFile(ctx, payload.MediaObjectID, job.Progress)
	if h.Service.Queue != nil && ctx.Err() == nil {
		_, _ = EnqueueDispatch(context.WithoutCancel(ctx), h.Service.Queue)
	}
	return err
}

// Tunables of the pipeline.
const (
	// earlyFailure is how far into the file a failure still counts as "this engine cannot do it" rather than an error.
	earlyFailure = 0.05
	laneWait     = 2 * time.Second
	diskFullHold = 10 * time.Minute
	// WorkDirectory is the folder inside a root's recycle bin that holds results until they replace their originals.
	WorkDirectory = ".transcode"
)

// fileRun is everything one conversion reads, loaded once.
type fileRun struct {
	// pass is the pass the running encode belongs to.
	pass     int
	item     library.TranscodeItem
	target   settings.QualityTarget
	stored   settings.StoredTranscodeSetup
	override Override
	root     settings.RootFolder
	// dest is the writable root the converted file lands on when the original sits on a read-only one; nil replaces in place.
	dest    *settings.RootFolder
	relPath string
	abs     string
	source  transcode.File
	info    fsx.FileInfo
	plan    Plan
	// loudness is the measuring pass of each audio stream, once per run.
	loudness map[int]transcode.Loudness
	wanted   Languages
	progress *jobs.Progress
}

func (r *fileRun) setup() settings.TranscodeSetup { return r.stored.Setup }

// workRoot is the root the conversion's work files and result are written to: the destination, else the file's own.
func (r *fileRun) workRoot() settings.RootFolder {
	if r.dest != nil {
		return *r.dest
	}
	return r.root
}

// writableDestination is the root of the library the converted copy of a read-only file is written to, by the one
// resolver every placement uses.
func (s *Service) writableDestination(run *fileRun) (settings.RootFolder, bool) {
	var candidates []places.RootCandidate
	for _, root := range s.Settings.RootFolders(run.item.CategoryID) {
		candidates = append(candidates, places.CandidateOf(root, true))
	}
	chosen, found := places.WritableDestination(candidates, run.info.Size, run.root.ID)
	if !found {
		return settings.RootFolder{}, false
	}
	return s.Settings.RootFolder(chosen.RootFolderID)
}

// RunFile converts one file the dispatcher marked running. It returns nil after recording its own outcome; only a
// cancelled context returns an error, which the queue does not count.
func (s *Service) RunFile(ctx context.Context, id int64, progress *jobs.Progress) error {
	s.setActive(id, true)
	defer s.setActive(id, false)
	err := s.runFile(ctx, id, progress)
	if err != nil && ctx.Err() == nil {
		// Reading or settling the item failed with the file still marked running; the job is not retried, so put it back
		// for the next dispatch rather than leave it running until a restart.
		if releaseErr := s.release(ctx, id); releaseErr != nil && !errors.Is(releaseErr, library.ErrTranscodeState) {
			s.Logger.Warn("transcode: could not put an unsettled file back", "id", id, "error", releaseErr)
		}
	}
	return err
}

func (s *Service) runFile(ctx context.Context, id int64, progress *jobs.Progress) error {
	item, found, err := s.Items.Get(ctx, id)
	if err != nil || !found || item.State != library.TranscodeRunning {
		return err
	}
	if item.ReplaceStage != "" {
		// A job that outlived a restart finds its replace half done: it is settled, never run again.
		s.journalMu.Lock()
		defer s.journalMu.Unlock()
		s.trySettle(ctx, item)
		return nil
	}
	run, proceed, err := s.prepare(ctx, item, progress)
	if err == nil && proceed {
		err = s.convert(ctx, run)
	}
	switch {
	case err == nil:
		return nil
	case errors.Is(err, nodes.ErrNoRunner) && ctx.Err() == nil:
		// Nobody to convert it says nothing about the file: it waits, as for a root without room.
		s.blockRoot(run.workRoot().ID, s.Clock.Now().Add(diskFullHold))
		return s.release(ctx, id)
	case errors.Is(err, nodes.ErrLost) && !item.Interrupted && ctx.Err() == nil:
		// A node that went away says nothing about the file; cut off twice in a row it counts, as the file may be the cause.
		return s.interrupted(ctx, item)
	case ctx.Err() != nil:
		if interruptErr := s.interrupted(ctx, item); interruptErr != nil {
			s.Logger.Warn("transcode: record an interrupted conversion", "id", id, "error", interruptErr)
		}
		return ctx.Err()
	}
	s.Logger.Warn("transcode: conversion failed", "id", id, "error", err)
	return s.errored(ctx, item, err)
}

// prepare loads what the conversion needs and settles the item itself when there is nothing to run; proceed is false then.
func (s *Service) prepare(ctx context.Context, item library.TranscodeItem, progress *jobs.Progress) (*fileRun, bool, error) {
	id := item.MediaObjectID
	var override Override
	if item.OverrideJSON != "" {
		if err := json.Unmarshal([]byte(item.OverrideJSON), &override); err != nil {
			return nil, false, describe("read the retry settings", err)
		}
	}
	libraries, err := s.Settings.Libraries(ctx)
	if err != nil {
		return nil, false, err
	}
	var one *settings.TranscodeLibrary
	for _, candidate := range libraries {
		if candidate.CategoryID == item.CategoryID && (candidate.Enabled || override.Force) && candidate.Supported() {
			one = &candidate
		}
	}
	if (!s.Settings.Global().Enabled && !override.Force) || s.SafeMode || one == nil || s.Held() != "" {
		return nil, false, s.release(ctx, id)
	}
	stored, err := s.Settings.Setup(ctx, one.Target.ID)
	if err != nil {
		return nil, false, err
	}
	run := &fileRun{item: item, target: *one.Target, stored: stored, override: override, progress: progress, wanted: LibraryLanguages(*one, s.Settings.Languages(item.CategoryID))}
	paths, err := s.Items.Paths(ctx, id)
	if err != nil {
		return nil, false, err
	}
	chosen, choice := s.convertiblePath(paths)
	switch choice {
	case copyMissing:
		return nil, false, s.blocked(ctx, id, FailureSourceMissing)
	case copyLinked:
		return nil, false, s.blocked(ctx, id, FailureLinkedCopies)
	case copyReadOnly:
		return nil, false, s.release(ctx, id)
	}
	root, known := s.Settings.RootFolder(chosen.RootFolderID)
	if !known || !root.Online {
		s.blockRoot(chosen.RootFolderID, s.Clock.Now().Add(diskFullHold))
		return nil, false, s.release(ctx, id)
	}
	run.root, run.relPath = root, chosen.RelPath
	progress.SetSubject(path.Base(run.relPath))
	run.abs = path.Join(root.Path, run.relPath)
	if run.info, err = s.FS.Stat(run.abs); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, false, s.blocked(ctx, id, FailureSourceMissing)
		}
		return nil, false, err
	}
	if !root.Writable || root.ReadOnly {
		// A file on a read-only root is converted onto a writable root of its library and left where it is.
		dest, found := s.writableDestination(run)
		if !found {
			s.blockRoot(root.ID, s.Clock.Now().Add(diskFullHold))
			return nil, false, s.release(ctx, id)
		}
		run.dest = &dest
	}
	if run.plan, err = s.planOf(ctx, run); err != nil {
		return nil, false, err
	}
	if run.plan.Verdict != Needed {
		return nil, false, s.settleVerdict(ctx, run)
	}
	if encoded, err := json.Marshal(run.plan); err == nil {
		reasons, _ := json.Marshal(run.plan.Reasons)
		warnings, _ := json.Marshal(run.plan.Warnings)
		if err := s.Items.SetJudgement(ctx, id, string(reasons), string(encoded), string(warnings)); err != nil {
			return nil, false, err
		}
	}
	// The output and its work files go to the work root, which is not the source's when that one is read-only; a
	// capacity that cannot be read stops the start rather than authorising an unchecked encode.
	work := run.workRoot()
	_, free, usageErr := s.FS.DiskUsage(work.Path)
	if usageErr != nil {
		s.Logger.Warn("transcode: could not read the free space of the work root", "root", work.Path, "error", usageErr)
	}
	if usageErr != nil || free-run.info.Size < work.ReserveBytes() {
		s.blockRoot(work.ID, s.Clock.Now().Add(diskFullHold))
		return nil, false, s.release(ctx, id)
	}
	return run, true, nil
}

// planOf reads the file and judges it against the target and the setup.
func (s *Service) planOf(ctx context.Context, run *fileRun) (Plan, error) {
	switch run.item.Kind {
	case KindComic:
		return s.comicPlan(ctx, run)
	case KindEbook:
		return s.ebookPlan(run), nil
	}
	var err error
	if run.source, err = s.probe(ctx, run.abs); err != nil {
		return Plan{}, err
	}
	s.resolveInterlace(ctx, run)
	s.resolveBlackBars(ctx, run)
	if run.override.Force {
		return AnalyzeForced(run.source, run.target, run.setup(), run.wanted), nil
	}
	return Analyze(run.source, run.target, run.setup(), run.wanted), nil
}

// InterlaceDetector says whether a video's frames are interlaced, by looking at a sample of them (ffmpeg's idet).
type InterlaceDetector interface {
	DetectInterlaced(ctx context.Context, path string, durationSeconds float64) (bool, error)
}

// resolveInterlace looks at the frames of every video when the setup deinterlaces only what is interlaced: the file's own
// field-order flag is wrong too often to trust, so it is the fallback for a check that fails. The answer is kept on the media object for the file's size.
func (s *Service) resolveInterlace(ctx context.Context, run *fileRun) {
	detector, able := s.Prober.(InterlaceDetector)
	if !able || run.setup().Video.Deinterlace != settings.DeinterlaceAuto {
		return
	}
	for index := range run.source.Streams {
		stream := &run.source.Streams[index]
		if stream.Type != transcode.StreamVideo || stream.AttachedPicture {
			continue
		}
		known, found, err := s.Items.Interlace(ctx, run.item.MediaObjectID, run.info.Size)
		if err != nil {
			continue
		}
		if !found {
			if known, err = detector.DetectInterlaced(ctx, run.abs, run.source.Duration.Seconds()); err != nil {
				continue
			}
			if err := s.Items.SetInterlace(ctx, run.item.MediaObjectID, run.info.Size, known); err != nil {
				s.Logger.Warn("transcode: keep the interlace check", "id", run.item.MediaObjectID, "error", err)
			}
		}
		stream.Interlaced = known
	}
}

// BlackBarDetector finds the picture inside burned-in black bars.
type BlackBarDetector interface {
	DetectBlackBars(ctx context.Context, path string, stream transcode.Stream, durationSeconds float64) (*transcode.Crop, error)
}

// resolveBlackBars looks for bars when the setup cuts them off; a search that fails leaves the picture whole.
func (s *Service) resolveBlackBars(ctx context.Context, run *fileRun) {
	detector, able := s.Prober.(BlackBarDetector)
	if !able || !run.setup().Streams.CropBlackBars {
		return
	}
	for index := range run.source.Streams {
		stream := &run.source.Streams[index]
		if stream.Type != transcode.StreamVideo || stream.AttachedPicture {
			continue
		}
		crop, err := detector.DetectBlackBars(ctx, run.abs, *stream, run.source.Duration.Seconds())
		if err != nil {
			s.Logger.Warn("transcode: look for black bars", "id", run.item.MediaObjectID, "error", err)
			continue
		}
		stream.Crop = crop
	}
}

// probe reads the file's streams on its disk's turn, with the conversion marker an MP4 with a cover keeps outside ffprobe's sight.
func (s *Service) probe(ctx context.Context, absolute string) (transcode.File, error) {
	var file transcode.File
	err := iogate.OnDisk(ctx, "", []string{absolute}, func() (probeErr error) {
		file, probeErr = s.Prober.ProbeStreams(ctx, absolute)
		return probeErr
	})
	if err != nil {
		return transcode.File{}, err
	}
	if file.Tags[MarkerTag] == "" && s.Tagger != nil {
		if marker := s.Tagger.Marker(ctx, absolute); marker != "" {
			tags := map[string]string{}
			for key, value := range file.Tags {
				tags[key] = value
			}
			tags[MarkerTag], file.Tags = marker, tags
		}
	}
	return file, nil
}

// settleVerdict records that the file's own streams say nothing needs doing, or that it cannot be converted.
func (s *Service) settleVerdict(ctx context.Context, run *fileRun) error {
	reasons, _ := json.Marshal(run.plan.Reasons)
	warnings, _ := json.Marshal(run.plan.Warnings)
	if err := s.Items.SetJudgement(ctx, run.item.MediaObjectID, string(reasons), "", string(warnings)); err != nil {
		return err
	}
	to := library.TranscodeNotNeeded
	if run.plan.Verdict == Blocked {
		to = library.TranscodeBlocked
	}
	return s.settle(ctx, run.item.MediaObjectID, to, func(item *library.TranscodeItem) { item.Interrupted, item.Lane = false, "" })
}

// passAt rebuilds the settings of the pass an interrupted item had reached.
func (r *fileRun) passAt() PassSettings {
	pass := FirstPass(r.setup(), r.override)
	for pass.Pass < int(r.item.Pass) {
		next, more := NextPass(r.setup(), r.plan, pass, []Reason{{Code: ReasonResultLarger}})
		if !more {
			break
		}
		pass = next
	}
	return pass
}

// convert runs the passes of the ladder until a result is accepted, refused for good, or an error stops it.
func (s *Service) convert(ctx context.Context, run *fileRun) error {
	switch run.item.Kind {
	case KindComic:
		return s.convertComic(ctx, run)
	case KindEbook:
		return s.convertEbook(ctx, run)
	}
	engines, err := s.enginesFor(run)
	// A node may have the encoder this machine lacks; then it chooses.
	if err != nil && (s.Delegate == nil || s.Elsewhere == nil || !s.Elsewhere()) {
		return s.failedWith(ctx, run.item.MediaObjectID, FailureEngineUnavailable, err.Error())
	}
	order := orderOf(run)
	hooks := Hooks{Progress: run.progress, Laddered: func(ctx context.Context, state ItemState) error {
		return s.settle(ctx, order.MediaObjectID, library.TranscodeRunning, func(item *library.TranscodeItem) { applyState(item, state) })
	}}
	var product Product
	if s.Delegate == nil {
		product, err = s.Produce(ctx, order, engines, hooks)
	} else {
		taken, end := s.follow(ctx, run)
		defer end()
		product, err = s.Delegate(ctx, Conversion{Order: order, Engines: engines, Hooks: hooks, Taken: taken, Lanes: func(machine Hardware) []Lane {
			usable, err := enginesOn(machine, run)
			if err != nil {
				return nil
			}
			return lanesOf(run.plan, usable)
		}})
	}
	if errors.Is(err, ErrEngineUnavailable) {
		return s.failedWith(ctx, run.item.MediaObjectID, FailureEngineUnavailable, err.Error())
	}
	if err != nil {
		return err
	}
	// The pass the ladder ended on goes with the result.
	run.item.Pass, run.plan = int64(product.State.Pass), order.Plan
	if product.Accepted {
		if err := s.awaitSize(ctx, product.Output, product.Result.SizeBytes, run.progress); err != nil {
			return err
		}
		return s.finish(ctx, run, product.Result, product.Outcome, product.Engine, product.Pass, product.Seconds, product.Output)
	}
	return s.refused(ctx, run, product.Outcome, product.State)
}

// follow lists a delegated conversion as running from the start: waiting until a node takes it, then with that node's
// name and the progress it reports to the job. A conversion made here is listed by its own ffmpeg instead.
func (s *Service) follow(ctx context.Context, run *fileRun) (taken func(node string, on Hardware), end func()) {
	id, began := run.item.MediaObjectID, s.Clock.Now()
	s.Live.Begin(Running{
		MediaObjectID: id, CategoryID: run.item.CategoryID, Path: run.relPath, Kind: run.item.Kind, Pass: int(run.item.Pass),
		TotalSeconds: run.source.Duration.Seconds(), StartedAt: began, Waiting: true,
	}, began)
	ctx, cancel := context.WithCancel(ctx)
	var watching sync.WaitGroup
	var once sync.Once
	return func(node string, on Hardware) {
			// The engine a node starts with; it reports none itself until the file is made.
			engine := ""
			if engines, err := enginesOn(on, run); node != "" && err == nil && len(engines) > 0 {
				engine = string(engines[0])
			}
			s.Live.Taken(id, node, engine)
			if node == "" {
				return
			}
			once.Do(func() {
				since := s.Clock.Now()
				watching.Go(func() {
					for s.Clock.Sleep(ctx, publishEvery) == nil {
						s.mirror(id, run.progress, since)
					}
				})
			})
		}, func() {
			cancel()
			watching.Wait()
			s.Live.End(id)
		}
}

// mirror copies what a node last reported into the list; the speed is the average since it took the file.
func (s *Service) mirror(id int64, progress *jobs.Progress, since time.Time) {
	done, _ := progress.Counts()
	if done <= 0 {
		return
	}
	now := s.Clock.Now()
	var speed float64
	if elapsed := now.Sub(since).Seconds(); elapsed > 0 {
		speed = float64(done) / elapsed
	}
	s.Live.Update(id, float64(done), speed, now)
}

// lanesOf are the lanes the engines encode in, each once.
func lanesOf(plan Plan, engines []transcode.Accel) []Lane {
	var lanes []Lane
	for _, engine := range engines {
		if lane := plan.Lane(engine); !slices.Contains(lanes, lane) {
			lanes = append(lanes, lane)
		}
	}
	return lanes
}

// enginesFrom drops the engines before the first one of the lane.
func enginesFrom(plan Plan, engines []transcode.Accel, lane Lane) []transcode.Accel {
	first := slices.IndexFunc(engines, func(engine transcode.Accel) bool { return plan.Lane(engine) == lane })
	return engines[max(0, first):]
}

// enginesFor lists the engines to try on this machine.
func (s *Service) enginesFor(run *fileRun) ([]transcode.Accel, error) {
	return enginesOn(s.Hardware, run)
}

// enginesOn lists the engines to try on a machine; a conversion that encodes no video needs none.
func enginesOn(machine Hardware, run *fileRun) ([]transcode.Accel, error) {
	if !run.plan.EncodesVideo {
		return []transcode.Accel{transcode.Software}, nil
	}
	codec, known := run.plan.videoCodec()
	if !known {
		return nil, ErrEngineUnavailable
	}
	return ResolveEngines(machine, EngineQuery{Setup: run.setup(), Requested: run.override.Engine, Codec: codec, TenBit: run.plan.tenBitVideo()})
}

// outputWait is how long a result another machine wrote may take to show up in full on a network share.
const outputWait, outputPoll = 90 * time.Second, 2 * time.Second

// ErrOutputIncomplete is a result that does not show the size it was made with.
var ErrOutputIncomplete = errors.New("transcoder: the result does not show its size yet")

// awaitSize waits for output to show size before it takes the original's place; a share may lag or answer stale.
func (s *Service) awaitSize(ctx context.Context, output string, size int64, progress *jobs.Progress) error {
	if size <= 0 {
		return nil
	}
	for waited := time.Duration(0); ; waited += outputPoll {
		info, err := s.FS.Stat(output)
		if err == nil && info.Size == size {
			return nil
		}
		if waited >= outputWait {
			return errors.Join(fmt.Errorf("%w: %s has %d of %d bytes", ErrOutputIncomplete, output, info.Size, size), err)
		}
		progress.Beat()
		if err := s.Clock.Sleep(ctx, outputPoll); err != nil {
			return err
		}
	}
}

func (s *Service) outputPath(run *fileRun, pass int) string {
	name := fmt.Sprintf("%d.%d.%s", run.item.MediaObjectID, pass, extensionOf(run.plan.Container))
	return path.Join(run.workRoot().Path, library.RecycleBinDirectory, WorkDirectory, name)
}

// extensionOf is the file extension of a container name.
func extensionOf(container string) string {
	if container == "matroska" {
		return "mkv"
	}
	return strings.ToLower(container)
}

func (s *Service) discard(output string) { _ = s.FS.Remove(output) }

// acquireLane waits for a place in the lane, showing signs of life while it does.
func (s *Service) acquireLane(ctx context.Context, lane Lane, progress *jobs.Progress) (func(), error) {
	for {
		if release, ok := s.Slots.Acquire(lane); ok {
			return release, nil
		}
		progress.Beat()
		if err := s.Clock.Sleep(ctx, laneWait); err != nil {
			return nil, err
		}
	}
}

// encode writes the pass's output with the first engine step that works; a step that fails early hands over to the next.
func (s *Service) encode(ctx context.Context, run *fileRun, engines []transcode.Accel, pass PassSettings, output string) (transcode.Accel, error) {
	if err := s.FS.MkdirAll(path.Dir(output), 0o755); err != nil {
		return "", err
	}
	var last error
	for _, engine := range engines {
		lane := run.plan.Lane(engine)
		release, err := s.acquireLane(ctx, lane, run.progress)
		if err != nil {
			return "", err
		}
		err = s.encodeOn(ctx, run, engine, lane, pass, output)
		release()
		if err == nil {
			return engine, nil
		}
		var early *earlyError
		if !errors.As(err, &early) || ctx.Err() != nil {
			return "", err
		}
		s.discard(output)
		last = err
	}
	return "", last
}

// earlyError is a step that failed before it got anywhere: the next engine gets the file.
type earlyError struct{ cause error }

func (e *earlyError) Error() string {
	return "transcoder: the engine failed at the start: " + e.cause.Error()
}
func (e *earlyError) Unwrap() error { return e.cause }

// encodeOn runs ffmpeg once per step the engine offers: frames kept on the GPU, then decoded on the CPU.
func (s *Service) encodeOn(ctx context.Context, run *fileRun, engine transcode.Accel, lane Lane, pass PassSettings, output string) error {
	support := s.supportOf(run, engine)
	marker := transcode.MarkerValue(run.target.Name, run.stored.Revision, pass.Pass, s.Clock.Now().UTC().Format("2006-01-02"))
	loudness := s.measureLoudness(ctx, run)
	run.pass = pass.Pass
	build := func(fullGPU bool) transcode.ConvertSpec {
		return DropAbsentFilters(BuildSpec(BuildInput{
			File: run.source, Plan: run.plan, Target: run.target, Setup: run.setup(), Pass: pass, Marker: marker, Encoder: support,
			Device: s.device(engine), FullGPU: fullGPU, Tolerant: run.item.Attempts > 0, Input: run.abs, Output: output, Loudness: loudness,
		}), s.availableFilters())
	}
	specs := specSteps(run, engine, build)
	var last error
	for _, spec := range specs {
		err := s.runFFmpeg(ctx, run, spec, lane)
		if err == nil {
			return s.carryTags(ctx, spec, output)
		}
		var early *earlyError
		if !errors.As(err, &early) || ctx.Err() != nil {
			return err
		}
		s.discard(output)
		last = err
	}
	return last
}

// supportOf is the encoder the engine converts the plan's video with.
func (s *Service) supportOf(run *fileRun, engine transcode.Accel) transcode.EncoderSupport {
	support := transcode.EncoderSupport{Engine: engine}
	if run.plan.EncodesVideo {
		codec, _ := run.plan.videoCodec()
		support, _ = s.Hardware.EncoderFor(engine, codec)
		support.Engine, support.Codec = engine, codec
	}
	return support
}

// specSteps are the ways to run a conversion on the engine, best first: frames kept on the GPU, then decoded on the CPU.
func specSteps(run *fileRun, engine transcode.Accel, build func(fullGPU bool) transcode.ConvertSpec) []transcode.ConvertSpec {
	decoded := build(false)
	if engine != transcode.Software && transcode.CanKeepFramesOnGPU(engine) && sourceDecodesOnGPU(run.source) && allOnGPU(engine, decoded) {
		return []transcode.ConvertSpec{build(true), decoded}
	}
	return []transcode.ConvertSpec{decoded}
}

func (s *Service) device(engine transcode.Accel) string {
	if s.Devices == nil {
		return ""
	}
	return s.Devices(engine)
}

// sourceDecodesOnGPU says the picture the conversion reads is one the GPU's decoder takes.
func sourceDecodesOnGPU(file transcode.File) bool {
	for _, stream := range realVideo(file) {
		return transcode.HardwareDecodable(stream.Codec, stream.BitDepth)
	}
	return false
}

// allOnGPU says every encoded video stream has GPU forms of its filters.
func allOnGPU(engine transcode.Accel, spec transcode.ConvertSpec) bool {
	for _, video := range spec.Video {
		if !video.Copy && !transcode.CanRunOnGPU(engine, video) {
			return false
		}
	}
	return len(spec.Video) > 0
}

// runFFmpeg starts one spec and waits for it, reporting progress; a failure in the first 5 % is an earlyError.
func (s *Service) runFFmpeg(ctx context.Context, run *fileRun, spec transcode.ConvertSpec, lane Lane) error {
	args, err := transcode.ConvertArgs(spec)
	if err != nil {
		return describe("build the command", err)
	}
	total := int64(run.source.Duration.Seconds())
	var reached atomic.Int64
	id := run.item.MediaObjectID
	s.Live.Begin(Running{
		MediaObjectID: id, CategoryID: run.item.CategoryID, Path: run.relPath, Kind: run.item.Kind, Engine: string(spec.Engine), Pass: run.pass,
		TotalSeconds: run.source.Duration.Seconds(), StartedAt: s.Clock.Now(),
	}, s.Clock.Now())
	defer s.Live.End(id)
	process, err := s.Starter.Start(ctx, args, func(report transcode.Progress) {
		reached.Store(int64(report.OutTime))
		run.progress.Set(int64(report.OutTime.Seconds()), total)
		s.Live.Update(id, report.OutTime.Seconds(), report.Speed, s.Clock.Now())
	}, s.ScratchDir)
	if err != nil {
		return &earlyError{cause: err}
	}
	untrack := s.Slots.Track(lane, process)
	err = process.Wait()
	untrack()
	if err == nil {
		return nil
	}
	if ctx.Err() == nil && float64(reached.Load()) < earlyFailure*float64(run.source.Duration) {
		return &earlyError{cause: err}
	}
	return err
}

// carryTags writes the custom tags and the marker an MP4 that holds a cover lost on the way (ffmpeg keeps a cover or custom tags, not both).
func (s *Service) carryTags(ctx context.Context, spec transcode.ConvertSpec, output string) error {
	if spec.CustomTags || s.Tagger == nil {
		return nil
	}
	if flags := strings.ToLower(spec.Container); flags != "mp4" && flags != "m4a" && flags != "m4v" {
		return nil
	}
	tags := map[string]string{MarkerTag: spec.Marker}
	for key, value := range spec.Tags {
		if name := strings.ToLower(key); strings.HasPrefix(name, "musicbrainz") || strings.HasPrefix(name, "acoustid") {
			tags[key] = value
		}
	}
	return s.Tagger.WriteTags(ctx, output, tags)
}

// judgeResult probes the output and applies the setup's checks.
func (s *Service) judgeResult(ctx context.Context, run *fileRun, output string) (Outcome, transcode.File, error) {
	var result transcode.File
	err := iogate.OnDisk(ctx, "", []string{output}, func() (probeErr error) {
		result, probeErr = s.Prober.ProbeStreams(ctx, output)
		return probeErr
	})
	if err != nil {
		// A result nobody can read is a refused result, not a broken system.
		return Outcome{Failures: []Reason{{Code: ReasonUnreadable, Stream: -1}}}, transcode.File{}, nil //nolint:nilerr // an unreadable result is refused, not an error
	}
	if info, statErr := s.FS.Stat(output); statErr == nil && result.SizeBytes == 0 {
		result.SizeBytes = info.Size
	}
	original := run.source
	if original.SizeBytes == 0 {
		original.SizeBytes = run.info.Size
	}
	return Check(original, result, run.target, run.setup(), run.plan), result, nil
}

// refused records a result the checks turned down for good: failed, or another attempt.
func (s *Service) refused(ctx context.Context, run *fileRun, outcome Outcome, state ItemState) error {
	reasons, _ := json.Marshal(outcome.Failures)
	plan, _ := json.Marshal(run.plan)
	warnings, _ := json.Marshal(outcome.Warnings)
	if err := s.Items.SetJudgement(ctx, run.item.MediaObjectID, string(reasons), string(plan), string(warnings)); err != nil {
		return err
	}
	if err := s.succeeded(ctx, run.item.Kind); err != nil {
		return err
	}
	return s.settle(ctx, run.item.MediaObjectID, library.TranscodeState(state.State), func(item *library.TranscodeItem) {
		applyState(item, state)
		item.LastError = string(outcome.Failures[0].Code)
	})
}

// LoudnessMeter measures how loud an audio stream is by running loudnorm's first pass over it.
type LoudnessMeter interface {
	MeasureLoudness(ctx context.Context, path string, stream int, expression string) (transcode.Loudness, error)
}

// measureLoudness runs loudnorm's measuring pass over each audio stream the conversion re-encodes with loudnorm, once
// per run; a stream it cannot measure is normalised by the single pass, which works dynamically.
func (s *Service) measureLoudness(ctx context.Context, run *fileRun) map[int]transcode.Loudness {
	if run.loudness != nil {
		return run.loudness
	}
	run.loudness = map[int]transcode.Loudness{}
	meter, able := s.Prober.(LoudnessMeter)
	filters := run.setup().Audio
	if !able || filters.NormalizeMethod != settings.NormalizeLoudnorm || filters.Normalize == settings.StrengthOff || filters.Normalize == "" {
		return run.loudness
	}
	def, known := transcode.LookupFilter(string(transcode.AudioNormalize))
	if !known {
		return run.loudness
	}
	expression, err := def.Expression(string(filters.Normalize), filters.Manual[string(transcode.AudioNormalize)])
	if err != nil {
		return run.loudness
	}
	for _, stream := range run.plan.Audio {
		if stream.Action != ActionEncode {
			continue
		}
		if measured, err := meter.MeasureLoudness(ctx, run.abs, stream.Index, expression); err == nil {
			run.loudness[stream.Index] = measured
		} else if ctx.Err() != nil {
			return run.loudness
		}
	}
	return run.loudness
}

// availableFilters is what ffmpeg says it has, nil when it was never asked or the hardware seam cannot say.
func (s *Service) availableFilters() map[string]bool {
	if asked, able := s.Hardware.(interface{ Filters() map[string]bool }); able {
		return asked.Filters()
	}
	return nil
}
