package monitoring

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/poll"
	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/recovery"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

// SystemHealth answers the health checks that need more than the settings
// snapshot apiserver already holds -- the connection lists, which are real
// rows rather than cached scalars.
type SystemHealth struct {
	Cache *settings.Cache
	// SafeMode is the instance's safe_mode flag.
	SafeMode bool
	// Pauses says which scheduled tasks are held; nil skips that check.
	Pauses interface {
		PausedAt(scope string) (time.Time, bool)
	}
	// Queued counts Solarr's downloads in one client's queue; nil skips the full-queue check.
	Queued func(ctx context.Context, downloaderID int64) (int, error)
	// NodeStates and NodeWaiting are the nodes as the broker sees them and the errands none has taken; nil skips that check.
	NodeStates  func() []nodes.NodeState
	NodeWaiting func() map[nodes.Group]int
	// PeerFetches counts the files still to come from a paired instance; nil skips that check.
	PeerFetches func(ctx context.Context, peerID int64) (int64, error)
	// Acquisitions finds downloads waiting on a person; nil skips that check.
	Acquisitions interface {
		ListActive(ctx context.Context) ([]library.Acquisition, error)
	}
	// ClientQueues reads every download client's own queue; nil skips the paused-client check.
	ClientQueues func(ctx context.Context) ([]poll.ClientStatus, error)
	// Vanished finds full scans that held a mass vanish back; nil skips that check.
	Vanished apiserver.VanishedFiles
	// PeerRemovals reports waves of a paired instance's removals held for a person; nil skips that check.
	PeerRemovals func(ctx context.Context) []apiserver.HealthCheck
	// Registry lets each media type add its own checks; nil adds none.
	Registry *media.Registry
	// AboveRating counts a library's works its maximum rating does not admit; nil skips that check.
	AboveRating func(ctx context.Context, categoryID int64, limit library.RatingLimit) (int64, error)
	// Paused lists the providers whose circuit is open; nil skips that check.
	Paused func() []httpx.BreakerSnapshot
	// Media reports the tools media files are read with that cannot run; nil skips that check.
	Media interface {
		Available(ctx context.Context) error
	}
	// Tasks lists the periodic tasks and their last runs; nil skips the failing-task check.
	Tasks func() []jobs.Task
	// TaskRuns reads the persisted last run of every task.
	TaskRuns interface {
		List(ctx context.Context) ([]jobs.ScheduleRun, error)
	}
	// Backups lists the backup files present; nil skips the stale-backup check.
	Backups interface {
		List(ctx context.Context) ([]apiserver.BackupFileRow, error)
	}
	// BackupInterval is the gap between two scheduled backups; zero when none is scheduled.
	BackupInterval func(now time.Time) time.Duration
	// ProbeFailures counts the files the probe leaves alone because ffprobe could not read them; nil skips that check.
	ProbeFailures func(ctx context.Context) (int64, error)
	// Dangling lists the library rows that name a setting that no longer exists; nil skips that check.
	Dangling func(ctx context.Context) ([]recovery.OrphanedReference, error)
	// Folders lists the download folders and ReadDir lists one, live: a finished folder Solarr cannot see fails every import; nil skips that check.
	Folders func(ctx context.Context) ([]settings.DownloadFolder, error)
	ReadDir func(path string) error
	// FollowsWithoutLibrary counts the enabled follows no library was recorded for; nil skips that check.
	FollowsWithoutLibrary func(ctx context.Context) (int64, error)
	// Findings counts the library problems still open; nil skips that check.
	Findings func(ctx context.Context) (int64, error)
	// Now stamps the stale-backup check.
	Now func() time.Time
}

