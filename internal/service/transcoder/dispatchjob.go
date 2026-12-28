package transcoder

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/transcode"
)

// DispatchJobType keeps the analysis current and starts the next conversions.
const DispatchJobType = jobs.Type("transcode.dispatch")

// DispatchActionKey is the one dispatch that may be queued at a time.
const DispatchActionKey = "transcode.dispatch"

// DispatchDefinition declares the dispatcher: bookkeeping that submits the other jobs and settles a restart, so it is held back in observe mode.
var DispatchDefinition = jobs.Definition{Name: "Dispatching conversions", Type: DispatchJobType, Pool: jobs.PoolHousekeeping, Mutating: true, MaxAttempts: 2}

// EnqueueDispatch submits a dispatch; one already queued absorbs this one.
func EnqueueDispatch(ctx context.Context, queue Queue) (jobs.EnqueueResult, error) {
	return queue.Enqueue(ctx, jobs.Request{Type: DispatchJobType, ActionKey: DispatchActionKey, Priority: jobs.PriorityLow})
}

// DispatchHandler adapts the dispatcher to the job queue.
type DispatchHandler struct{ Service *Service }

// Run dispatches once.
func (h DispatchHandler) Run(ctx context.Context, _ jobs.Job) error { return h.Service.Dispatch(ctx) }

// pickWindow is how many candidates of one library and kind the dispatcher looks at; most are skipped for a lane without room.
const pickWindow = 20

// Dispatch settles what a restart left, keeps every enabled library's analysis current and starts the next
// conversions the lanes have room for. With the master switch off nothing is started.
func (s *Service) Dispatch(ctx context.Context) error {
	// Judging only reads what the probe stored, so it runs for every library with a target whatever the switches say:
	// the counts and the "next" list then show what would happen before anything is switched on.
	if err := s.enqueueJudging(ctx); err != nil {
		return err
	}
	global := s.Settings.Global()
	if s.SafeMode && global.Enabled && s.Logger != nil {
		s.Logger.Info("skipped: safe mode", "job", string(DispatchJobType))
	}
	if s.SafeMode {
		return nil
	}
	if reason := s.Held(); reason != "" {
		if global.Enabled && s.Logger != nil {
			s.Logger.Info("skipped: conversions are held", "job", string(DispatchJobType), "reason", reason)
		}
		return nil
	}
	if err := s.settleLeftovers(ctx); err != nil {
		return err
	}
	if !global.Enabled {
		return nil
	}
	libraries, err := s.dispatchLibraries(ctx)
	if err != nil {
		return err
	}
	state, err := s.dispatchState(ctx, libraries, s.Slots.Free())
	if err != nil {
		return err
	}
	for _, pick := range PickNext(state) {
		if err := s.start(ctx, pick); err != nil {
			return err
		}
	}
	return nil
}

// enqueueJudging asks for the judging of every library that has a target; one already queued absorbs the ask.
func (s *Service) enqueueJudging(ctx context.Context) error {
	all, err := s.Settings.Libraries(ctx)
	if err != nil {
		return err
	}
	for _, one := range all {
		if !one.Supported() {
			continue
		}
		if _, err := EnqueueAnalyze(ctx, s.Queue, one.CategoryID); err != nil {
			return err
		}
	}
	return nil
}

// dispatchLibraries are the libraries the dispatcher serves: enabled, with a target it can convert to.
func (s *Service) dispatchLibraries(ctx context.Context) ([]settings.TranscodeLibrary, error) {
	all, err := s.Settings.Libraries(ctx)
	if err != nil {
		return nil, err
	}
	var libraries []settings.TranscodeLibrary
	for _, one := range all {
		if one.Enabled && one.Supported() {
			libraries = append(libraries, one)
		}
	}
	return libraries, nil
}

