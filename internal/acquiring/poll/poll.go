// Package poll follows every download Solarr sent until it is imported and cleaned up (section
// 10.3, 10.9): by client reference, never by path, and never fighting what a person did in the
// client. What importing and searching mean is the media type's business, supplied as functions.
package poll

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/download"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// JobType is one poll of every download client.
const JobType = jobs.Type("downloads.poll")

// Definition runs one poll at a time; the next scheduled poll is its retry. The acquire pool, so a
// long scan or probe in maintenance never stops downloads moving (found 2026-09-28).
var Definition = jobs.Definition{Type: JobType, Pool: jobs.PoolAcquire, Mutating: true, MaxAttempts: 1, Task: "download_poll"}

// Acquisition states this package moves between (section 10.3).
const (
	StateQueued      = "QUEUED"
	StateDownloading = "DOWNLOADING"
	StateCompleted   = "COMPLETED"
	StateImporting   = "IMPORTING"
	StateImported    = "IMPORTED"
	StateCleaned     = "CLEANED"
	StateFailed      = "FAILED"
	StateCancelled   = "CANCELLED"
)

// failureMemory is how long an automatic blocklist entry lasts (section 10.11).
const failureMemory = 30 * 24 * time.Hour

// Mass disappearance: this many of a client's downloads gone at once, and at least half, is the
// client losing its queue, not a person removing downloads (section 10.9).
const massVanishFloor = 3

// Client is one configured download client as a poll needs it.
type Client struct {
	Name   string
	Client download.Client
	// Disabled clients are still followed so what they hold finishes; the queue says so.
	Disabled        bool
	RemoveCompleted bool
	// SeedRatio and SeedMinutes hold an imported download in the client until it has shared that much or for that
	// long; both zero removes it at once.
	SeedRatio   float64
	SeedMinutes int
	// SeedBoth waits for the ratio and the time rather than the first of them; MaxSeedMinutes ends the wait whatever
	// was met, so a ratio a private tracker never allows cannot keep a torrent for ever.
	SeedBoth       bool
	MaxSeedMinutes int
	// LocalPath maps a path the client reports to where Solarr sees it.
	LocalPath func(reported string) string
	// Stall removes and blocklists downloads that stop making progress; the zero value is off.
	Stall StallRules
}

// StallRules is one client's stalled-download cleanup (settings.StallRules, resolved).
type StallRules struct {
	Enabled bool
	// Strikes is how many checks in a row may find no progress; Check how often they run.
	Strikes int
	Check   time.Duration
	// NoProgress removes a download that has not moved for this long, whatever the strikes.
	NoProgress time.Duration
	// IgnoreAboveBytes leaves bigger downloads alone; 0 is no limit.
	IgnoreAboveBytes int64
}

func (c Client) seeds() bool { return c.SeedRatio > 0 || c.SeedMinutes > 0 || c.MaxSeedMinutes > 0 }

// seedGoalMet is whether a download has shared enough: the ratio, or the time, whichever comes first (both with
// SeedBoth), and always once the hard stop is reached.
func (c Client) seedGoalMet(found download.Download) bool {
	if c.MaxSeedMinutes > 0 && found.SeedingSeconds >= int64(c.MaxSeedMinutes)*60 {
		return true
	}
	ratioMet := c.SeedRatio > 0 && found.Ratio >= c.SeedRatio
	timeMet := c.SeedMinutes > 0 && found.SeedingSeconds >= int64(c.SeedMinutes)*60
	if c.SeedBoth {
		return (c.SeedRatio <= 0 || ratioMet) && (c.SeedMinutes <= 0 || timeMet) && (c.SeedRatio > 0 || c.SeedMinutes > 0)
	}
	return ratioMet || timeMet
}

// Config is what a Job needs; every function is required.
type Config struct {
	Acquisitions library.Acquisitions
	Sessions     library.ImportSessions
	// ImportRunning says a download's import job is waiting or running; nil says none is.
	ImportRunning func(ctx context.Context, acquisitionID int64) bool
	Blocklist     library.BlocklistStore
	FS            fsx.FS
	// Clients answers the enabled download clients by id.
	Clients func(ctx context.Context) (map[int64]Client, error)
	// DownloadFolders are the folders a reported path must lie in (ADR-14, section 10.9).
	DownloadFolders func(ctx context.Context) ([]string, error)
	// BlocklistDuplicates says a release found to duplicate a file the library holds is blocklisted; nil never does.
	BlocklistDuplicates func() bool
	// Import starts a targeted import of one download's folder (Invariant 17); only, when set, limits it to those
	// files, relative to the folder.
	Import func(ctx context.Context, acquisition library.Acquisition, localPath string, only []string) error
	// MayRetry says a client may be asked for a transfer again, which is a send; nil always may.
	MayRetry func() bool
	// Search searches a desired item again after its download failed.
	Search func(ctx context.Context, desiredItemID int64) error
	// History records an imported or failed download for History and the album's page.
	History func(ctx context.Context, kind download.HistoryKind, acquisition library.Acquisition, detail string)
	// Failed is optional: told with the reason after History, for the webhooks.
	Failed func(ctx context.Context, acquisition library.Acquisition, reason library.BlocklistReason, detail string)
	// SendHeld is optional: after each poll, held releases go to clients that now have room (ADR-57).
	SendHeld func(ctx context.Context) error
	// Wanted is optional: the work a download was grabbed for, false where a unit's work cannot be compared with it.
	Wanted func(ctx context.Context, desiredItemID int64) (workID int64, sameLevel bool)
	// Postpone counts a failed search of an item and keeps the hunt off it, longer with each blocked release.
	Postpone func(ctx context.Context, desiredItemID, mismatches int64) error
	// Title names a work in the note of a download that turned out to be another one.
	Title func(ctx context.Context, workID int64) string
	// Imported is optional: told once a download's files are in the library, e.g. to settle an upgrade.
	Imported func(ctx context.Context, acquisition library.Acquisition)
	// Speed is optional: told how many bytes a client downloaded in how many seconds, for the Clients page (F34).
	Speed func(ctx context.Context, downloaderID, sizeBytes, seconds int64)
	// Physical, LibraryRoots and Recycle tidy the download folder of a client that leaves its files (§10.7).
	Physical library.Physical
	// LibraryRoots are the library root folders by id.
	LibraryRoots func(ctx context.Context) (map[int64]string, error)
	// Recycle moves a file of a download, found at sourcePath, into its download folder's recycle bin.
	Recycle func(ctx context.Context, categoryID *int64, sourcePath, file string) error
	Clock   clock.Clock
	Logger  *slog.Logger
}

// Job is one poll.
type Job struct {
	config Config
	mu     sync.Mutex
	// vanishLogged is each client's mass loss as last reported: a poll runs every minute and the condition outlasts
	// it, so it is reported again only after vanishRepeat.
	vanishLogged map[string]vanishReport
	// lastRead is the latest round of client reads the queue answered from, reading the one under way.
	lastRead *clientRead
	reading  chan struct{}
}

type vanishReport struct {
	at      time.Time
	missing string
}