// Checks reports what is missing. Every probe is best-effort: a failure to
// read one list is reported as nothing rather than failing the whole screen,
// since a health page that will not render is worse than an incomplete one.
func (a SystemHealth) Checks(ctx context.Context) []apiserver.HealthCheck {
	var checks []apiserver.HealthCheck

	indexers, indexerErr := a.Cache.Indexers(ctx)
	downloaders, downloaderErr := a.Cache.Downloaders(ctx)
	var active []library.Acquisition
	if a.Acquisitions != nil {
		active, _ = a.Acquisitions.ListActive(ctx)
	}
	if indexerErr == nil && !anyEnabledIndexer(indexers) {
		checks = append(checks, apiserver.HealthCheck{
			ID: "no_indexer", Severity: apiserver.HealthWarning,
			Message: "No indexer is enabled, so nothing can be searched for.",
			Link:    "/connections/indexers",
		})
	}
	checks = append(checks, unreadableIndexers(indexers)...)
	if a.searchingOffWithConnections(indexers, downloaders) {
		checks = append(checks, apiserver.HealthCheck{
			ID: "searching_off", Severity: apiserver.HealthWarning,
			Message: "Automatic searching is off, so nothing wanted is searched for until you switch on \"Search for what is missing\" in the scheduler.",
			Link:    "/settings/scheduler",
		})
	}
	if downloaderErr == nil && !anyEnabledDownloader(downloaders) {
		checks = append(checks, apiserver.HealthCheck{
			ID: "no_downloader", Severity: apiserver.HealthWarning,
			Message: "No download client is enabled, so nothing found could be fetched.",
			Link:    "/connections/downloaders",
		})
	}
	checks = append(checks, waitingForReview(active)...)
	checks = append(checks, disabledClientChecks(downloaders, active)...)
	checks = append(checks, a.pausedClients(ctx, active)...)
	snapshot := a.Cache.Snapshot()
	checks = append(checks, a.vanishedHeld(ctx, snapshot)...)
	if a.PeerRemovals != nil {
		checks = append(checks, a.PeerRemovals(ctx)...)
	}
	checks = append(checks, a.mediaChecks(snapshot)...)
	checks = append(checks, a.heldByRating(ctx, snapshot)...)
	checks = append(checks, a.pausedProviders(ctx)...)
	checks = append(checks, a.missingMediaTools(ctx)...)
	checks = append(checks, a.failingTasks(ctx)...)
	checks = append(checks, a.staleBackup(ctx)...)
	checks = append(checks, a.damagedBackup(ctx)...)
	checks = append(checks, a.unreadableFiles(ctx)...)
	checks = append(checks, a.libraryProblems(ctx)...)
	checks = append(checks, a.danglingReferences(ctx)...)
	checks = append(checks, a.followsWithoutLibrary(ctx)...)
	checks = append(checks, a.unreadableFinishedFolders(ctx)...)
	checks = append(checks, pausedByMode(a.SafeMode, snapshot)...)
	checks = append(checks, a.pausedTasks()...)
	checks = append(checks, a.fullQueues(ctx, downloaders)...)
	if a.NodeStates != nil && a.NodeWaiting != nil {
		checks = append(checks, pausedNodeWork(snapshot.Nodes(), a.NodeStates(), a.NodeWaiting())...)
	}
	checks = append(checks, a.switchedOffPeers(ctx, snapshot.Peers())...)
	return append(checks, pausedForRoom(snapshot)...)
}

var nodeWork = map[nodes.Group]string{
	nodes.GroupScan: "Scanning", nodes.GroupProbe: "Probing", nodes.GroupPictures: "Picture work",
	nodes.GroupFingerprint: "Fingerprinting", nodes.GroupTranscode: "Converting", nodes.GroupFiles: "File work",
}

// pausedNodeWork names the kinds of work no node takes because those that would are switched off or paused.
func pausedNodeWork(rows []settings.Node, states []nodes.NodeState, waiting map[nodes.Group]int) []apiserver.HealthCheck {
	var checks []apiserver.HealthCheck
	for _, group := range nodes.Groups {
		if slices.ContainsFunc(states, func(node nodes.NodeState) bool { return node.Enabled && !node.Paused && node.Groups[group] }) {
			continue
		}
		var off []string
		for _, row := range rows {
			if (row.State == settings.NodeDisabled || row.Paused) && (row.Builtin || row.State != settings.NodePending) && row.Groups[string(group)] {
				off = append(off, cmp.Or(row.Name, "this instance"))
			}
		}
		if len(off) == 0 {
			continue
		}
		checks = append(checks, paused("paused_nodes_"+string(group), nodeWork[group]+" is",
			fmt.Sprintf("every node that does it is switched off or paused (%s), with %d waiting", strings.Join(off, ", "), waiting[group]),
			"It resumes when one of them is switched on or resumed.", "/nodes"))
	}
	return checks
}