// settleLeftovers reconciles once after a start, then only retries the replaces that could not be settled yet.
func (s *Service) settleLeftovers(ctx context.Context) error {
	s.mu.Lock()
	done, unsettled := s.reconciled, slices.Sorted(maps.Keys(s.unsettled))
	s.mu.Unlock()
	if !done {
		return s.Reconcile(ctx)
	}
	s.journalMu.Lock()
	defer s.journalMu.Unlock()
	for _, id := range unsettled {
		if s.isActive(id) {
			continue
		}
		item, found, err := s.Items.Get(ctx, id)
		if err != nil {
			return err
		}
		if !found || item.ReplaceStage == "" {
			s.setUnsettled(id, false)
			continue
		}
		s.trySettle(ctx, item)
	}
	return nil
}

// maxPickWindow bounds how far past a blocked prefix one dispatch looks.
const maxPickWindow = pickWindow * 64

// pickPastBlocked reads the first window of candidates and, while that whole window is unusable (every file on a blocked
// root or in a lane without a free slot), a window twice as large, so a blocked prefix never hides a runnable file behind it.
func (s *Service) pickPastBlocked(ctx context.Context, state DispatchState, order library.TranscodeOrder, categoryID int64, kind string) ([]library.TranscodePick, error) {
	anyFree := slices.ContainsFunc(LaneOrder, func(lane Lane) bool { return state.Free.Room(lane) > 0 })
	for window := int64(pickWindow); ; window *= 2 {
		picks, err := s.Items.Pick(ctx, order, categoryID, kind, window)
		if err != nil {
			return nil, err
		}
		s.withoutLostGPU(picks)
		usable := slices.ContainsFunc(picks, func(pick library.TranscodePick) bool {
			return state.Free.Room(Lane(pick.Lane)) > 0 && !state.BlockedRoots[pick.RootFolderID] && !state.ReadOnlyRoots[pick.RootFolderID]
		})
		if usable || !anyFree || int64(len(picks)) < window || window >= maxPickWindow {
			return picks, nil
		}
	}
}

// dispatchState reads everything the choice of the next files depends on.
func (s *Service) dispatchState(ctx context.Context, libraries []settings.TranscodeLibrary, free Places) (DispatchState, error) {
	state := DispatchState{
		Enabled: true, Free: free, Health: map[string]Health{}, Running: map[string]int{}, LastRun: map[string]int64{}, BlockedRoots: s.rootsBlocked(), ReadOnlyRoots: s.readOnlyRoots(libraries),
	}
	now := s.Clock.Now()
	failedAt := map[string]int64{}
	for _, kind := range []string{KindVideo, KindAudio, KindComic, KindEbook} {
		stored, err := s.Items.Health(ctx, kind)
		if err != nil {
			return state, err
		}
		health := healthOf(stored)
		if health.Mode == ModeBackoff && !health.BackoffUntil.After(now) {
			health = AfterBackoff(health, now)
			if err := s.Items.SaveHealth(ctx, storedHealth(kind, health, stored.RunSeq, stored.LastError)); err != nil {
				return state, err
			}
		}
		state.Health[kind], state.LastRun[kind], failedAt[kind] = health, stored.RunSeq, health.LastFailedID
	}
	running, err := s.Items.Running(ctx)
	if err != nil {
		return state, err
	}
	for _, item := range running {
		state.Running[item.Kind]++
	}
	for _, one := range libraries {
		queue := LibraryQueue{
			ID: one.CategoryID, Priority: int(one.Priority), LastServed: s.lastServed(one.CategoryID),
			Candidates: map[string][]Candidate{}, FarAway: map[string][]Candidate{},
		}
		kind := one.Kind()
		picks, err := s.pickPastBlocked(ctx, state, library.TranscodeOrder(one.Order), one.CategoryID, kind)
		if err != nil {
			return state, err
		}
		queue.Candidates[kind] = candidatesOf(kind, picks)
		if state.Health[kind].Mode == ModeProbing {
			avoidRoot, avoidPrefix := s.whereFailed(ctx, failedAt[kind])
			far, err := s.Items.PickFarAway(ctx, one.CategoryID, kind, avoidRoot, avoidPrefix, pickWindow)
			if err != nil {
				return state, err
			}
			s.withoutLostGPU(far)
			queue.FarAway[kind] = candidatesOf(kind, far)
		}
		state.Libraries = append(state.Libraries, queue)
	}
	return state, nil
}

