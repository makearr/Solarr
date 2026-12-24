package monitoring

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/download"
	"github.com/makearr/Solarr/internal/acquiring/poll"
	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/recovery"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

func TestSystemHealth_CountsOnlyDownloadsHeldForAPerson(t *testing.T) {
	checks := waitingForReview([]library.Acquisition{
		{State: poll.StateImporting, LastError: poll.WaitingForReview},
		{State: poll.StateImporting, LastError: poll.WaitingForReview},
		{State: poll.StateImporting},
		{State: poll.StateDownloading, LastError: poll.WaitingForReview},
	})
	if len(checks) != 1 || !strings.HasPrefix(checks[0].Message, "2 downloads are waiting") || checks[0].Link != "/storage/import" {
		t.Fatalf("checks = %+v, want one warning for 2 downloads linking to the Import page", checks)
	}
	room := waitingForReview([]library.Acquisition{{State: poll.StateImporting, LastError: poll.WaitingForRoom}})
	if len(room) != 1 || room[0].ID != "downloads_waiting_for_room" || room[0].Link != "/storage/folders" {
		t.Errorf("checks = %+v, want one warning for a download waiting for room, linking to the folders", room)
	}
	if none := waitingForReview([]library.Acquisition{{State: poll.StateImporting}}); len(none) != 0 {
		t.Errorf("checks = %+v, want none", none)
	}
}

// A download kept DOWNLOADING with the client's own complaint is named; a waiting-for-review leftover is not (TRACK-10).
func TestSystemHealth_NamesDownloadsWhoseClientCannotUseItsFiles(t *testing.T) {
	checks := waitingForReview([]library.Acquisition{
		{State: poll.StateDownloading, LastError: "qBittorrent reports missingFiles"},
		{State: poll.StateDownloading, LastError: "Deluge reports No space left"},
		{State: poll.StateDownloading},
		{State: poll.StateDownloading, LastError: poll.WaitingForReview},
	})
	if len(checks) != 1 || checks[0].ID != "downloads_client_cannot_write" || !strings.HasPrefix(checks[0].Message, "2 downloads are waiting") {
		t.Fatalf("checks = %+v, want one warning for 2 downloads", checks)
	}
}

func TestSystemHealth_HidesAPausedMetadataProviderAndSkipsAnUnknownConnection(t *testing.T) {
	retry := time.Date(2026, 11, 3, 12, 0, 0, 0, time.UTC)
	health := SystemHealth{Paused: func() []httpx.BreakerSnapshot {
		return []httpx.BreakerSnapshot{
			{Provider: "tmdb", RetryAt: retry, KeyRejected: true},
			{Provider: "indexer:abc", RetryAt: retry},
			{Provider: "arr:3", RetryAt: retry},
		}
	}}
	if checks := health.pausedProviders(t.Context()); len(checks) != 0 {
		t.Fatalf("checks = %+v, want none", checks)
	}
}

type fakeTool struct{ err error }

func (f fakeTool) Available(context.Context) error { return f.err }

type fakeRuns []jobs.ScheduleRun

func (f fakeRuns) List(context.Context) ([]jobs.ScheduleRun, error) { return f, nil }

func TestSystemHealth_MissingMediaToolIsAnErrorAndRunnableToolsSayNothing(t *testing.T) {
	missing := SystemHealth{Media: fakeTool{err: errors.New("ffprobe not found")}}.missingMediaTools(t.Context())
	want := []apiserver.HealthCheck{{
		ID: "media_tools_missing", Severity: apiserver.HealthError,
		Message: "Solarr cannot run the tools that read media files, so nothing can be scanned or imported: ffprobe not found",
	}}
	if !reflect.DeepEqual(missing, want) {
		t.Fatalf("checks = %+v, want %+v", missing, want)
	}
	if none := (SystemHealth{Media: fakeTool{}}).missingMediaTools(t.Context()); len(none) != 0 {
		t.Fatalf("checks = %+v, want none", none)
	}
}