// switchedOffPeers names each paired instance switched off with files still to come from it.
func (a SystemHealth) switchedOffPeers(ctx context.Context, peers []settings.Peer) []apiserver.HealthCheck {
	if a.PeerFetches == nil {
		return nil
	}
	var checks []apiserver.HealthCheck
	for _, peer := range peers {
		if peer.State != settings.PeerDisabled {
			continue
		}
		open, err := a.PeerFetches(ctx, peer.ID)
		if err != nil || open == 0 {
			continue
		}
		checks = append(checks, paused(fmt.Sprintf("paused_peer_%d", peer.ID), "Fetching from "+peer.Name+" is",
			fmt.Sprintf("that paired instance is switched off, with %d %s still to come", open, plural(int(open), "file", "files")),
			"It resumes when you switch it on again.", "/nodes"))
	}
	return checks
}

// paused is the one shape of a warning that work is held (invariant 29): what, why with what was measured, and what ends it.
func paused(id, what, why, resumes, link string) apiserver.HealthCheck {
	return apiserver.HealthCheck{
		ID: id, Severity: apiserver.HealthWarning, Message: what + " paused: " + why + ". " + resumes,
		Link: link, Dismissible: true,
	}
}

// pausedByMode names what safe mode and the Solarr mode hold back.
func pausedByMode(safeMode bool, snapshot *settings.Snapshot) []apiserver.HealthCheck {
	var checks []apiserver.HealthCheck
	if safeMode {
		checks = append(checks, paused("paused_safe_mode",
			"Automatic searching, RSS, cutoff upgrades, conversions, tag writing and sending monitoring to an *Arr are",
			"this instance runs in safe mode", "Start it without safe_mode to resume them.", ""))
	}
	switch snapshot.SolarrMode() {
	case settings.ModePauseDownloads:
		checks = append(checks, paused("paused_mode", "Sending to download clients is",
			"the Solarr mode is set to pause downloads", "Set the mode back to normal to resume.", "/settings/general"))
	case settings.ModeObserve:
		checks = append(checks, paused("paused_mode", "Searching and sending to download clients are",
			"the Solarr mode is set to observe", "Set the mode back to normal to resume.", "/settings/general"))
	}
	return checks
}

// pausedTasks names the scheduled tasks a person paused and has not resumed.
func (a SystemHealth) pausedTasks() []apiserver.HealthCheck {
	if a.Pauses == nil {
		return nil
	}
	since := func(at time.Time) string { return "by hand on " + at.UTC().Format("2 Jan 15:04 UTC") }
	if at, all := a.Pauses.PausedAt(jobs.AllTasks); all {
		return []apiserver.HealthCheck{paused("paused_all_tasks", "All scheduled tasks are", since(at),
			"They resume when you resume them.", "/settings/scheduler")}
	}
	if a.Tasks == nil {
		return nil
	}
	var names []string
	var first time.Time
	for _, task := range a.Tasks() {
		at, held := a.Pauses.PausedAt(task.Key)
		if !held {
			continue
		}
		names = append(names, task.Name)
		if first.IsZero() || at.Before(first) {
			first = at
		}
	}
	if len(names) == 0 {
		return nil
	}
	return []apiserver.HealthCheck{paused("paused_tasks", strings.Join(names, ", ")+" "+plural(len(names), "is", "are"), since(first),
		"Resume them in the scheduler.", "/settings/scheduler")}
}

// AllQueuesFull says every enabled client already holds as many of Solarr's downloads as its queue length limit allows,
// so a search could send nothing.
func AllQueuesFull(ctx context.Context, downloaders []settings.Downloader, queued func(context.Context, int64) (int, error)) (bool, error) {
	full := false
	for _, downloader := range downloaders {
		if !downloader.Enabled {
			continue
		}
		limit := downloader.Options().MaxQueuedDownloads()
		if limit <= 0 {
			return false, nil
		}
		held, err := queued(ctx, downloader.ID)
		if err != nil || held < limit {
			return false, err
		}
		full = true
	}
	return full, nil
}

// fullQueues names the clients whose queue depth holds automatic sends back (ADR-57).
func (a SystemHealth) fullQueues(ctx context.Context, downloaders []settings.Downloader) []apiserver.HealthCheck {
	if a.Queued == nil {
		return nil
	}
	var checks []apiserver.HealthCheck
	for _, downloader := range downloaders {
		limit := downloader.Options().MaxQueuedDownloads()
		if !downloader.Enabled || limit <= 0 {
			continue
		}
		queued, err := a.Queued(ctx, downloader.ID)
		if err != nil || queued < limit {
			continue
		}
		checks = append(checks, paused(fmt.Sprintf("full_queue_%d", downloader.ID),
			"Automatic sends to "+downloader.Name+" are",
			fmt.Sprintf("%d of Solarr's downloads are in its queue (limit %d)", queued, limit),
			fmt.Sprintf("They resume when it holds fewer than %d; releases found meanwhile wait.", limit), "/connections/downloaders"))
	}
	if full, err := AllQueuesFull(ctx, downloaders, a.Queued); err == nil && full {
		checks = append(checks, paused("paused_hunt_queues", "Automatic searching is", "every download client has as many downloads as its Downloads at once allows",
			"It resumes when one has room; RSS and manual searches go on.", "/connections/downloaders"))
	}
	return checks
}