// vanishRepeat is how long a mass loss is left unmentioned after it was reported.
const vanishRepeat = 6 * time.Hour

// NewJob builds the handler.
func NewJob(config Config) *Job {
	if config.Logger == nil {
		config.Logger = slog.Default()
	}
	return &Job{config: config, vanishLogged: map[string]vanishReport{}}
}

// Run polls every client with a download in flight and moves each download on.
func (j *Job) Run(ctx context.Context, _ jobs.Job) error {
	polled := j.poll(ctx)
	if j.config.SendHeld == nil {
		return polled
	}
	return errors.Join(polled, j.config.SendHeld(ctx))
}

func (j *Job) poll(ctx context.Context) error {
	active, err := j.config.Acquisitions.ListActive(ctx)
	if err != nil {
		return err
	}
	imported, err := j.config.Acquisitions.ListImported(ctx)
	if err != nil {
		return err
	}
	turnedAway, err := j.config.Acquisitions.ListSeeding(ctx)
	if err != nil {
		return err
	}
	if len(active) == 0 && len(imported) == 0 && len(turnedAway) == 0 {
		return nil
	}
	clients, err := j.config.Clients(ctx)
	if err != nil {
		return err
	}
	seeding := j.sweepKept(ctx, clients, append(imported, turnedAway...))
	if len(active) == 0 {
		return seeding
	}
	byClient := make(map[int64][]library.Acquisition)
	for _, acquisition := range active {
		byClient[acquisition.DownloaderID] = append(byClient[acquisition.DownloaderID], acquisition)
	}
	var failures []error
	for clientID, acquisitions := range byClient {
		client, ok := clients[clientID]
		if !ok {
			continue // Removed: nothing to ask, nothing concluded.
		}
		if err := j.pollClient(ctx, client, acquisitions); err != nil {
			failures = append(failures, fmt.Errorf("download client %d: %w", clientID, err))
		}
	}
	return errors.Join(append(failures, seeding)...)
}

// removalPending ends the note of a download that is over but whose client did not take the removal; the sweep repeats it.
const removalPending = "could not be removed from the download client yet; tried again with every check"

func removalIsPending(acquisition library.Acquisition) bool {
	return strings.HasSuffix(acquisition.LastError, removalPending)
}

// sweepKept removes what a client still holds of downloads that are over: one kept to seed once its goal is met, and
// one whose removal failed. A download a person already removed from the client is simply done.
func (j *Job) sweepKept(ctx context.Context, clients map[int64]Client, over []library.Acquisition) error {
	byClient := make(map[int64][]library.Acquisition)
	for _, acquisition := range over {
		client, ok := clients[acquisition.DownloaderID]
		if !ok {
			continue
		}
		if removalIsPending(acquisition) || (client.RemoveCompleted && client.seeds()) {
			byClient[acquisition.DownloaderID] = append(byClient[acquisition.DownloaderID], acquisition)
		}
	}
	var failures []error
	for clientID, acquisitions := range byClient {
		client := clients[clientID]
		reported, err := listDownloads(ctx, client.Client, acquisitions)
		if err != nil {
			failures = append(failures, fmt.Errorf("download client %d: %w", clientID, err))
			continue
		}
		byRef := make(map[string]download.Download, len(reported))
		for _, one := range reported {
			byRef[one.ClientRef] = one
		}
		now := j.config.Clock.Now().Unix()
		for _, acquisition := range acquisitions {
			found, present := byRef[acquisition.DownloadClientRef]
			pending := removalIsPending(acquisition)
			// A refused download was judged when it was refused; only an imported one may hold files not looked at yet.
			if present && (!pending || acquisition.State == StateImported) {
				keep, err := j.holdsUnplaced(ctx, acquisition.ID)
				if err != nil {
					failures = append(failures, err)
				}
				if err != nil || keep {
					continue
				}
			}
			if present && !pending && !client.seedGoalMet(seededSince(found, acquisition, now)) {
				if err := j.forgetMissing(ctx, acquisition.ID); err != nil {
					failures = append(failures, err)
				}
				continue
			}
			if !present {
				gone, err := j.goneLongEnough(ctx, acquisition.ID, now)
				if err != nil {
					failures = append(failures, err)
				}
				if err != nil || !gone {
					continue
				}
			}
			if present {
				if err := client.Client.Remove(ctx, acquisition.DownloadClientRef, true); err != nil {
					failures = append(failures, err)
					continue
				}
			}
			note := ""
			if acquisition.State == StateImported && leavesFiles(client) {
				note = j.tidyLeftovers(ctx, acquisition)
			}
			if err := j.over(ctx, acquisition, note, now); err != nil && !errors.Is(err, library.ErrStateChanged) {
				failures = append(failures, err)
			}
		}
	}
	return errors.Join(failures...)
}

// seededSince counts, for a client that does not say how long it has seeded, from when the download ended here: it was
// complete by then, so the goal is met late rather than never.
func seededSince(found download.Download, acquisition library.Acquisition, now int64) download.Download {
	if found.NoSeedingTime {
		found.SeedingSeconds = now - acquisition.UpdatedAt
	}
	return found
}

func leavesFiles(client Client) bool {
	leaves, ok := client.Client.(download.LeavesFiles)
	return ok && leaves.LeavesFilesOnRemove()
}

// over records that the client holds the download no longer; a turned-away one stays FAILED.
func (j *Job) over(ctx context.Context, acquisition library.Acquisition, note string, now int64) error {
	if acquisition.State != StateFailed {
		return j.transition(ctx, acquisition, StateCleaned, note, now)
	}
	if removalIsPending(acquisition) {
		detail := strings.TrimSuffix(strings.TrimSuffix(acquisition.LastError, removalPending), "; ")
		if err := j.transition(ctx, acquisition, StateFailed, detail, now); err != nil {
			return err
		}
	}
	return j.config.Acquisitions.ForgetSeeding(ctx, acquisition.ID)
}

// listDownloads asks a client for the downloads of these acquisitions alone. A client that can answer by reference does;
// any other is listed once per category the acquisitions were sent in, never as a whole, since a shared client's
// category-less listing is only a window and a finished download falls out of it.
func listDownloads(ctx context.Context, client download.Client, acquisitions []library.Acquisition) ([]download.Download, error) {
	refs := make([]string, 0, len(acquisitions))
	categories := map[string]bool{}
	for _, acquisition := range acquisitions {
		refs = append(refs, acquisition.DownloadClientRef)
		categories[acquisition.ClientCategory] = true
	}
	if by, ok := client.(download.ByReference); ok {
		listed, err := by.DownloadsByRef(ctx, refs)
		if !errors.Is(err, download.ErrByRefUnsupported) {
			return listed, err
		}
	}
	var listed []download.Download
	for _, category := range slices.Sorted(maps.Keys(categories)) {
		part, err := client.Downloads(ctx, category)
		if err != nil {
			return nil, err
		}
		listed = append(listed, part...)
	}
	return listed, nil
}