func TestSystemHealth_NamesEachTaskWhoseLastRunFailed(t *testing.T) {
	health := SystemHealth{
		Tasks: func() []jobs.Task {
			return []jobs.Task{{Key: "hunt", Name: "Search"}, {Key: "rss", Name: "Feeds"}, {Key: "backup", Name: "Backup"}}
		},
		TaskRuns: fakeRuns{
			{TaskKey: "hunt", LastOutcome: "error", LastError: "queue is full"},
			{TaskKey: "rss", LastOutcome: "enqueued"},
			{TaskKey: "backup", LastOutcome: "error"},
		},
	}
	want := []apiserver.HealthCheck{
		{ID: "task_failing_hunt", Severity: apiserver.HealthWarning, Message: `The scheduled task "Search" failed on its last run: queue is full.`, Link: "/settings/scheduler"},
		{ID: "task_failing_backup", Severity: apiserver.HealthWarning, Message: `The scheduled task "Backup" failed on its last run.`, Link: "/settings/scheduler"},
	}
	if got := health.failingTasks(t.Context()); !reflect.DeepEqual(got, want) {
		t.Fatalf("checks = %+v, want %+v", got, want)
	}
}

type fakeBackups []apiserver.BackupFileRow

func (f fakeBackups) List(context.Context) ([]apiserver.BackupFileRow, error) { return f, nil }

func TestSystemHealth_StaleBackupWarnsPastTwoGapsAndIgnoresPreMigrationCopies(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	week := 7 * 24 * time.Hour
	health := func(rows ...apiserver.BackupFileRow) SystemHealth {
		return SystemHealth{
			Backups: fakeBackups(rows), BackupInterval: func(time.Time) time.Duration { return week },
			Now: func() time.Time { return now },
		}
	}
	old := apiserver.BackupFileRow{TakenAt: now.Add(-15 * 24 * time.Hour)}
	recentPre := apiserver.BackupFileRow{TakenAt: now.Add(-time.Hour), PreMigration: true}
	want := []apiserver.HealthCheck{{
		ID: "backup_stale", Severity: apiserver.HealthWarning,
		Message: "The newest backup is 15 days old, older than two scheduled backups.", Link: "/settings/backups",
	}}
	if got := health(old, recentPre).staleBackup(t.Context()); !reflect.DeepEqual(got, want) {
		t.Fatalf("checks = %+v, want %+v", got, want)
	}
	if got := health(apiserver.BackupFileRow{TakenAt: now.Add(-13 * 24 * time.Hour)}).staleBackup(t.Context()); len(got) != 0 {
		t.Fatalf("checks = %+v, want none", got)
	}
	if got := health().staleBackup(t.Context()); len(got) != 0 {
		t.Fatalf("no backup yet: checks = %+v, want none", got)
	}
}

func TestUnreadableIndexers_NameEachEnabledIndexerWithoutCapabilities(t *testing.T) {
	checks := unreadableIndexers([]settings.Indexer{
		{ID: 1, Name: "Read", Enabled: true, CategoriesJSON: "{}"},
		{ID: 2, Name: "Dead", Enabled: true},
		{ID: 3, Name: "Off", Enabled: false},
	})
	if len(checks) != 1 || checks[0].ID != "indexer_unreadable_2" || !strings.Contains(checks[0].Message, "Dead") {
		t.Errorf("checks = %+v, want one for the enabled indexer without capabilities", checks)
	}
}

func TestUnreadableFiles_ReportsTheCountOnlyWhenThereAreSome(t *testing.T) {
	count := int64(0)
	health := SystemHealth{ProbeFailures: func(context.Context) (int64, error) { return count, nil }}
	if checks := health.unreadableFiles(t.Context()); len(checks) != 0 {
		t.Errorf("no failures: %+v, want none", checks)
	}
	count = 3
	checks := health.unreadableFiles(t.Context())
	if len(checks) != 1 || checks[0].ID != "unreadable_files" || !strings.Contains(checks[0].Message, "3 media files") {
		t.Errorf("checks = %+v, want one naming 3 files", checks)
	}
}