// unreadableIndexers names each enabled indexer whose capabilities were never read: searches skip it and say why.
func unreadableIndexers(indexers []settings.Indexer) []apiserver.HealthCheck {
	var checks []apiserver.HealthCheck
	for _, found := range indexers {
		if found.Enabled && found.CategoriesJSON == "" {
			checks = append(checks, apiserver.HealthCheck{
				ID: fmt.Sprintf("indexer_unreadable_%d", found.ID), Severity: apiserver.HealthWarning,
				Message: found.Name + " is not searched: its capabilities were never read (is the host reachable?).",
				Link:    "/connections/indexers",
			})
		}
	}
	return checks
}

// missingMediaTools says ffprobe or ffmpeg cannot run: no file can be read, so no import or scan can work.
func (a SystemHealth) missingMediaTools(ctx context.Context) []apiserver.HealthCheck {
	if a.Media == nil {
		return nil
	}
	err := a.Media.Available(ctx)
	if err == nil {
		return nil
	}
	return []apiserver.HealthCheck{{
		ID: "media_tools_missing", Severity: apiserver.HealthError,
		Message: "Solarr cannot run the tools that read media files, so nothing can be scanned or imported: " + err.Error(),
	}}
}

// unreadableFinishedFolders names each watched download folder Solarr cannot list now: the classic remote-path mistake, after which every
// import of that client's downloads fails.
func (a SystemHealth) unreadableFinishedFolders(ctx context.Context) []apiserver.HealthCheck {
	if a.Folders == nil || a.ReadDir == nil {
		return nil
	}
	folders, err := a.Folders(ctx)
	if err != nil {
		return nil
	}
	var checks []apiserver.HealthCheck
	for _, folder := range folders {
		if !folder.Watch {
			continue
		}
		if err := a.ReadDir(folder.Path); err != nil {
			checks = append(checks, apiserver.HealthCheck{
				ID: fmt.Sprintf("download_folder_unreadable_%d", folder.ID), Severity: apiserver.HealthError,
				Message: fmt.Sprintf("Solarr cannot read %s, where finished downloads are expected: mount it into the container or set the remote and local path of the download client.", folder.Path),
				Link:    "/storage/downloads",
			})
		}
	}
	return checks
}

// followsWithoutLibrary says how many follows have no library: they are skipped until one is chosen.
func (a SystemHealth) followsWithoutLibrary(ctx context.Context) []apiserver.HealthCheck {
	if a.FollowsWithoutLibrary == nil {
		return nil
	}
	count, err := a.FollowsWithoutLibrary(ctx)
	if err != nil || count == 0 {
		return nil
	}
	return []apiserver.HealthCheck{{
		ID: "follows_without_library", Severity: apiserver.HealthWarning,
		Message: fmt.Sprintf("%d follows have no library, so the daily check skips them. Open one and choose where its releases go.", count),
	}}
}

// danglingReferences names each setting that library rows still point at after it was removed; nothing repairs them.
func (a SystemHealth) danglingReferences(ctx context.Context) []apiserver.HealthCheck {
	if a.Dangling == nil {
		return nil
	}
	dangling, err := a.Dangling(ctx)
	if err != nil {
		return nil
	}
	var checks []apiserver.HealthCheck
	for _, reference := range dangling {
		checks = append(checks, apiserver.HealthCheck{
			ID: fmt.Sprintf("dangling_%s_%d", reference.Column, reference.ID), Severity: apiserver.HealthWarning,
			Message: fmt.Sprintf("%d rows of %s name %s %d, which no longer exists.", reference.Rows, reference.Table, strings.ReplaceAll(strings.TrimSuffix(reference.Column, "_id"), "_", " "), reference.ID),
		})
	}
	return checks
}