func (j *Job) pollClient(ctx context.Context, client Client, acquisitions []library.Acquisition) error {
	reported, err := listDownloads(ctx, client.Client, acquisitions)
	if err != nil {
		return err
	}
	byRef := make(map[string]download.Download, len(reported))
	for _, entry := range reported {
		byRef[entry.ClientRef] = entry
	}
	massVanish := j.massVanish(acquisitions, byRef)
	if massVanish {
		j.reportMassVanish(client, acquisitions, byRef)
	}
	var failures []error
	for _, acquisition := range acquisitions {
		entry, found := byRef[acquisition.DownloadClientRef]
		err := j.advance(ctx, client, acquisition, entry, found, massVanish)
		if errors.Is(err, library.ErrStateChanged) {
			j.config.Logger.Debug("acquisition changed during the poll; left for the next", slog.Int64("acquisition_id", acquisition.ID))
			continue
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("acquisition %d: %w", acquisition.ID, err))
		}
	}
	return errors.Join(failures...)
}

// reportMassVanish says which downloads the client no longer has, once per vanishRepeat and again whenever a
// different set is missing.
func (j *Job) reportMassVanish(client Client, acquisitions []library.Acquisition, byRef map[string]download.Download) {
	var missing []string
	for _, acquisition := range acquisitions {
		if _, found := byRef[acquisition.DownloadClientRef]; !found && (acquisition.State == StateQueued || acquisition.State == StateDownloading) {
			missing = append(missing, strconv.FormatInt(acquisition.ID, 10)+" "+acquisition.CandidateTitle)
		}
	}
	slices.Sort(missing)
	report := vanishReport{at: j.config.Clock.Now(), missing: strings.Join(missing, "\x00")}
	j.mu.Lock()
	last, reported := j.vanishLogged[client.Name]
	repeated := reported && last.missing == report.missing && report.at.Sub(last.at) < vanishRepeat
	if !repeated {
		j.vanishLogged[client.Name] = report
	}
	j.mu.Unlock()
	if repeated {
		return
	}
	j.config.Logger.Error("a download client no longer has most of Solarr's downloads; nothing is marked failed or "+
		"sent again until you look: remove the ones that are gone from Activity -> Queue",
		slog.String("client", client.Name), slog.Int("missing", len(missing)), slog.Any("downloads", missing))
}

func (j *Job) massVanish(acquisitions []library.Acquisition, byRef map[string]download.Download) bool {
	watched, missing := 0, 0
	for _, acquisition := range acquisitions {
		if acquisition.State != StateQueued && acquisition.State != StateDownloading {
			continue
		}
		watched++
		if _, found := byRef[acquisition.DownloadClientRef]; !found {
			missing++
		}
	}
	return missing >= massVanishFloor && missing*2 >= watched
}

// transition moves an acquisition on from the state this pass read it in; a row a person changed meanwhile comes back
// as library.ErrStateChanged, which the pass drops: the next one reads the truth. What a poll finds unchanged is not
// written again, since it runs every minute.
func (j *Job) transition(ctx context.Context, acquisition library.Acquisition, to, note string, at int64) error {
	if acquisition.State == to && acquisition.LastError == note {
		return nil
	}
	return j.config.Acquisitions.Transition(ctx, acquisition.ID, acquisition.State, to, note, at)
}

// missingGrace is how long a download must stay unlisted before it counts as removed: a client restarting or still
// loading its session answers with a list that lacks it.
const missingGrace = 10 * time.Minute

// goneLongEnough marks a download the client did not list and says whether it has been missing for missingGrace.
func (j *Job) goneLongEnough(ctx context.Context, acquisitionID, now int64) (bool, error) {
	since, err := j.config.Acquisitions.MarkMissing(ctx, acquisitionID, now)
	if err != nil {
		return false, err
	}
	return time.Duration(now-since)*time.Second >= missingGrace, nil
}

// forgetMissing clears the mark of a download the client lists again.
func (j *Job) forgetMissing(ctx context.Context, acquisitionID int64) error {
	if _, marked, err := j.config.Acquisitions.MissingSince(ctx, acquisitionID); err != nil || !marked {
		return err
	}
	return j.config.Acquisitions.ClearMissing(ctx, acquisitionID)
}

func (j *Job) advance(
	ctx context.Context, client Client, acquisition library.Acquisition, entry download.Download, found, massVanish bool,
) error {
	now := j.config.Clock.Now().Unix()
	if acquisition.State == StateImporting {
		return j.followImport(ctx, client, acquisition)
	}
	if !found {
		if massVanish {
			return nil
		}
		gone, err := j.goneLongEnough(ctx, acquisition.ID, now)
		if err != nil || !gone {
			return err
		}
		// Its finished files may still be there: that is the person's to import or to remove, never ours to fail.
		if acquisition.State == StateCompleted && acquisition.DownloadDir != "" && j.checkPath(ctx, acquisition.DownloadDir) == "" {
			note := "removed from the download client; its files are still in " + acquisition.DownloadDir
			if acquisition.LastError == note {
				return nil
			}
			return j.transition(ctx, acquisition, StateCompleted, note, now)
		}
		// A person removed it: record that, never send it again on our own (section 10.9).
		return j.setFailed(ctx, acquisition, "removed from the download client")
	}
	if err := j.forgetMissing(ctx, acquisition.ID); err != nil {
		return err
	}
	if reused, err := j.checkFingerprint(ctx, acquisition, entry); err != nil || reused {
		return err
	}
	switch entry.State {
	case download.StateCompleted:
		return j.completed(ctx, client, acquisition, entry)
	case download.StateRemoved:
		// The client dropped it (a person, or its own duplicate check): recorded, never sent again on our own.
		return j.setFailed(ctx, acquisition, entry.Error)
	case download.StateFailed:
		if entry.LocalError {
			return j.waitOnClient(ctx, client, acquisition, entry.Error, now)
		}
		// What failed while the client was signed out is asked for again before it counts against the release.
		if retrier, ok := client.Client.(download.Retrier); ok && acquisition.LastError == download.OfflineError {
			// Kept waiting while nothing may be sent: a failure now would cost the release.
			if j.config.MayRetry != nil && !j.config.MayRetry() {
				return nil
			}
			err := retrier.Retry(ctx, acquisition.DownloadClientRef)
			if err == nil {
				return j.transition(ctx, acquisition, StateDownloading, "", now)
			}
			if !errors.Is(err, download.ErrRefused) {
				return err
			}
		}
		return j.failed(ctx, client, acquisition, library.BlocklistDownloadFailed, entry.Error)
	case download.StateDownloading, download.StateProcessing:
		// The client runs it again: its earlier local error no longer applies.
		if acquisition.State == StateQueued || acquisition.LastError != "" {
			if err := j.transition(ctx, acquisition, StateDownloading, "", now); err != nil {
				return err
			}
		}
		if entry.State == download.StateDownloading {
			return j.checkStall(ctx, client, acquisition, entry)
		}
	case download.StatePaused, download.StateQueued:
		if acquisition.LastError == download.OfflineError {
			return j.transition(ctx, acquisition, StateDownloading, "", now)
		}
		// Waiting is not stalling, and a download a person paused is theirs: its clock starts again once it runs.
		if !client.Stall.Enabled {
			return nil
		}
		if _, found, err := j.config.Acquisitions.Stall(ctx, acquisition.ID); err != nil || !found {
			return err
		}
		return j.config.Acquisitions.ForgetStall(ctx, acquisition.ID)
	}
	return nil
}