func TestSystemHealth_NamesASettingLibraryRowsStillPointAt(t *testing.T) {
	health := SystemHealth{Dangling: func(context.Context) ([]recovery.OrphanedReference, error) {
		return []recovery.OrphanedReference{{Table: "desired_profile_override", Column: "profile_id", ID: 7, Rows: 12}}, nil
	}}
	want := []apiserver.HealthCheck{{
		ID: "dangling_profile_id_7", Severity: apiserver.HealthWarning,
		Message: "12 rows of desired_profile_override name profile 7, which no longer exists.",
	}}
	if got := health.danglingReferences(t.Context()); !reflect.DeepEqual(got, want) {
		t.Fatalf("checks = %+v, want %+v", got, want)
	}
	if none := (SystemHealth{}).danglingReferences(t.Context()); len(none) != 0 {
		t.Fatalf("checks = %+v, want none", none)
	}
}

func TestSystemHealth_NamesAWatchedDownloadFolderItCannotRead(t *testing.T) {
	health := SystemHealth{
		Folders: func(context.Context) ([]settings.DownloadFolder, error) {
			return []settings.DownloadFolder{
				{ID: 1, Path: "/data/finished", Watch: true},
				{ID: 2, Path: "/data/readable", Watch: true},
				{ID: 3, Path: "/data/unwatched", Watch: false},
			}, nil
		},
		ReadDir: func(path string) error {
			if path == "/data/readable" {
				return nil
			}
			return errors.New("no such file or directory")
		},
	}
	want := []apiserver.HealthCheck{{
		ID: "download_folder_unreadable_1", Severity: apiserver.HealthError,
		Message: "Solarr cannot read /data/finished, where finished downloads are expected: mount it into the container or set the remote and local path of the download client.",
		Link:    "/storage/downloads",
	}}
	if got := health.unreadableFinishedFolders(t.Context()); !reflect.DeepEqual(got, want) {
		t.Fatalf("checks = %+v, want %+v", got, want)
	}
}

func TestSystemHealth_CountsFollowsThatHaveNoLibrary(t *testing.T) {
	health := SystemHealth{FollowsWithoutLibrary: func(context.Context) (int64, error) { return 3, nil }}
	want := []apiserver.HealthCheck{{
		ID: "follows_without_library", Severity: apiserver.HealthWarning,
		Message: "3 follows have no library, so the daily check skips them. Open one and choose where its releases go.",
	}}
	if got := health.followsWithoutLibrary(t.Context()); !reflect.DeepEqual(got, want) {
		t.Fatalf("checks = %+v, want %+v", got, want)
	}
	none := SystemHealth{FollowsWithoutLibrary: func(context.Context) (int64, error) { return 0, nil }}
	if got := none.followsWithoutLibrary(t.Context()); len(got) != 0 {
		t.Fatalf("checks = %+v, want none", got)
	}
}

// A switched-off client is named while it still holds running downloads, and not otherwise.
func TestDisabledClientChecks_NameASwitchedOffClientStillHoldingDownloads(t *testing.T) {
	downloaders := []settings.Downloader{{ID: 3, Name: "Box", Enabled: false}, {ID: 4, Name: "Idle", Enabled: false}, {ID: 5, Name: "Live", Enabled: true}}
	active := []library.Acquisition{{DownloaderID: 3}, {DownloaderID: 3}, {DownloaderID: 5}}
	checks := disabledClientChecks(downloaders, active)
	if len(checks) != 1 || checks[0].ID != "disabled_client_holding_3" || !strings.Contains(checks[0].Message, "Box is switched off but still holds 2 downloads") {
		t.Fatalf("checks = %+v, want one warning for client 3 holding 2 downloads", checks)
	}
}

type healthModule struct{ key media.Key }

func (m healthModule) Descriptor() media.Descriptor { return media.Descriptor{Key: m.key} }

// A module capability that panicked shows on the health page with its cause and goes when it runs well again.
func TestSystemHealth_AModuleCapabilityThatPanickedShowsWithItsCauseAndClearsOnSuccess(t *testing.T) {
	registry, err := media.NewRegistry(healthModule{key: "tv"})
	if err != nil {
		t.Fatal(err)
	}
	registry.TrackHealth(clock.NewFakeAtEpoch())
	func() {
		defer func() { _ = recover() }()
		_ = registry.Observe("tv", "refresh", func() error { panic("bad season index") })
	}()
	checks := (SystemHealth{Registry: registry}).mediaChecks(nil)
	if len(checks) != 1 || checks[0].ID != "module_unhealthy_tv_refresh" || checks[0].Severity != apiserver.HealthError ||
		!strings.Contains(checks[0].Message, "bad season index") {
		t.Fatalf("checks = %+v, want one error naming the cause", checks)
	}
	_ = registry.Observe("tv", "refresh", func() error { return nil })
	if again := (SystemHealth{Registry: registry}).mediaChecks(nil); len(again) != 0 {
		t.Errorf("after a success the checks are %+v, want none", again)
	}
}