// unreadableFiles says how many media files ffprobe could not read; they are left alone and retried with growing waits.
func (a SystemHealth) unreadableFiles(ctx context.Context) []apiserver.HealthCheck {
	if a.ProbeFailures == nil {
		return nil
	}
	count, err := a.ProbeFailures(ctx)
	if err != nil || count == 0 {
		return nil
	}
	return []apiserver.HealthCheck{{
		ID: "unreadable_files", Severity: apiserver.HealthWarning,
		Message: fmt.Sprintf("%d media files could not be read (damaged, copy-protected or an unusual format) and are tried again only after growing waits. \"Read unreadable files again\" in Settings, General tries them now.", count),
		Link:    "/settings/general",
	}}
}

// libraryProblems says how many findings of the library checks are open.
func (a SystemHealth) libraryProblems(ctx context.Context) []apiserver.HealthCheck {
	if a.Findings == nil {
		return nil
	}
	count, err := a.Findings(ctx)
	if err != nil || count == 0 {
		return nil
	}
	return []apiserver.HealthCheck{{
		ID: "library_findings", Severity: apiserver.HealthWarning,
		Message: fmt.Sprintf("The library checks have %d open findings (damaged, cut-short or fake audio and the like).", count),
		Link:    "/library/findings",
	}}
}

// staleBackup warns when the newest backup is older than two scheduled gaps; no backup yet says nothing,
// since a fresh install has none until its first scheduled run.
func (a SystemHealth) staleBackup(ctx context.Context) []apiserver.HealthCheck {
	if a.Backups == nil || a.BackupInterval == nil || a.Now == nil {
		return nil
	}
	now := a.Now()
	interval := a.BackupInterval(now)
	if interval <= 0 {
		return nil
	}
	rows, err := a.Backups.List(ctx)
	if err != nil {
		return nil
	}
	var newest time.Time
	for _, row := range rows {
		if !row.PreMigration && !strings.HasSuffix(row.Name, store.DamagedSuffix) && row.TakenAt.After(newest) {
			newest = row.TakenAt
		}
	}
	if newest.IsZero() || now.Sub(newest) <= 2*interval {
		return nil
	}
	return []apiserver.HealthCheck{{
		ID: "backup_stale", Severity: apiserver.HealthWarning,
		Message: fmt.Sprintf("The newest backup is %d days old, older than two scheduled backups.", int(now.Sub(newest).Hours()/24)),
		Link:    "/settings/backups",
	}}
}

// damagedBackup names the newest copy that failed its check while no later backup has passed one.
func (a SystemHealth) damagedBackup(ctx context.Context) []apiserver.HealthCheck {
	if a.Backups == nil {
		return nil
	}
	rows, err := a.Backups.List(ctx)
	if err != nil {
		return nil
	}
	var damaged string
	var damagedAt, soundAt time.Time
	for _, row := range rows {
		switch {
		case !strings.HasSuffix(row.Name, store.DamagedSuffix):
			if row.TakenAt.After(soundAt) {
				soundAt = row.TakenAt
			}
		case row.TakenAt.After(damagedAt):
			damaged, damagedAt = row.Name, row.TakenAt
		}
	}
	if damaged == "" || soundAt.After(damagedAt) {
		return nil
	}
	return []apiserver.HealthCheck{{
		ID: "backup_damaged", Severity: apiserver.HealthError,
		Message: fmt.Sprintf("A backup found damage and is kept as %s in the backup folder; the older backups are kept too. Restart Solarr to have the database checked and, if it is damaged, restored.", damaged),
		Link:    "/settings/backups",
	}}
}

// failingTasks names each periodic task whose last run ended in an error.
func (a SystemHealth) failingTasks(ctx context.Context) []apiserver.HealthCheck {
	if a.Tasks == nil || a.TaskRuns == nil {
		return nil
	}
	runs, err := a.TaskRuns.List(ctx)
	if err != nil {
		return nil
	}
	failed := make(map[string]string, len(runs))
	for _, run := range runs {
		if run.LastOutcome == "error" {
			failed[run.TaskKey] = run.LastError
		}
	}
	var checks []apiserver.HealthCheck
	for _, task := range a.Tasks() {
		reason, found := failed[task.Key]
		if !found {
			continue
		}
		message := fmt.Sprintf("The scheduled task %q failed on its last run", task.Name)
		if reason != "" {
			message += ": " + reason
		}
		checks = append(checks, apiserver.HealthCheck{
			ID: "task_failing_" + task.Key, Severity: apiserver.HealthWarning,
			Message: message + ".", Link: "/settings/scheduler",
		})
	}
	return checks
}