// waitOnClient keeps a download whose client cannot use its own disk in the queue with the client's message: the release
// is not at fault, so nothing is blocklisted or searched again, and it goes on when the client does.
func (j *Job) waitOnClient(ctx context.Context, client Client, acquisition library.Acquisition, detail string, now int64) error {
	if acquisition.State == StateDownloading && acquisition.LastError == detail {
		return nil
	}
	j.config.Logger.Warn("a download client reports it cannot use its own files; the download waits",
		slog.String("client", client.Name), slog.String("release", acquisition.CandidateTitle), slog.String("detail", detail))
	// The time spent waiting is no stall once it runs again.
	if err := j.config.Acquisitions.ForgetStall(ctx, acquisition.ID); err != nil {
		return err
	}
	return j.transition(ctx, acquisition, StateDownloading, detail, now)
}

// checkStall compares a running download's progress every Check: a check that finds it has not moved is a strike, and
// Strikes in a row, or NoProgress without moving, fail it like a download the client failed (blocklisted, searched
// again).
func (j *Job) checkStall(ctx context.Context, client Client, acquisition library.Acquisition, entry download.Download) error {
	rules := client.Stall
	if !rules.Enabled || (rules.IgnoreAboveBytes > 0 && entry.SizeBytes > rules.IgnoreAboveBytes) {
		return nil
	}
	now := j.config.Clock.Now().Unix()
	state, found, err := j.config.Acquisitions.Stall(ctx, acquisition.ID)
	if err != nil {
		return err
	}
	switch {
	case !found:
		return j.config.Acquisitions.SetStall(ctx, acquisition.ID, library.StallState{LeftBytes: entry.SizeLeftBytes, ProgressAt: now, CheckedAt: now})
	case now-state.CheckedAt < int64(rules.Check.Seconds()):
		return nil
	case entry.SizeLeftBytes < state.LeftBytes:
		return j.config.Acquisitions.SetStall(ctx, acquisition.ID, library.StallState{LeftBytes: entry.SizeLeftBytes, ProgressAt: now, CheckedAt: now})
	}
	state.Strikes++
	state.CheckedAt = now
	still := time.Duration(now-state.ProgressAt) * time.Second
	if state.Strikes < rules.Strikes && still < rules.NoProgress {
		return j.config.Acquisitions.SetStall(ctx, acquisition.ID, state)
	}
	detail := fmt.Sprintf("stalled: no progress for %s (%d checks)", still.Round(time.Minute), state.Strikes)
	importing, missed, err := j.importFinished(ctx, client, acquisition, state, detail)
	if importing || err != nil {
		return err
	}
	if missed != "" {
		detail += "; its finished files were not imported: " + missed
	}
	j.config.Logger.Info("stalled download removed", slog.Int64("acquisition_id", acquisition.ID),
		slog.String("release", acquisition.CandidateTitle), slog.String("client", client.Name), slog.String("detail", detail))
	return j.failed(ctx, client, acquisition, library.BlocklistDownloadFailed, detail)
}