// A client paused as a whole is named while downloads wait in it, and not when idle, switched off, running or unreadable.
func TestPausedClientChecks_NameAPausedClientWithWaitingDownloads(t *testing.T) {
	paused := download.QueueStatus{Paused: true}
	statuses := []poll.ClientStatus{
		{ID: 1, Name: "Box", Status: paused}, {ID: 2, Name: "Idle", Status: paused}, {ID: 3, Name: "Off", Disabled: true, Status: paused},
		{ID: 4, Name: "Live"}, {ID: 5, Name: "Gone", Status: paused, Err: errors.New("no answer")},
	}
	active := []library.Acquisition{{DownloaderID: 1}, {DownloaderID: 1}, {DownloaderID: 3}, {DownloaderID: 4}, {DownloaderID: 5}}
	checks := pausedClientChecks(statuses, active)
	if len(checks) != 1 || checks[0].ID != "paused_client_1" || !strings.Contains(checks[0].Message, "Box is paused, so 2 downloads are waiting") {
		t.Fatalf("checks = %+v, want one warning for client 1 with 2 downloads", checks)
	}
}

func TestSystemHealth_AsksTheDownloadClientsOnlyWhileSomethingDownloads(t *testing.T) {
	asked := 0
	health := SystemHealth{ClientQueues: func(context.Context) ([]poll.ClientStatus, error) {
		asked++
		return []poll.ClientStatus{{ID: 1, Name: "Box", Status: download.QueueStatus{Paused: true}}}, nil
	}}
	if got := health.pausedClients(t.Context(), nil); len(got) != 0 || asked != 0 {
		t.Fatalf("checks = %+v after %d asks, want none and no ask with nothing running", got, asked)
	}
	if got := health.pausedClients(t.Context(), []library.Acquisition{{DownloaderID: 1}}); len(got) != 1 || asked != 1 {
		t.Fatalf("checks = %+v after %d asks, want one", got, asked)
	}
}

func TestSystemHealth_ADamagedBackupStaysUntilALaterOnePasses(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	sound := apiserver.BackupFileRow{Name: "solarr-backup.x.tar.zst", TakenAt: now.Add(-2 * time.Hour)}
	damaged := apiserver.BackupFileRow{Name: "library.db.rotation.x.damaged", TakenAt: now.Add(-time.Hour)}
	health := func(rows ...apiserver.BackupFileRow) SystemHealth { return SystemHealth{Backups: fakeBackups(rows)} }
	want := []apiserver.HealthCheck{{
		ID: "backup_damaged", Severity: apiserver.HealthError,
		Message: "A backup found damage and is kept as library.db.rotation.x.damaged in the backup folder; the older backups are kept too. Restart Solarr to have the database checked and, if it is damaged, restored.",
		Link:    "/settings/backups",
	}}
	if got := health(sound, damaged).damagedBackup(t.Context()); !reflect.DeepEqual(got, want) {
		t.Fatalf("checks = %+v, want %+v", got, want)
	}
	later := apiserver.BackupFileRow{Name: "solarr-backup.y.tar.zst", TakenAt: now}
	if got := health(sound, damaged, later).damagedBackup(t.Context()); got != nil {
		t.Fatalf("after a sound backup: checks = %+v", got)
	}
	// A damaged copy is no recent backup either.
	stale := health(apiserver.BackupFileRow{TakenAt: now.Add(-30 * 24 * time.Hour)}, damaged)
	stale.BackupInterval, stale.Now = func(time.Time) time.Duration { return 7 * 24 * time.Hour }, func() time.Time { return now }
	if got := stale.staleBackup(t.Context()); len(got) != 1 {
		t.Fatalf("stale checks = %+v", got)
	}
}