// workLevel is the key of the level a media type lists its works on ("series", "movies").
func (a SystemHealth) workLevel(mediaType string) string {
	if a.Registry != nil {
		for _, descriptor := range a.Registry.Descriptors() {
			if string(descriptor.Key) != mediaType {
				continue
			}
			for _, level := range descriptor.Levels {
				if level.Entity == model.LevelEntityWork {
					return level.Key
				}
			}
		}
	}
	return "works"
}

// heldByRating names each library holding works its maximum rating does not admit: they are never searched there.
func (a SystemHealth) heldByRating(ctx context.Context, snapshot *settings.Snapshot) []apiserver.HealthCheck {
	if a.AboveRating == nil {
		return nil
	}
	var checks []apiserver.HealthCheck
	for _, category := range snapshot.Categories() {
		if category.MaxAge == nil {
			continue
		}
		count, err := a.AboveRating(ctx, category.ID, library.RatingLimit{MaxAge: *category.MaxAge, AllowUnrated: category.AllowUnrated})
		if err != nil || count == 0 {
			continue
		}
		checks = append(checks, apiserver.HealthCheck{
			ID: fmt.Sprintf("above_rating_%d", category.ID), Severity: apiserver.HealthWarning,
			Message: fmt.Sprintf("%d in %s are above its maximum rating and are never searched; move them to another library or raise the limit.", count, category.Name),
			Link:    fmt.Sprintf("/library/%d/%s?above_rating=1", category.ID, a.workLevel(category.MediaType)),
		})
	}
	return checks
}

// mediaChecks asks each media type that can say what its libraries lack.
func (a SystemHealth) mediaChecks(snapshot *settings.Snapshot) []apiserver.HealthCheck {
	if a.Registry == nil {
		return nil
	}
	var checks []apiserver.HealthCheck
	for _, failure := range a.Registry.Unhealthy() {
		severity := apiserver.HealthWarning
		if failure.Panicked {
			severity = apiserver.HealthError
		}
		checks = append(checks, apiserver.HealthCheck{
			ID: fmt.Sprintf("module_unhealthy_%s_%s", failure.Media, strings.ReplaceAll(failure.Capability, " ", "_")), Severity: severity,
			Message: fmt.Sprintf("The %s module's %s has failed %d times in a row since %s: %s. It clears by itself after its next success.",
				failure.Media, failure.Capability, failure.Failures, failure.Since.UTC().Format("2006-01-02 15:04 UTC"), failure.Cause),
		})
	}
	for _, descriptor := range a.Registry.Descriptors() {
		module, ok := media.Capability[media.Healthy](a.Registry, descriptor.Key)
		if !ok {
			continue
		}
		libraries := len(snapshot.CategoryIDsOf(string(descriptor.Key)))
		for _, check := range module.HealthChecks(libraries) {
			checks = append(checks, apiserver.HealthCheck{ID: check.ID, Severity: check.Severity, Message: check.Message, Link: check.Link, Until: check.Until})
		}
	}
	return checks
}

// waitingForReview counts the downloads whose import is held: until someone identifies them, or until a root has room.
func waitingForReview(active []library.Acquisition) []apiserver.HealthCheck {
	waiting, noRoom, clientFault := 0, 0, 0
	for _, acquisition := range active {
		if acquisition.State == poll.StateDownloading && acquisition.LastError != "" &&
			acquisition.LastError != poll.WaitingForReview && acquisition.LastError != poll.WaitingForRoom {
			clientFault++
		}
		if acquisition.State != poll.StateImporting {
			continue
		}
		switch acquisition.LastError {
		case poll.WaitingForReview:
			waiting++
		case poll.WaitingForRoom:
			noRoom++
		}
	}
	var checks []apiserver.HealthCheck
	if clientFault > 0 {
		checks = append(checks, apiserver.HealthCheck{
			ID: "downloads_client_cannot_write", Severity: apiserver.HealthWarning,
			Message: fmt.Sprintf("%d %s waiting because %s download client cannot use its own files (a full disk or an unmounted share?): free the space or fix the mount, and %s on.",
				clientFault, plural(clientFault, "download is", "downloads are"), plural(clientFault, "its", "their"), plural(clientFault, "it carries", "they carry")),
			Link: "/activity/queue", Dismissible: true,
		})
	}
	if waiting > 0 {
		checks = append(checks, apiserver.HealthCheck{
			ID: "downloads_waiting_for_review", Severity: apiserver.HealthWarning,
			Message: fmt.Sprintf("%d %s waiting for you to identify %s on the Import page.",
				waiting, plural(waiting, "download is", "downloads are"), plural(waiting, "it", "them")),
			Link: "/storage/import",
		})
	}
	if noRoom > 0 {
		checks = append(checks, apiserver.HealthCheck{
			ID: "downloads_waiting_for_room", Severity: apiserver.HealthWarning,
			Message: fmt.Sprintf("%d %s waiting because no root folder of %s library can take %s: add one, free space or bring it online; %s imported then.",
				noRoom, plural(noRoom, "download is", "downloads are"), plural(noRoom, "its", "their"), plural(noRoom, "it", "them"), plural(noRoom, "it is", "they are")),
			Link: "/storage/folders",
		})
	}
	return checks
}