// importFinished brings in the files of a stalled download that did arrive (finished tracks or episodes) before it is
// removed; the download stays in the client until that import ends (followImport). It answers false, and nothing
// changed, when the client cannot say or nothing is finished; missed says why finished files could not be taken.
func (j *Job) importFinished(
	ctx context.Context, client Client, acquisition library.Acquisition, state library.StallState, detail string,
) (importing bool, missed string, err error) {
	finisher, ok := client.Client.(download.FinishedFiles)
	if !ok {
		return false, "", nil
	}
	folder, files, err := finisher.FinishedFiles(ctx, acquisition.DownloadClientRef)
	if err != nil {
		return false, "the client could not list them: " + err.Error(), nil //nolint:nilerr // told in the failure instead
	}
	if len(files) == 0 {
		return false, "", nil
	}
	local := folder
	if client.LocalPath != nil {
		local = client.LocalPath(folder)
	}
	if problem := j.checkPath(ctx, local); problem != "" {
		return false, problem, nil
	}
	now := j.config.Clock.Now().Unix()
	if err := j.config.Acquisitions.SetPath(ctx, acquisition.ID, local, now); err != nil {
		return false, "", err
	}
	acquisition.DownloadDir = local
	if err := j.config.Import(ctx, acquisition, local, files); err != nil {
		return false, "the import could not start: " + err.Error(), nil //nolint:nilerr // told in the failure instead
	}
	state.ImportingFinished = true
	if err := j.config.Acquisitions.SetStall(ctx, acquisition.ID, state); err != nil {
		return false, "", err
	}
	j.config.Logger.Info("stalled download: importing what finished", slog.Int64("acquisition_id", acquisition.ID),
		slog.String("release", acquisition.CandidateTitle), slog.Int("files", len(files)))
	return true, "", j.transition(ctx, acquisition, StateImporting,
		fmt.Sprintf("%s; importing the %d finished %s, the rest is searched for again", detail, len(files), plural(len(files), "file", "files")), now)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// checkFingerprint records the client's own name and size when a download is first seen; a
// reference that later names another download is a different download (section 10.9).
func (j *Job) checkFingerprint(ctx context.Context, acquisition library.Acquisition, entry download.Download) (bool, error) {
	if entry.Name == "" {
		return false, nil // the client does not know the name yet
	}
	// A torrent's reference is its info hash, which cannot name another download; its name changes once a magnet's metadata arrives.
	if acquisition.Protocol == "torrent" {
		return false, nil
	}
	fingerprint := "client:" + entry.Name
	now := j.config.Clock.Now().Unix()
	if !strings.HasPrefix(acquisition.ClientFingerprint, "client:") {
		return false, j.config.Acquisitions.SetFingerprint(ctx, acquisition.ID, fingerprint, now)
	}
	if acquisition.ClientFingerprint == fingerprint {
		return false, nil
	}
	// A person (or the client) can rename a job; only a name and a size that both differ mean another download.
	if sameSize(acquisition.SizeBytes, entry.SizeBytes) {
		return false, j.config.Acquisitions.SetFingerprint(ctx, acquisition.ID, fingerprint, now)
	}
	return true, j.setFailed(ctx, acquisition, "the download client reused this reference for another download")
}

// renameSizeTolerance is how far the client's size may be from the release's before they are different downloads.
const renameSizeTolerance = 0.02

// sameSize says two sizes may be one download; an unknown size (0) cannot tell them apart.
func sameSize(sent, reported int64) bool {
	if sent == 0 || reported == 0 {
		return true
	}
	return math.Abs(float64(sent-reported)) <= renameSizeTolerance*float64(max(sent, reported))
}

// setFailed is the one way a download becomes FAILED, so every failure reaches History.
func (j *Job) setFailed(ctx context.Context, acquisition library.Acquisition, detail string) error {
	return j.setFailedFor(ctx, acquisition, library.BlocklistDownloadFailed, detail)
}

// setFailedFor is setFailed that also says why, for the webhook that tells a failed import from a failed download.
func (j *Job) setFailedFor(ctx context.Context, acquisition library.Acquisition, reason library.BlocklistReason, detail string) error {
	if err := j.transition(ctx, acquisition, StateFailed, detail, j.config.Clock.Now().Unix()); err != nil {
		return err
	}
	j.config.History(ctx, download.HistoryFailed, acquisition, detail)
	if j.config.Failed != nil {
		j.config.Failed(ctx, acquisition, reason, detail)
	}
	return nil
}

func (j *Job) completed(ctx context.Context, client Client, acquisition library.Acquisition, entry download.Download) error {
	now := j.config.Clock.Now().Unix()
	// Only a download seen running measures the client: one first seen finished says nothing of how long it took.
	if j.config.Speed != nil && acquisition.State == StateDownloading && entry.SizeBytes > 0 && now > acquisition.UpdatedAt {
		j.config.Speed(ctx, acquisition.DownloaderID, entry.SizeBytes, now-acquisition.UpdatedAt)
	}
	localPath := entry.Path
	if client.LocalPath != nil {
		localPath = client.LocalPath(entry.Path)
	}
	if err := j.gather(ctx, client, acquisition); err != nil {
		return err
	}
	localPath = j.jobFolder(ctx, localPath)
	if err := j.config.Acquisitions.SetPath(ctx, acquisition.ID, localPath, now); err != nil {
		return err
	}
	if problem := j.checkPath(ctx, localPath); problem != "" {
		// Reported and kept: the next poll tries again once the folders or the mapping are right.
		return j.transition(ctx, acquisition, StateCompleted, problem, now)
	}
	acquisition.DownloadDir = localPath
	only, err := j.ownFiles(ctx, client, acquisition)
	if err != nil {
		return err
	}
	if err := j.config.Import(ctx, acquisition, localPath, only); err != nil {
		return j.transition(ctx, acquisition, StateCompleted, "import could not start: "+err.Error(), now)
	}
	return j.transition(ctx, acquisition, StateImporting, "", now)
}

// gather moves the folders of a download laid down as several (disc folders) under the one folder the import reads;
// a folder already moved is skipped, so a poll after a crash finishes the job.
func (j *Job) gather(ctx context.Context, client Client, acquisition library.Acquisition) error {
	gatherer, ok := client.Client.(download.Gatherer)
	if !ok {
		return nil
	}
	target, sources, err := gatherer.Gather(ctx, acquisition.DownloadClientRef)
	if err != nil || target == "" {
		return err
	}
	local := func(reported string) string {
		if client.LocalPath != nil {
			return client.LocalPath(reported)
		}
		return reported
	}
	target = local(target)
	// Paths a client reports are evidence, not truth: nothing is made or moved outside the download folders.
	if j.checkPlace(ctx, target) != "" {
		return nil // completed says why, on the same path
	}
	if err := j.config.FS.MkdirAll(target, 0o755); err != nil {
		return err
	}
	for _, source := range sources {
		source = local(source)
		if j.checkPlace(ctx, source) != "" {
			continue
		}
		if _, err := j.config.FS.Stat(source); err != nil {
			continue
		}
		if err := j.config.FS.Rename(source, path.Join(target, path.Base(source))); err != nil {
			return err
		}
	}
	return nil
}

// ownFiles is what a client whose folder is shared between downloads says this one brought; nil takes the whole folder.
func (j *Job) ownFiles(ctx context.Context, client Client, acquisition library.Acquisition) ([]string, error) {
	own, ok := client.Client.(download.OwnFiles)
	if !ok {
		return nil, nil
	}
	return own.OwnFiles(ctx, acquisition.DownloadClientRef)
}

// jobFolder is the folder a download lives in: a client that names the one file it produced (SABnzbd does for a
// single-file job) means its folder, but never a download folder itself, which holds everything else too.
func (j *Job) jobFolder(ctx context.Context, localPath string) string {
	clean := path.Clean(localPath)
	info, err := j.config.FS.Stat(clean)
	if err != nil || info.IsDir {
		return localPath
	}
	parent := path.Dir(clean)
	folders, err := j.config.DownloadFolders(ctx)
	if err != nil {
		return localPath
	}
	for _, folder := range folders {
		root := path.Clean(folder)
		if parent != root && fsx.Within(root, parent) {
			return parent
		}
	}
	return localPath
}

// checkPath refuses a path outside every download folder or that does not exist (ADR-14): a path
// the client reports is evidence, not truth, and never a reason to walk anywhere else.
func (j *Job) checkPath(ctx context.Context, localPath string) string {
	if problem := j.checkPlace(ctx, localPath); problem != "" {
		return problem
	}
	if _, err := j.config.FS.Stat(path.Clean(localPath)); err != nil {
		return fmt.Sprintf("%s cannot be read here: %v", localPath, err)
	}
	return ""
}

// checkPlace refuses a path that does not lie below a download folder, whether or not it exists.
func (j *Job) checkPlace(ctx context.Context, localPath string) string {
	if localPath == "" {
		return "the download client reported no folder for this download"
	}
	folders, err := j.config.DownloadFolders(ctx)
	if err != nil {
		return "download folders could not be read: " + err.Error()
	}
	clean := path.Clean(localPath)
	inside := false
	for _, folder := range folders {
		root := path.Clean(folder)
		if clean == root {
			// A download folder holds every other download too: a client naming it (an empty or ".." name, a
			// mapping that ends one level short) must not have all of it imported as this one.
			return fmt.Sprintf("%s is a whole download folder, not one download in it", localPath)
		}
		if fsx.Within(root, clean) {
			inside = true
		}
	}
	if !inside {
		return fmt.Sprintf("%s is outside every download folder; add the folder, or a remote path mapping on the download client", localPath)
	}
	return ""
}

// followImport moves a download on once its import finishes: imported, waiting for a person or for room, or failed.
func (j *Job) followImport(ctx context.Context, client Client, acquisition library.Acquisition) error {
	sessions, err := j.config.Sessions.ListForAcquisition(ctx, acquisition.ID)
	if err != nil {
		return err
	}
	if len(sessions) == 0 {
		return nil // Not started yet: the queue has it.
	}
	// An archive and its loose files are two sessions of one job: judged only when all are over, never the last alone.
	for _, session := range sessions {
		if session.State != library.ImportDone && session.State != library.ImportFailed {
			return nil
		}
	}
	if j.config.ImportRunning != nil && j.config.ImportRunning(ctx, acquisition.ID) {
		return nil
	}
	var units []library.Unit
	sessionError := ""
	for _, session := range sessions {
		sessionUnits, err := j.config.Sessions.ListUnits(ctx, session.ID)
		if err != nil {
			return err
		}
		units = append(units, sessionUnits...)
		if sessionError == "" {
			sessionError = session.Error
		}
	}
	// Placed, not merely decided: a committed unit with no work is one its library could not take (no root, no room).
	placed, waiting, noRoom, duplicates, belowProfile, worse, heldElsewhere := 0, 0, 0, 0, 0, 0, 0
	for _, unit := range units {
		switch {
		case unit.Decision == library.UnitSkip && unit.Reason == library.UnitReasonDuplicate:
			duplicates++
		case unit.Decision == library.UnitSkip && unit.Reason == library.UnitReasonBelowProfile:
			belowProfile++
		case unit.Decision == library.UnitSkip && unit.Reason == library.UnitReasonWorse:
			worse++
		case unit.Decision == library.UnitSkip && unit.Reason == library.UnitReasonHeldElsewhere:
			heldElsewhere++
		case unit.Decision == library.UnitCommit && unit.WorkID != nil:
			placed++
		case unit.Decision == library.UnitCommit:
			noRoom++
		case unit.Decision == library.UnitQueue:
			waiting++
		}
	}
	now := j.config.Clock.Now().Unix()
	stall, _, err := j.config.Acquisitions.Stall(ctx, acquisition.ID)
	if err != nil {
		return err
	}
	switch {
	case noRoom > 0:
		// A library-side failure is never the release's: kept, not blocklisted, until the import retry places it.
		return j.transition(ctx, acquisition, StateImporting, WaitingForRoom, now)
	case gatedOnAudio(units) && placed == 0:
		return j.gated(ctx, acquisition)
	case gatedOnAudio(units):
		// Part of the release was placed: it is not taken again, and the held files wait like any other.
		if acquisition.LastError == WaitingForReview {
			return nil
		}
		if err := j.blocklist(ctx, acquisition, library.BlocklistImportFailed, audioGateRecord); err != nil {
			return err
		}
		return j.transition(ctx, acquisition, StateImporting, WaitingForReview, now)
	case waiting > 0 && placed > 0:
		// Units still held for a person need the downloaded files, so nothing is cleaned up yet.
		return j.transition(ctx, acquisition, StateImporting, WaitingForReview, now)
	case placed > 0 && j.otherWork(ctx, acquisition, units) != 0:
		return j.importedOtherWork(ctx, client, acquisition, j.otherWork(ctx, acquisition, units))
	case placed > 0 && stall.ImportingFinished:
		return j.finishedImported(ctx, client, acquisition)
	case placed > 0:
		if err := j.transition(ctx, acquisition, StateImported, "", now); err != nil {
			return err
		}
		acquisition.State, acquisition.LastError = StateImported, ""
		j.config.History(ctx, download.HistoryImported, acquisition, "")
		if j.config.Imported != nil {
			j.config.Imported(ctx, acquisition)
		}
		return j.cleanUp(ctx, client, acquisition)
	case waiting > 0:
		return j.transition(ctx, acquisition, StateImporting, WaitingForReview, now)
	case sessionError != "":
		// The library failed to place it (permissions, I/O), which says nothing about the release: kept, not blocklisted.
		note := "the library could not place it: " + sessionError
		if acquisition.LastError != note {
			return j.transition(ctx, acquisition, StateImporting, note, now)
		}
		// A transient failure heals without a person: the import runs again, at most once per importRetryEvery.
		if time.Duration(now-acquisition.UpdatedAt)*time.Second < importRetryEvery || acquisition.DownloadDir == "" {
			return nil
		}
		if err := j.config.Import(ctx, acquisition, acquisition.DownloadDir, nil); err != nil {
			j.config.Logger.Warn("import retry did not start", slog.Int64("acquisition_id", acquisition.ID), slog.Any("error", err))
		}
		// Written although nothing changed: its time is what spaces the retries.
		return j.config.Acquisitions.Transition(ctx, acquisition.ID, StateImporting, StateImporting, note, now)
	case heldElsewhere > 0:
		return j.refusedOtherWork(ctx, client, acquisition, units)
	case belowProfile > 0:
		// What the probe found is not what the library wants, whatever the release's name did not say: blocklisted, the next one is grabbed.
		return j.turnAway(ctx, client, acquisition, library.BlocklistRejectedWorse, library.UnitReasonBelowProfile, verdictOf(units))
	case worse > 0:
		return j.turnAway(ctx, client, acquisition, library.BlocklistRejectedWorse, library.UnitReasonWorse, verdictOf(units))
	case duplicates > 0:
		return j.duplicate(ctx, client, acquisition, verdictOf(units))
	default:
		return j.turnAway(ctx, client, acquisition, library.BlocklistImportFailed, "the import found nothing it could use", verdictOf(units))
	}
}

// gatedOnAudio says a unit waits because its samples failed an import gate.
func gatedOnAudio(units []library.Unit) bool {
	return slices.ContainsFunc(units, func(unit library.Unit) bool {
		return unit.Decision == library.UnitQueue && strings.Contains(unit.Reason, library.UnitReasonAudioGate)
	})
}

// audioGateRecord is the structured record of a download the audio gates held.
const audioGateRecord = `{"code":"` + audioGateCode + `"}`

const (
	audioGateCode = "audio_gate"
	mismatchCode  = "identity_mismatch"
)

// gated fails a download that brought nothing past the audio gates. The client is left alone, since removing a download
// removes its files, which the held unit still needs.
func (j *Job) gated(ctx context.Context, acquisition library.Acquisition) error {
	earlier, err := j.earlierBlocks(ctx, acquisition, audioGateCode)
	if err != nil {
		return err
	}
	if err := j.blocklist(ctx, acquisition, library.BlocklistImportFailed, audioGateRecord); err != nil {
		return err
	}
	if err := j.setFailedFor(ctx, acquisition, library.BlocklistImportFailed, library.UnitReasonAudioGate+"; its files stay in the download folder"); err != nil {
		return err
	}
	if acquisition.DesiredItemID != nil {
		j.searchAgain(ctx, *acquisition.DesiredItemID, earlier)
	}
	return nil
}

// earlierBlocks is how many of the wanted item's releases are blocked for the same reason.
func (j *Job) earlierBlocks(ctx context.Context, acquisition library.Acquisition, code string) (int64, error) {
	if acquisition.DesiredItemID == nil {
		return 0, nil
	}
	// A release with nothing to blocklist it by would be found again at once, so its item always waits.
	if acquisition.CandidateGUID == "" && acquisition.ContentHash == "" {
		return 1, nil
	}
	return j.config.Blocklist.BlocksByCode(ctx, *acquisition.DesiredItemID, code, j.config.Clock.Now().Unix())
}

// searchAgain searches at once after the first such release only: releases sharing a fault would otherwise be fetched
// one after another, so from the second the item waits, longer each time.
func (j *Job) searchAgain(ctx context.Context, itemID, earlier int64) {
	var err error
	if earlier == 0 {
		err = j.config.Search(ctx, itemID)
	} else if j.config.Postpone != nil {
		err = j.config.Postpone(ctx, itemID, earlier+1)
	}
	if err != nil {
		j.config.Logger.Warn("search after a blocklisted download not arranged", slog.Int64("desired_item_id", itemID), slog.Any("error", err))
	}
}

// otherWork is the work a download turned out to be when none of it is the one it was grabbed for, else 0.
func (j *Job) otherWork(ctx context.Context, acquisition library.Acquisition, units []library.Unit) int64 {
	if j.config.Wanted == nil || acquisition.DesiredItemID == nil {
		return 0
	}
	wanted, sameLevel := j.config.Wanted(ctx, *acquisition.DesiredItemID)
	if !sameLevel {
		return 0
	}
	var other int64
	for _, unit := range units {
		if unit.Decision == library.UnitSkip && unit.Reason == library.UnitReasonClip {
			continue
		}
		// A unit skipped or held may be the wanted one, so only a download wholly placed elsewhere says anything.
		elsewhere := unit.Decision == library.UnitCommit || (unit.Decision == library.UnitSkip && unit.Reason == library.UnitReasonHeldElsewhere)
		if !elsewhere || unit.WorkID == nil || *unit.WorkID == wanted {
			return 0
		}
		other = *unit.WorkID
	}
	return other
}

// identityMismatch is the structured record of a download that was not what it was grabbed for.
type identityMismatch struct {
	Code         string `json:"code"`
	Wanted       int64  `json:"wanted"`
	IdentifiedAs int64  `json:"identifiedAs"`
}

// importedOtherWork keeps what a download turned out to be and blocklists the release.
func (j *Job) importedOtherWork(ctx context.Context, client Client, acquisition library.Acquisition, other int64) error {
	note := j.withTitle(ctx, OtherWork, other)
	itemID := *acquisition.DesiredItemID
	earlier, err := j.blockMismatch(ctx, acquisition, other)
	if err != nil {
		return err
	}
	if err := j.transition(ctx, acquisition, StateImported, note, j.config.Clock.Now().Unix()); err != nil {
		return err
	}
	acquisition.State, acquisition.LastError = StateImported, note
	j.config.History(ctx, download.HistoryImported, acquisition, note)
	if j.config.Imported != nil {
		j.config.Imported(ctx, acquisition)
	}
	j.searchAgain(ctx, itemID, earlier)
	return j.cleanUp(ctx, client, acquisition)
}

// refusedOtherWork ends a download that turned out to be a work the library holds complete: recycled, its release
// blocklisted, and the wanted work searched again.
func (j *Job) refusedOtherWork(ctx context.Context, client Client, acquisition library.Acquisition, units []library.Unit) error {
	other := j.otherWork(ctx, acquisition, units)
	if other == 0 {
		// The wanted item is gone or changed since: nothing is left to compare with, so the release is only turned away.
		return j.turnAway(ctx, client, acquisition, library.BlocklistImportFailed, library.UnitReasonHeldElsewhere, verdictOf(units))
	}
	earlier, err := j.blockMismatch(ctx, acquisition, other)
	if err != nil {
		return err
	}
	kept, err := j.drop(ctx, client, acquisition, verdictOf(units), "a download of another work could not be removed from the client")
	if err != nil {
		return err
	}
	detail := joinNote(j.withTitle(ctx, library.UnitReasonHeldElsewhere, other), kept)
	if err := j.setFailedFor(ctx, acquisition, library.BlocklistImportFailed, detail); err != nil {
		return err
	}
	j.searchAgain(ctx, *acquisition.DesiredItemID, earlier)
	return nil
}

// blockMismatch blocklists a release that held another work, and answers how many of the item's were blocked for that before.
func (j *Job) blockMismatch(ctx context.Context, acquisition library.Acquisition, other int64) (earlier int64, err error) {
	if earlier, err = j.earlierBlocks(ctx, acquisition, mismatchCode); err != nil {
		return 0, err
	}
	wanted, _ := j.config.Wanted(ctx, *acquisition.DesiredItemID)
	record, err := json.Marshal(identityMismatch{Code: mismatchCode, Wanted: wanted, IdentifiedAs: other})
	if err != nil {
		return 0, err
	}
	return earlier, j.blocklist(ctx, acquisition, library.BlocklistImportFailed, string(record))
}

func (j *Job) withTitle(ctx context.Context, note string, workID int64) string {
	if j.config.Title != nil {
		if title := j.config.Title(ctx, workID); title != "" {
			return note + ": " + title
		}
	}
	return note
}

// duplicate ends a download whose files the library holds already: blocklisted and searched again only when the person
// asked for that, otherwise just removed, since a search would find the same release.
func (j *Job) duplicate(ctx context.Context, client Client, acquisition library.Acquisition, verdict verdict) error {
	const detail = "its picture is one the library already holds, and it is no better"
	if j.config.BlocklistDuplicates != nil && j.config.BlocklistDuplicates() {
		return j.turnAway(ctx, client, acquisition, library.BlocklistRejectedWorse, detail, verdict)
	}
	note, err := j.drop(ctx, client, acquisition, verdict, "duplicate download could not be removed from the client")
	if err != nil {
		return err
	}
	return j.setFailed(ctx, acquisition, joinNote(detail, note))
}

// verdict is why an import took nothing from a download.
type verdict int

const (
	// notTurnedAway has a file that still waits, failed or was not identified: its data stays with the client.
	notTurnedAway verdict = iota
	// unwanted is a duplicate, a worse or a below-profile release, which a torrent may go on sharing.
	unwanted
	// harmful holds blocked content, which is never shared on.
	harmful
)

func verdictOf(units []library.Unit) verdict {
	result := notTurnedAway
	for _, unit := range units {
		switch {
		case unit.Decision != library.UnitSkip:
			return notTurnedAway
		case strings.HasPrefix(unit.Reason, model.ReasonBlockedContent), strings.HasPrefix(unit.Reason, model.ReasonBlockedPattern):
			result = harmful
		case unit.Reason == library.UnitReasonDuplicate, unit.Reason == library.UnitReasonBelowProfile,
			unit.Reason == library.UnitReasonWorse, unit.Reason == library.UnitReasonHeldElsewhere:
			result = max(result, unwanted)
		default:
			return notTurnedAway
		}
	}
	return result
}

// drop takes a download the import took nothing from out of its client, and answers the note on what stays.
func (j *Job) drop(ctx context.Context, client Client, acquisition library.Acquisition, verdict verdict, warning string) (string, error) {
	if verdict == unwanted && client.seeds() && client.RemoveCompleted {
		return "kept in the client until its seeding goal is met", j.config.Acquisitions.KeepSeeding(ctx, acquisition.ID)
	}
	if err := client.Client.Remove(ctx, acquisition.DownloadClientRef, true); err != nil {
		// Still in the client and running for nobody, so it is followed until the client lets go of it.
		j.config.Logger.Warn(warning, slog.Int64("acquisition_id", acquisition.ID), slog.Any("error", err))
		return removalPending, j.config.Acquisitions.KeepSeeding(ctx, acquisition.ID)
	}
	if verdict == notTurnedAway || !client.RemoveCompleted || !leavesFiles(client) {
		return "", nil
	}
	return j.tidyTurnedAway(ctx, acquisition), nil
}

func joinNote(detail, note string) string {
	if note == "" {
		return detail
	}
	return detail + "; " + note
}

// finishedImported ends a stalled download whose finished files are in the library: recorded as imported, blocklisted
// so the rest is never fetched from it again, removed from the client with what it still held, and searched for again.
func (j *Job) finishedImported(ctx context.Context, client Client, acquisition library.Acquisition) error {
	now := j.config.Clock.Now()
	const note = "stalled; its finished files were imported"
	if err := j.transition(ctx, acquisition, StateImported, note, now.Unix()); err != nil {
		return err
	}
	acquisition.State, acquisition.LastError = StateImported, note
	j.config.History(ctx, download.HistoryImported, acquisition, "the finished files of a download that stalled")
	if j.config.Imported != nil {
		j.config.Imported(ctx, acquisition)
	}
	if err := j.blocklistFailed(ctx, acquisition, library.BlocklistDownloadFailed); err != nil {
		return err
	}
	if keep, err := j.holdsUnplaced(ctx, acquisition.ID); err != nil {
		return err
	} else if keep {
		// The files stay in the client; the search for the rest still runs.
		j.config.Logger.Warn("stalled download kept: it holds files that were not imported", slog.Int64("acquisition_id", acquisition.ID))
	} else if err := client.Client.Remove(ctx, acquisition.DownloadClientRef, true); err != nil {
		j.config.Logger.Warn("stalled download could not be removed from the client", slog.Int64("acquisition_id", acquisition.ID), slog.Any("error", err))
		if err := j.transition(ctx, acquisition, StateImported, joinNote(note, removalPending), now.Unix()); err != nil {
			return err
		}
	} else if err := j.transition(ctx, acquisition, StateCleaned, note, now.Unix()); err != nil {
		return err
	}
	if acquisition.DesiredItemID != nil {
		if err := j.config.Search(ctx, *acquisition.DesiredItemID); err != nil {
			j.config.Logger.Warn("search for the rest of a stalled download did not run",
				slog.Int64("desired_item_id", *acquisition.DesiredItemID), slog.Any("error", err))
		}
	}
	return nil
}

// importRetryEvery spaces the automatic retries of an import the library failed to place.
const importRetryEvery = 30 * time.Minute

// WaitingForReview is the note of a download whose import is held for a person: nothing is moving, so it may be removed.
const WaitingForReview = "waiting for you to identify it on the Import page"

// OtherWork starts the note of a download that was imported and is not what it was grabbed for.
const OtherWork = "imported, but it is not what this download was grabbed for; the release is blocklisted"

// WaitingForRoom is the note of a download its library could not take; the import retry places it once a root can.
const WaitingForRoom = "no root folder of its library can take it; imported once one can (Import page)"

// Held reports a download whose import waits, for a person or for room: nothing is moving, so it may be removed.
func Held(acquisition library.Acquisition) bool {
	return acquisition.State == StateImporting && (acquisition.LastError == WaitingForReview || acquisition.LastError == WaitingForRoom)
}

// cleanUp removes an imported download from the client, files included, when the client is set
// to (answered 2026-09-24); the import has already verified the library copy (Invariant 18).
func (j *Job) cleanUp(ctx context.Context, client Client, acquisition library.Acquisition) error {
	if !client.RemoveCompleted || client.seeds() {
		return nil
	}
	if keep, err := j.holdsUnplaced(ctx, acquisition.ID); err != nil || keep {
		return err
	}
	if err := client.Client.Remove(ctx, acquisition.DownloadClientRef, true); err != nil {
		return errors.Join(err, j.transition(ctx, acquisition, StateImported, removalPending, j.config.Clock.Now().Unix()))
	}
	note := ""
	if leavesFiles(client) {
		note = j.tidyLeftovers(ctx, acquisition)
	}
	return j.transition(ctx, acquisition, StateCleaned, note, j.config.Clock.Now().Unix())
}

// holdsUnplaced says a download still has files the import neither placed nor judged, so its data stays (Invariant 74).
func (j *Job) holdsUnplaced(ctx context.Context, acquisitionID int64) (bool, error) {
	sessions, err := j.config.Sessions.ListForAcquisition(ctx, acquisitionID)
	if err != nil {
		return false, err
	}
	for _, session := range sessions {
		units, err := j.config.Sessions.ListUnits(ctx, session.ID)
		if err != nil {
			return false, err
		}
		for _, unit := range units {
			switch unit.Decision {
			case library.UnitQueue:
				if unit.Reason == library.UnitReasonUnpaired {
					return true, nil
				}
			case library.UnitCommit:
			case library.UnitSkip:
				if unit.Reason == library.UnitReasonNoLibraryFits || unit.Reason == library.UnitReasonTooSmall {
					return true, nil
				}
			default:
				return true, nil
			}
		}
	}
	return false, nil
}

// failed blocklists the release for 30 days, removes it from the client and searches again
// (answered 2026-09-24, Lidarr's "Redownload failed").
func (j *Job) failed(
	ctx context.Context, client Client, acquisition library.Acquisition, reason library.BlocklistReason, detail string,
) error {
	return j.turnAway(ctx, client, acquisition, reason, detail, notTurnedAway)
}

// turnAway is failed for a release the import looked at and refused.
func (j *Job) turnAway(
	ctx context.Context, client Client, acquisition library.Acquisition, reason library.BlocklistReason, detail string, verdict verdict,
) error {
	if err := j.blocklistFailed(ctx, acquisition, reason); err != nil {
		return err
	}
	note, err := j.drop(ctx, client, acquisition, verdict, "failed download could not be removed from the client")
	if err != nil {
		return err
	}
	detail = joinNote(detail, note)
	if err := j.setFailedFor(ctx, acquisition, reason, detail); err != nil {
		return err
	}
	if acquisition.DesiredItemID != nil {
		if err := j.config.Search(ctx, *acquisition.DesiredItemID); err != nil {
			j.config.Logger.Warn("search after a failed download did not run",
				slog.Int64("desired_item_id", *acquisition.DesiredItemID), slog.Any("error", err))
		}
	}
	return nil
}

// blocklistFailed keeps the release out for failureMemory, by guid and by content (section 10.11).
func (j *Job) blocklistFailed(ctx context.Context, acquisition library.Acquisition, reason library.BlocklistReason) error {
	return j.blocklist(ctx, acquisition, reason, "")
}

// blocklist is blocklistFailed with the structured record of why.
func (j *Job) blocklist(ctx context.Context, acquisition library.Acquisition, reason library.BlocklistReason, detailJSON string) error {
	if acquisition.CandidateGUID == "" && acquisition.ContentHash == "" {
		return nil
	}
	now := j.config.Clock.Now()
	expires := now.Add(failureMemory).Unix()
	_, err := j.config.Blocklist.Create(ctx, library.NewBlocklistEntry{
		IndexerID: acquisition.IndexerID, GUID: acquisition.CandidateGUID, ContentHash: acquisition.ContentHash,
		Title:         acquisition.CandidateTitle,
		DesiredItemID: acquisition.DesiredItemID, Reason: reason, DetailJSON: detailJSON, Source: library.BlocklistSourceAuto,
		ExpiresAt: &expires, CreatedAt: now.Unix(),
	})
	return err
}