// withoutLostGPU moves files judged for a graphics encoder to the processor's lane once no such encoder works here: the
// GPU lane then has no places, and they would wait for ever.
func (s *Service) withoutLostGPU(picks []library.TranscodePick) {
	if hasHardwareEncoder(s.Hardware) {
		return
	}
	for index := range picks {
		if Lane(picks[index].Lane) == LaneGPU {
			picks[index].Lane = string(LaneCPU)
		}
	}
}

func hasHardwareEncoder(hardware Hardware) bool {
	for _, codec := range []transcode.Codec{transcode.CodecH264, transcode.CodecHEVC, transcode.CodecAV1, transcode.CodecVP9} {
		for _, engine := range []transcode.Accel{transcode.NVENC, transcode.QSV, transcode.VAAPI} {
			if support, found := hardware.EncoderFor(engine, codec); found && support.Working {
				return true
			}
		}
	}
	return false
}

// candidatesOf names each pick's lane: a comic is the comic lane's, whatever the item row stores.
func candidatesOf(kind string, picks []library.TranscodePick) []Candidate {
	out := make([]Candidate, len(picks))
	for i, pick := range picks {
		lane := Lane(pick.Lane)
		if kind == KindComic || kind == KindEbook {
			lane = LaneBooks
		}
		out[i] = Candidate{MediaObjectID: pick.MediaObjectID, Lane: lane, LastRunSeq: pick.LastRunSeq, RootFolderID: pick.RootFolderID, Interrupted: pick.Interrupted}
	}
	return out
}

// whereFailed is the root and top-level folder of the file that failed last, which a probe stays away from.
func (s *Service) whereFailed(ctx context.Context, id int64) (rootID int64, prefix string) {
	if id == 0 {
		return 0, ""
	}
	paths, err := s.Items.Paths(ctx, id)
	if err != nil || len(paths) == 0 {
		return 0, ""
	}
	first, _, nested := strings.Cut(paths[0].RelPath, "/")
	if !nested {
		return paths[0].RootFolderID, ""
	}
	return paths[0].RootFolderID, first + "/"
}

func (s *Service) lastServed(categoryID int64) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.served[categoryID]
}

// start marks the picked file running under a new run number and queues its conversion.
func (s *Service) start(ctx context.Context, pick Pick) error {
	err := s.begin(ctx, pick, library.TranscodeNeeded, jobs.PriorityLow, nil)
	if errors.Is(err, library.ErrTranscodeState) || errors.Is(err, library.ErrNoTranscodeItem) {
		return nil
	}
	return err
}

// begin moves the file from a state to running under a new run number and queues its conversion at the priority; more
// edits the item in the same transition.
func (s *Service) begin(ctx context.Context, pick Pick, from library.TranscodeState, priority jobs.Priority, more func(*library.TranscodeItem)) error {
	stored, err := s.Items.Health(ctx, pick.Kind)
	if err != nil {
		return err
	}
	stored.RunSeq++
	if err := s.Items.SaveHealth(ctx, stored); err != nil {
		return err
	}
	id := pick.Candidate.MediaObjectID
	err = s.Items.Transition(ctx, id, from, library.TranscodeRunning, func(item *library.TranscodeItem) {
		item.LastRunSeq, item.LastError, item.FailureCode = stored.RunSeq, "", ""
		if more != nil {
			more(item)
		}
	})
	if err != nil {
		return err
	}
	s.mu.Lock()
	if s.served == nil {
		s.served = map[int64]int64{}
	}
	s.serveSeq++
	s.served[pick.LibraryID] = s.serveSeq
	s.mu.Unlock()
	if _, err := EnqueueFile(ctx, s.Queue, id, pick.LibraryID, priority); err != nil {
		_ = s.settle(ctx, id, from, nil)
		return err
	}
	return nil
}