// vanishedHeld names each root whose last full scan found too many files gone to mark them missing on its own.
func (a SystemHealth) vanishedHeld(ctx context.Context, snapshot *settings.Snapshot) []apiserver.HealthCheck {
	if a.Vanished == nil {
		return nil
	}
	held, err := a.Vanished.Held(ctx)
	if err != nil {
		return nil
	}
	var checks []apiserver.HealthCheck
	for _, root := range snapshot.RootFolders() {
		count, found := held[root.ID]
		if !found {
			continue
		}
		checks = append(checks, apiserver.HealthCheck{
			ID: fmt.Sprintf("vanished_held_%d", root.ID), Severity: apiserver.HealthWarning,
			Message: fmt.Sprintf("The last full scan of %s found %d %s gone. Nothing is marked missing or downloaded "+
				"again until you look: if the disk is back, run a full scan; if you deleted them, accept it under Root folders.",
				root.Path, count, plural(int(count), "file", "files")),
			Link: "/storage/folders",
		})
	}
	return checks
}

func plural(count int, one, many string) string {
	if count == 1 {
		return one
	}
	return many
}

// pausedForRoom names each library whose automatic downloads stop for want of free space (ADR-12).
func pausedForRoom(snapshot *settings.Snapshot) []apiserver.HealthCheck {
	var checks []apiserver.HealthCheck
	for _, category := range snapshot.Categories() {
		if room, measured := snapshot.AcquisitionHeadroom(category.ID); !measured || room > 0 {
			continue
		}
		free, reserve := roomiestRoot(snapshot.RootFoldersForCategory(category.ID))
		// No link: the fix is free disk space, and the reserve's page is advanced (2026-09-29 tier rule).
		checks = append(checks, paused(fmt.Sprintf("no_room_%d", category.ID), "Automatic downloads for "+category.Name+" are",
			fmt.Sprintf("its root folder with the most room has %s free, and keeps %s in reserve", gigabytes(free), gigabytes(reserve)),
			"They resume when a root folder has more free than its reserve: free up space, or lower the reserve under "+
				"Storage → Root folders. Your own grabs still go.", ""))
	}
	return checks
}

// roomiestRoot is the measured free space and reserve of the root nearest to having room.
func roomiestRoot(folders []settings.RootFolder) (free, reserve int64) {
	best := int64(math.MinInt64)
	for _, folder := range folders {
		if folder.FreeBytes != nil && folder.Online && folder.Writable && !folder.ReadOnly && *folder.FreeBytes-folder.ReserveBytes() > best {
			best, free, reserve = *folder.FreeBytes-folder.ReserveBytes(), *folder.FreeBytes, folder.ReserveBytes()
		}
	}
	return free, reserve
}

func gigabytes(bytes int64) string { return fmt.Sprintf("%.1f GB", float64(bytes)/1e9) }

func anyEnabledIndexer(indexers []settings.Indexer) bool {
	for _, indexer := range indexers {
		if indexer.Enabled {
			return true
		}
	}
	return false
}

// disabledClientChecks names each switched-off download client that still holds running downloads: they are polled
// to their end, but nothing new is sent to it.
func disabledClientChecks(downloaders []settings.Downloader, active []library.Acquisition) []apiserver.HealthCheck {
	held := map[int64]int{}
	for _, acquisition := range active {
		held[acquisition.DownloaderID]++
	}
	var checks []apiserver.HealthCheck
	for _, downloader := range downloaders {
		if downloader.Enabled || held[downloader.ID] == 0 {
			continue
		}
		count := held[downloader.ID]
		checks = append(checks, apiserver.HealthCheck{
			ID: fmt.Sprintf("disabled_client_holding_%d", downloader.ID), Severity: apiserver.HealthWarning,
			Message: fmt.Sprintf("Download client %s is switched off but still holds %d %s: they are followed to their end, and nothing new is sent to it.",
				downloader.Name, count, plural(count, "download", "downloads")),
			Link: "/connections/downloaders",
		})
	}
	return checks
}

// clientAskWait bounds how long the health answer waits on the download clients.
const clientAskWait = 5 * time.Second

// pausedClients names each download client paused as a whole while it holds running downloads; the clients are only
// asked when something is running.
func (a SystemHealth) pausedClients(ctx context.Context, active []library.Acquisition) []apiserver.HealthCheck {
	if a.ClientQueues == nil || len(active) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, clientAskWait)
	defer cancel()
	statuses, err := a.ClientQueues(ctx)
	if err != nil {
		return nil
	}
	return pausedClientChecks(statuses, active)
}

func pausedClientChecks(statuses []poll.ClientStatus, active []library.Acquisition) []apiserver.HealthCheck {
	held := map[int64]int{}
	for _, acquisition := range active {
		held[acquisition.DownloaderID]++
	}
	var checks []apiserver.HealthCheck
	for _, client := range statuses {
		count := held[client.ID]
		if client.Disabled || client.Err != nil || !client.Status.Paused || count == 0 {
			continue
		}
		checks = append(checks, apiserver.HealthCheck{
			ID: fmt.Sprintf("paused_client_%d", client.ID), Severity: apiserver.HealthWarning,
			Message: fmt.Sprintf("Download client %s is paused, so %d %s waiting in it: resume it there.",
				client.Name, count, plural(count, "download is", "downloads are")),
			Link: "/activity/queue", Dismissible: true,
		})
	}
	return checks
}

func anyEnabledDownloader(downloaders []settings.Downloader) bool {
	for _, downloader := range downloaders {
		if downloader.Enabled {
			return true
		}
	}
	return false
}

// pausedProviders names each provider the breaker has stopped asking, and says when its key was refused. An indexer or
// download client is named by its own connection, linked to its screen.
func (a SystemHealth) pausedProviders(ctx context.Context) []apiserver.HealthCheck {
	if a.Paused == nil {
		return nil
	}
	var checks []apiserver.HealthCheck
	for _, open := range a.Paused() {
		name, link := a.pausedConnection(ctx, open.Provider)
		if name == "" {
			continue
		}
		retryAt := open.RetryAt
		reason := fmt.Sprintf("it failed %d times in a row", open.ConsecutiveFailures)
		if open.KeyRejected {
			reason = "its key was rejected, so check it"
		}
		checks = append(checks, apiserver.HealthCheck{
			ID: "provider_paused_" + open.Provider, Severity: apiserver.HealthWarning,
			Message: fmt.Sprintf("%s is paused: %s.", name, reason),
			Link:    link,
			Until:   &retryAt, Dismissible: true,
		})
	}
	return checks
}

// pausedConnection is a paused indexer's or download client's display name and the screen that fixes it; empty for a metadata
// provider, a user's own *Arr or other service, which have screens of their own.
func (a SystemHealth) pausedConnection(ctx context.Context, provider string) (name, link string) {
	kind, idText, connection := strings.Cut(provider, ":")
	if !connection {
		// A paused metadata provider recovers on its own and the metadata settings already show it.
		return "", ""
	}
	id, err := strconv.ParseInt(idText, 10, 64)
	if err != nil {
		return "", ""
	}
	switch kind {
	case "indexer":
		indexers, err := a.Cache.Indexers(ctx)
		if err != nil {
			return "", ""
		}
		for _, indexer := range indexers {
			if indexer.ID == id {
				return "Indexer " + indexer.Name, "/connections/indexers"
			}
		}
	case "downloader":
		downloaders, err := a.Cache.Downloaders(ctx)
		if err != nil {
			return "", ""
		}
		for _, downloader := range downloaders {
			if downloader.ID == id {
				return "Download client " + downloader.Name, "/connections/downloaders"
			}
		}
	}
	return "", ""
}

// searchingOffWithConnections says a client and an indexer are ready while the search task is switched off.
func (a SystemHealth) searchingOffWithConnections(indexers []settings.Indexer, downloaders []settings.Downloader) bool {
	snapshot := a.Cache.Snapshot()
	// A companion or observing instance does not search by design.
	if snapshot.ScheduleEnabled("hunt") || snapshot.SolarrMode().SearchesStopped() {
		return false
	}
	return anyEnabledIndexer(indexers) && anyEnabledDownloader(downloaders)
}
