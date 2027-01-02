// Package app is the server process: startup order, job wiring and shutdown (architecture section 15).
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/makearr/Solarr/cmd/solarr/adapters/acquire"
	"github.com/makearr/Solarr/cmd/solarr/adapters/arrlink"
	"github.com/makearr/Solarr/cmd/solarr/adapters/connect"
	"github.com/makearr/Solarr/cmd/solarr/adapters/monitoring"
	"github.com/makearr/Solarr/cmd/solarr/adapters/persons"
	"github.com/makearr/Solarr/cmd/solarr/adapters/review"
	"github.com/makearr/Solarr/cmd/solarr/adapters/settingsview"
	"github.com/makearr/Solarr/cmd/solarr/adapters/storage"
	"github.com/makearr/Solarr/cmd/solarr/adapters/workcatalog"
	"github.com/makearr/Solarr/internal/acquiring/download"
	"github.com/makearr/Solarr/internal/acquiring/indexer/spec"
	"github.com/makearr/Solarr/internal/acquiring/plan"
	"github.com/makearr/Solarr/internal/acquiring/poll"
	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/api/auth"
	"github.com/makearr/Solarr/internal/api/health"
	"github.com/makearr/Solarr/internal/api/webui"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/recovery"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/statistics"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/identify/score"
	"github.com/makearr/Solarr/internal/importing/importjob"
	"github.com/makearr/Solarr/internal/importing/journal"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/jobs/cachebudget"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/acoustid"
	"github.com/makearr/Solarr/internal/metadata/anilist"
	"github.com/makearr/Solarr/internal/metadata/imdbdata"
	"github.com/makearr/Solarr/internal/metadata/skyhook"
	"github.com/makearr/Solarr/internal/metadata/thexem"
	"github.com/makearr/Solarr/internal/metadata/tmdb"
	"github.com/makearr/Solarr/internal/metadata/tvdb"
	"github.com/makearr/Solarr/internal/metadata/tvmaze"
	"github.com/makearr/Solarr/internal/metadata/wikidata"
	"github.com/makearr/Solarr/internal/moving/drainjob"
	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/nodes/hub"
	"github.com/makearr/Solarr/internal/platform/artwork"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/config"
	"github.com/makearr/Solarr/internal/platform/disklatency"
	"github.com/makearr/Solarr/internal/platform/egress"
	"github.com/makearr/Solarr/internal/platform/events"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/hitcount"
	"github.com/makearr/Solarr/internal/platform/httpx"
	"github.com/makearr/Solarr/internal/platform/keyedlock"
	"github.com/makearr/Solarr/internal/platform/logbuffer"
	"github.com/makearr/Solarr/internal/platform/logthrottle"
	"github.com/makearr/Solarr/internal/platform/measure"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/platform/privilege"
	"github.com/makearr/Solarr/internal/platform/procstat"
	"github.com/makearr/Solarr/internal/platform/remoteimage"
	"github.com/makearr/Solarr/internal/platform/secrets"
	"github.com/makearr/Solarr/internal/platform/transcode"
	"github.com/makearr/Solarr/internal/providerdef"
	"github.com/makearr/Solarr/internal/scanning/probe"
	"github.com/makearr/Solarr/internal/scanning/scan"
	"github.com/makearr/Solarr/internal/scanning/watch"
	"github.com/makearr/Solarr/internal/service/federation"
	"github.com/makearr/Solarr/internal/service/librarycheck"
	"github.com/makearr/Solarr/internal/service/subtitles"
	"github.com/makearr/Solarr/internal/service/transcoder"
	"github.com/makearr/Solarr/migrations"
)

// Build is the version metadata main injects at link time (documentation/contributing/versioning.md).
type Build struct {
	Version, Milestone, Commit, BuildDate, SourceURL, License string
}

// process is everything the server owns, so shutdown has one place to look.
type process struct {
	// webRestored are the databases a restore from the web interface swapped in at this start.
	webRestored []store.RecoveryReport
	restore     restoreState
	// timings records how long Solarr's own disk calls and requests take.
	timings *timings
	// usage is the last few minutes of this process and of each node, never written down.
	usage  procstat.History
	health healthWatch
	// sendLocks makes a release go to a download client once per item at a time, across every media type's dispatch.
	sendLocks keyedlock.Locks
	// placings is the one journal of files being placed, shared by the import job and every placing by hand.
	placings *journal.Journal
	// resolverLocks makes one new title resolve once at a time per media type across scan, import and watch.
	resolverLocks   map[string]*keyedlock.Locks
	resolverLocksMu sync.Mutex
	// searches is shared so a silent source is asked once; resolverLocksMu guards it.
	searches sharedSearches
	// hunt is the search hunt, kept for the budget view.
	hunt *plan.HuntJob
	// backfill paces every background picture fill together; see backfillImages.
	backfill     *remoteimage.Backfill
	backfillOnce sync.Once
	// blackholes keeps what blackhole downloads measured, because every poll builds its clients anew.
	blackholes connect.BlackholeMemo
	// peers is how fast Soulseek peers ran, learnt by the slskd client and read by its search.
	peers download.PeerSpeeds
	// transports keeps the sockets of each download client and indexer between the calls that rebuild their clients.
	transports httpx.Transports
	// extraMedia are media types a test registers beside the built-in ones (revision 2's R1.9 proof).
	extraMedia []media.Module
	build      Build
	config     config.Config
	// env is the environment the config was loaded with, including values read from SOLARR_*_FILE.
	env    config.Lookup
	fsys   fsx.FS
	logger *slog.Logger
	// wall is the clock the retry task and the database sync read; nil means the system clock.
	wall clock.Clock
	// logRing is the in-memory buffer the Logs screen reads (revision 7.16).
	logRing  *logbuffer.Ring
	settings *store.Store
	// metadataLookups and imageLookups count the provider response cache and the picture cache for the Cache page.
	metadataLookups, imageLookups hitcount.Counter
	jobs                          *store.Store
	library                       *store.Store
	metadata                      *store.Store
	// statistics is what was seen and done; library.db is correct with it empty (D7).
	statistics *store.Store
	// memory is the cache and databases kept in RAM, when config.yml asks for it.
	memory *memoryCopy
	// background ends when the process starts to shut down.
	background context.Context
	// requestStop ends the process the way a SIGTERM does.
	requestStop func()
	// configPath is where config.yml lives, for the write-back ADR-58's
	// revised precedence needs (2026-09-12): config.yml now outranks
	// settings.db, so the Network screen has to be able to update it.
	configPath string
	queue      *jobs.Queue
	// running is every job the executor works on now, for the status bar.
	running     *jobs.Running
	jobRegistry *jobs.Registry
	// definitions is the catalog of provider definition files in force; Reload swaps it whole.
	definitions *providerdef.Holder
	// records are the active definition-file metadata providers.
	records recordProviders
	// backupStaging is held while the backup folder's staging folder is in use.
	backupStaging sync.Mutex
	// definitionReload makes one reload of the definitions finish before the next starts.
	definitionReload sync.Mutex
	// definitionReports are what the last reload found wrong with each custom file.
	definitionReports loadReports
	// mirroring is the goroutine writing the built-in mirror; close waits for it so nothing writes under a removed folder.
	mirroring sync.WaitGroup
	// definitionStateCache is the stored state of every definition, read once a reload so list endpoints do not query per row.
	definitionStateCache atomic.Pointer[map[providerdef.Kind]map[string]providerdef.State]
	// specs is the set of indexer site specs in force: the embedded ones and the approved custom ones.
	specs *spec.Library
	// indexerCaps is what each indexer's music search accepts, fetched once a day.
	indexerCaps *indexerCapsCache
	// indexerPacing is how fast each indexer is asked, from its stated limit and the limit hits seen.
	indexerPacing *indexerPacing
	// indexerJars are the cookies of each indexer's sign-in, by id.
	indexerJars sync.Map
	cache       *settings.Cache
	subtitles   *subtitles.Fetcher
	// tool runs the external media tools (ADR-30); one for the process.
	tool mediatool.Tool
	// broker hands file work to the nodes; nil until the settings are read.
	broker *nodes.Broker
	// hub is what the worker nodes talk to.
	hub *hub.Hub
	// tools are the tool versions nodes are held to, asked once.
	toolsOnce sync.Once
	tools     map[string]string
	// federation is this instance's side of its pairings; nil until startServer builds it.
	federation *federation.Service
	// peerAsked is, per linked pair, the last lacking item the peer was asked about again.
	peerAsked   sync.Map
	peerNotices peerNotices
	// sweeping is which node walks which root folder.
	sweeping sync.Map
	// transcoder converts files for the built-in player; detection runs at start.
	transcoder *transcode.Service
	// pipeline is the conversion pipeline, built on first use.
	pipeline      *transcoder.Service
	transcodeOnce sync.Once
	// media is every media type compiled in; core asks it instead of naming one.
	media *media.Registry
	// recovered are the metadata providers back from an outage, waiting for the task that retries their files.
	recoveredMu sync.Mutex
	// peerSettling keeps the two settlers of fetched files, the import's end and the sweep, one at a time.
	peerSettling sync.Mutex
	// coldKept holds, per link, why the last pass of cold storage left files here.
	coldKept sync.Map
	// coldStandIn takes the paired instance's place in a test of cold storage.
	coldStandIn     coldRemote
	recovered       map[string]bool
	lastOutageRetry map[string]time.Time
	bus             *events.Bus
	dispatcher      *jobs.Dispatcher
	server          *apiserver.Server
	timezone        string
	// defaultQualityProfileID is ensureDefaultQualityProfile's fallback,
	// used when a category has none of its own configured (todo 4.4).
	defaultQualityProfileID int64
	// taskRegistry is ADR-59's registry of periodic actions; taskRunners holds one live runner per task by Key so Run now reaches the runner owning that task's mutex (todo 4.19).
	taskRegistry   *jobs.TaskRegistry
	scheduleStates *jobs.ScheduleStates
	taskRunners    map[string]*jobs.TaskRunner
	pauses         *jobs.Pauses
	// restoredUntracked are the downloads a restore found in a client that no record references, imported once the queue runs.
	restoredUntracked []recovery.UntrackedDownload
	// restoredUnreached are the clients the restore could not ask, asked again by a registered retry.
	restoredUnreached []int64
	// settingsRegistry is ADR-26's own registry of every scalar setting
	// (todo 4.14), built once alongside cache -- write paths refuse a key
	// this does not know about (settings.ErrSettingNotRegistered).
	settingsRegistry *settings.Registry
	// cacheSweep is ADR-60's own measure/enforce/clear (todo 4.19), built once
	// in registerCacheJob and reused by the API adapter in startServer.
	cacheSweep *cachebudget.Sweep
	// disks is the detected disk layout and its latency readings, shared by the job gate and the Disk page.
	disks *monitoring.DiskManager
	// watch keeps the inotify watches on the library folders; nil when watching is off.
	watch *watch.Service
	// taskHours keeps how long each kind of job ran in each hour, for the scheduler's heatmap.
	taskHours *statistics.TaskHours
	// metrics keeps the measured figures minute by minute; runs counts the jobs that finished since the last minute.
	metrics *statistics.Metrics
	runs    runCounts
	// probeJob is the one sweep that reads file details and makes video pictures.
	probeJob *probe.Job
	// checks is the one library check engine, shared by the probe sweep, its jobs and the findings API.
	checks *librarycheck.Engine
	// scanStarted is true once the first scheduled scan after start has been asked for.
	scanStarted atomic.Bool
	diskTurns   *diskTurns
	// effectivePort is ADR-58's own resolution, computed once here and shown
	// by the Network screen as "in effect" -- a port change needs a restart.
	effectivePort int
	// outboundOnce builds the one rate-limit registry and breaker every client draws on (ADR-13).
	outboundOnce   sync.Once
	outboundShared outbound

	// acoustIDOnce builds acoustIDShared once, for the same reason: scan and
	// import must share AcoustID's own 3 req/s bucket, not take one each.
	acoustIDOnce   sync.Once
	acoustIDShared acoustid.Client
	// localOnce builds the asker of the media servers used as metadata once.
	localOnce   sync.Once
	localShared *localAsker
	typeServices
	// wikidataOnce builds the one cache of what Wikidata says of works, shared by TV and movies.
	wikidataOnce   sync.Once
	wikidataShared *wikidata.Cached
	// The shared clients behind tvShared, for the provider test and the people pages.
	skyhookShared skyhook.Client
	tvmazeShared  tvmaze.Client
	tmdbShared    tmdb.Client
	tvdbShared    tvdb.Client
	anilistShared anilist.Client
	xemShared     thexem.Client
	imdbShared    *imdbdata.Client
}

// Serve is the startup sequence of architecture section 15.1, in order.
// Refusing to start is preferred over starting with silent data loss.
func Serve(ctx context.Context, configPath string, out io.Writer, build Build) error {
	guard := &libraryGuard{}
	measured := &timings{rec: measure.New(clock.NewSystem())}
	fsys := fsx.FS(fsx.NewMetered(fsx.NewGuarded(fsx.NewOS(), guard.deny), clock.NewSystem(), measured))

	// A node has no database and no web interface, so it is told apart before any of that is read.
	if config.RoleFrom(os.LookupEnv) == config.RoleNode {
		return serveNode(ctx, configPath, out, build)
	}

	// Before anything logs a timestamp or reads a directory.
	timezone := privilege.ApplyTimezone(os.LookupEnv, out)

	identity, err := privilege.Resolve(os.LookupEnv)
	if err != nil {
		return err
	}
	privilege.WarnIfUnapplicable(identity, out)

	loaded, err := loadOrCreateConfig(fsys, configPath, out)
	if err != nil {
		return err
	}
	env, err := config.OSEnv(fsys)
	if err != nil {
		return err
	}

	logger, logRing := newLogger(loaded)
	logger.Info("timezone", "tz", timezone)

	// Between loading config and checking directories, both deliberately:
	// documentation/setup/container-runtime.md.
	if _, err := privilege.Apply(fsys, identity, loaded.ManagedDirectories(), logger); err != nil {
		return err
	}

	if err := config.CheckDirectories(fsys, loaded).OrNil(); err != nil {
		return err
	}
	if moved, err := remoteimage.MoveLibraryCovers(fsys, filepath.Join(loaded.Paths.CacheDir, "images"), loaded.Paths.MediaCoverDir); err != nil {
		return fmt.Errorf("move library covers out of the cache: %w", err)
	} else if moved > 0 {
		logger.Info("library covers moved out of the cache", "files", moved)
	}

	// Before anything opens a database or reads the key.
	var restored []store.RecoveryReport
	if restored, loaded, err = applyRestore(fsys, loaded, configPath, clock.NewSystem(), logger); err != nil {
		return err
	}

	running := &process{
		webRestored: restored, wall: clock.NewSystem(), timings: measured, build: build, config: loaded, env: env, fsys: fsys, logger: logger, logRing: logRing,
		timezone: timezone, configPath: configPath, tool: mediatool.New(nil, 0),
		transcoder: transcode.NewService(mediatool.ExecRunner{}, transcode.ExecPiper{Dir: filepath.Join(loaded.Paths.CacheDir, "transcode"), IONice: mediatool.IONice{Class: 2, Level: 0}}, fsys).WithStallWatch(clock.NewSystem(), playbackStallAfter),
	}
	defer running.close()
	running.tool = running.seam().Tool(mediatool.New(nil, 0).WithHardwareDecode(running.frameDecodeArgs))
	if err := running.transcoder.ClearScratch(filepath.Join(loaded.Paths.CacheDir, "transcode")); err != nil {
		logger.Warn("clear the transcode cache", "error", err)
	}

	if err := running.stageMemoryCopies(ctx); err != nil {
		return err
	}
	if err := running.openDatabases(ctx); err != nil {
		return err
	}
	guard.cache.Store(running.cache)
	if err := running.ensureIdentity(ctx); err != nil {
		return err
	}
	running.hub = running.newHub()
	running.broker = running.newBroker()
	if err := running.applyModeEnv(ctx); err != nil {
		return err
	}
	if err := running.applyEnvSettings(ctx); err != nil {
		return err
	}
	if err := running.ensureDefaultQualityProfile(ctx); err != nil {
		return err
	}
	if err := running.ensureSearchingDecision(ctx); err != nil {
		return err
	}
	if err := running.cache.CarryScheduleOver(ctx, clock.NewSystem(), "tv_retry", media.IdentifyRetryKey); err != nil {
		return err
	}
	if abandoned, err := library.NewArrImports(running.library).AbandonRunning(ctx, clock.NewSystem().Now().Unix()); err != nil {
		return err
	} else if abandoned > 0 {
		running.logger.Warn("an import was cut short by the restart and is marked failed", "runs", abandoned)
	}
	if err := running.startJobs(ctx); err != nil {
		return err
	}
	running.seedGenreTrees(ctx)
	running.healBlockedTags(ctx)
	running.readCertificationAges(ctx)
	running.warnDangling(ctx)
	running.pinProfilesOfLibrariesWithoutAList(ctx)
	running.forgetRecordsOfRemovedLists(ctx)
	return running.startServer(ctx)
}

// loadOrCreateConfig writes a default config.yml on a first run, then loads it.
func loadOrCreateConfig(fsys fsx.FS, path string, out io.Writer) (config.Config, error) {
	loaded, err := config.Load(fsys, path)
	if !errors.Is(err, config.ErrNotFound) {
		return loaded, err
	}

	if _, writeErr := fmt.Fprintf(out, "no config.yml at %s; writing the defaults\n", path); writeErr != nil {
		return config.Config{}, writeErr
	}
	env, err := config.OSEnv(fsys)
	if err != nil {
		return config.Config{}, err
	}
	return config.Create(fsys, path, config.GenerateKey, env)
}

// logRingCapacity is how many records the Logs screen can show. Bounded by
// count rather than bytes: a count is what an operator reasons about.
const logRingCapacity = 2000

// logRepeatWindow is how long a keyed warning (an open circuit, a slow write) is logged once.
const logRepeatWindow = time.Minute

// newLogger builds the process logger and the in-memory ring the Logs screen
// reads. The ring wraps the real handler rather than replacing it, so nothing
// stops being written to stdout.
func newLogger(loaded config.Config) (*slog.Logger, *logbuffer.Ring) {
	options := &slog.HandlerOptions{Level: slogLevel(loaded.Logging.Level)}
	var handler slog.Handler = slog.NewJSONHandler(os.Stdout, options)
	if loaded.Logging.Format == config.FormatText {
		handler = slog.NewTextHandler(os.Stdout, options)
	}
	ring := logbuffer.NewRing(handler, logRingCapacity)
	return slog.New(logthrottle.New(ring, clock.NewSystem(), logRepeatWindow)), ring
}

func slogLevel(level config.LogLevel) slog.Level {
	switch level {
	case config.LevelDebug:
		return slog.LevelDebug
	case config.LevelWarn:
		return slog.LevelWarn
	case config.LevelError:
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

func (p *process) openDatabases(ctx context.Context) error {
	wall := clock.NewSystem()
	backupDir := p.config.Paths.BackupDir

	// Section 15.1 step 2: each database is checked before it is used, and a
	// corrupt one is replaced from a backup rather than started from (ADR-15).
	restored := p.webRestored
	for _, target := range []struct {
		profile databaseProfile
		into    **store.Store
		owner   func() (store.Owner, error)
	}{
		{settingsProfile, &p.settings, migrations.Settings},
		{jobsProfile, &p.jobs, migrations.Jobs},
		{libraryProfile, &p.library, migrations.Library},
		{statisticsProfile, &p.statistics, migrations.Statistics},
	} {
		opened, report, err := store.OpenChecked(ctx, wall, p.storeConfig(target.profile),
			store.RecoveryOptions{BackupDir: backupDir})
		// Only the library is salvaged: with no usable backup, what can still be read is worth more than a refused start.
		if errors.Is(err, store.ErrUnrecoverable) && target.profile.name == libraryProfile.name {
			opened, report, err = p.salvageLibrary(ctx, wall, backupDir, err)
		}
		if err != nil {
			return err
		}
		*target.into = opened
		if report.Recovered {
			restored = append(restored, report)
			p.logRestore(report)
		}

		// Migrations back up first and refuse to run without somewhere to back
		// up to (Invariant 7).
		owner, err := target.owner()
		if err != nil {
			return err
		}
		if err := store.Migrate(ctx, opened, backupDir, owner); err != nil {
			return err
		}
	}

	cache, err := settings.NewCache(ctx, p.settings)
	if err != nil {
		return err
	}
	p.cache = cache
	rootPaths := func() []string {
		folders := cache.Snapshot().RootFolders()
		paths := make([]string, len(folders))
		for i, folder := range folders {
			paths[i] = folder.Path
		}
		return paths
	}
	p.timings.roots.Store(&rootPaths)
	p.settingsRegistry = settings.NewDefaultRegistry()
	for _, profile := range cache.Snapshot().QualityProfiles() {
		for _, mistake := range score.ValidateStrict([]byte(profile.RulesJSON)) {
			p.logger.Warn("quality profile has a field that does not do what it says",
				"profile", profile.Name, "path", mistake.Path, "value", mistake.Value, "expected", mistake.Expectation)
		}
	}

	// Equips the cache to seal/open *Arr API keys (todo 4.13) with the key authConfig already decoded for sessions (Invariant 61: validated at startup, so this cannot fail).
	encryptionKey, err := config.DecodeKey(p.config.Security.EncryptionKey)
	if err != nil {
		return err
	}
	cipher, err := secrets.New(encryptionKey)
	if err != nil {
		return err
	}
	cache.EnableSecrets(cipher)
	if err := cache.SealStoredProxyCredentials(ctx, wall); err != nil {
		return err
	}

	// cache/metadata.db (ADR-2) is disposable -- unlike the three above, a
	// corrupt copy is the operator's to delete, not OpenChecked's to restore
	// from a backup that was never rotated for it in the first place.
	metadataStore, err := store.Open(ctx, wall, p.storeConfig(metadataProfile))
	if err != nil {
		return err
	}
	p.metadata = metadataStore
	metadataOwner, err := migrations.Metadata()
	if err != nil {
		return err
	}
	if err := store.Migrate(ctx, metadataStore, backupDir, metadataOwner); err != nil {
		return err
	}
	if classified, err := library.NewPhysical(p.library).ClassifyKinds(ctx); err != nil {
		p.logger.Warn("media objects not all classified yet", slog.Any("error", err))
	} else if classified > 0 {
		p.logger.Info("media objects classified by kind", slog.Int("files", classified))
	}
	if err := library.NewPhysical(p.library).FinishPendingRecounts(ctx); err != nil {
		p.logger.Warn("counts after files went missing not all brought right yet", slog.Any("error", err))
	}

	return p.reconcileRestore(ctx, wall, restored)
}

// salvagedFrom is a report's From for a library rebuilt from its own damaged files instead of a backup.
const salvagedFrom = "salvage"

// salvageLibrary rebuilds a damaged library.db from what can still be read of it; unrecoverable stands when that fails.
func (p *process) salvageLibrary(ctx context.Context, wall clock.Clock, backupDir string, unrecoverable error) (*store.Store, store.RecoveryReport, error) {
	config := p.storeConfig(libraryProfile)
	config.FS, config.Logger = p.fsys, p.logger
	salvaged, err := SalvageLibrary(ctx, wall, config, p.config.Paths.DBDir)
	if err != nil {
		return nil, store.RecoveryReport{}, errors.Join(unrecoverable, err)
	}
	lost, uncounted := salvaged.Lost()
	p.logger.Warn("library database salvaged: no backup could replace the damaged one",
		slog.Int64("rows_lost", lost), slog.Bool("more_lost_uncounted", uncounted),
		slog.String("damaged_files_kept_in", salvaged.Kept))
	opened, report, err := store.OpenChecked(ctx, wall, p.storeConfig(libraryProfile), store.RecoveryOptions{BackupDir: backupDir})
	report.Database, report.Recovered, report.From, report.CorruptPath, report.BackupAt = libraryProfile.name, true, salvagedFrom, salvaged.Replaced, wall.Now()
	return opened, report, err
}

// recoveryDirName holds, beside the databases, the damaged files a salvage kept.
const recoveryDirName = "recovery"

// SalvageLibrary rebuilds library.db, described by config, from what can still be read of it.
func SalvageLibrary(ctx context.Context, wall clock.Clock, config store.Config, dbDir string) (store.SalvageReport, error) {
	return store.Salvage(ctx, wall, config, filepath.Join(dbDir, recoveryDirName), func(ctx context.Context, s *store.Store, scratch string) error {
		owner, err := migrations.Library()
		if err != nil {
			return err
		}
		return store.Migrate(ctx, s, scratch, owner)
	}, library.RebuildDerived)
}

// logRestore says loudly what was replaced with what. Recovery is never silent
// (ADR-15), and this is the line an operator finds first.
func (p *process) logRestore(report store.RecoveryReport) {
	p.logger.Warn("database restored from backup",
		slog.String("database", report.Database),
		slog.String("backup", report.From),
		slog.Time("backup_taken_at", report.BackupAt),
		slog.String("damaged_database_kept_at", report.CorruptPath),
		slog.Any("backups_rejected_as_corrupt", report.Rejected))
}

// reconcileRestore runs ADR-15's post-restore pass after migrations (section 15.1 puts it before) because it needs both databases at the current schema and settings.db to find orphans, still before workers start.
func (p *process) reconcileRestore(ctx context.Context, cl clock.Clock, restored []store.RecoveryReport) error {
	if len(restored) == 0 {
		return nil
	}

	report, err := recovery.Reconcile(ctx, cl, p.library, p.jobs, p.knownReferences(), restored, p.restoreDownloadClients(ctx))
	if err != nil {
		return err
	}
	if slices.ContainsFunc(restored, func(one store.RecoveryReport) bool {
		return one.Database == libraryProfile.name && one.From != salvagedFrom
	}) {
		if err := library.NewPlacings(p.library).Forget(ctx); err != nil {
			return err
		}
	}
	p.holdForRestore(report)
	p.logger.Warn("post-restore reconciliation",
		slog.Int64("jobs_failed", report.JobsFailed),
		slog.Int64("desired_items_marked_dirty", report.DesiredItemsDirtied),
		slog.Int64("downloads_closed", report.DownloadsClosed), slog.Int("downloads_untracked", len(report.Untracked)),
		slog.Any("orphaned_references", report.Orphans))
	return nil
}

// knownReferences is what settings.db holds that library.db rows point at by id.
func (p *process) knownReferences() recovery.Known {
	snapshot := p.cache.Snapshot()
	known := recovery.Known{}
	for _, category := range snapshot.Categories() {
		known.CategoryIDs = append(known.CategoryIDs, category.ID)
	}
	for _, root := range snapshot.RootFolders() {
		known.RootFolderIDs = append(known.RootFolderIDs, root.ID)
	}
	for _, profile := range snapshot.QualityProfiles() {
		known.QualityProfileIDs = append(known.QualityProfileIDs, profile.ID)
	}
	return known
}

// dangling lists the library rows that name a library, root folder or quality profile that no longer exists.
func (p *process) dangling(ctx context.Context) ([]recovery.OrphanedReference, error) {
	return recovery.FindDangling(ctx, p.library, p.knownReferences())
}

// warnDangling logs one warning per missing id at start-up; the health page shows the same list (DB-16).
func (p *process) warnDangling(ctx context.Context) {
	dangling, err := p.dangling(ctx)
	if err != nil {
		p.logger.Warn("dangling references not checked", slog.Any("error", err))
		return
	}
	for _, reference := range dangling {
		p.logger.Warn("rows name a setting that no longer exists",
			slog.String("table", reference.Table), slog.String("column", reference.Column),
			slog.Int64("id", reference.ID), slog.Int64("rows", reference.Rows))
	}
}

// databaseProfile sizes one database for what it holds. database.cache_size_kb is one ceiling for every database
// and connection together; each database takes its share, split over its connections (documentation/internals/database-layout.md).
type databaseProfile struct {
	name         string
	readPoolSize int
	// sharePercent of the ceiling this database's connections may use between them.
	sharePercent int
	// inCacheDir puts the file under Paths.CacheDir instead of Paths.DBDir --
	// ADR-2 keeps the disposable cache directory separate from the authoritative
	// databases on purpose.
	inCacheDir bool
}

var (
	// The library is the only one at ADR-22 scale and the only one worth tuning.
	libraryProfile = databaseProfile{name: "library", readPoolSize: 4, sharePercent: 80}
	// Small, hot and written constantly, but never queried across 500k rows.
	jobsProfile = databaseProfile{name: "jobs", readPoolSize: 2, sharePercent: 8}
	// Append-mostly records read by History and the statistics, never by a decision.
	statisticsProfile = databaseProfile{name: "statistics", readPoolSize: 2, sharePercent: 8}
	// Fully cached in Go by ADR-25, so its page cache serves startup and little else.
	settingsProfile = databaseProfile{name: "settings", readPoolSize: 1, sharePercent: 2}
	// Disposable (ADR-2); small on purpose, the same as settings.
	metadataProfile = databaseProfile{name: "metadata", readPoolSize: 1, sharePercent: 2, inCacheDir: true}
)

// minConnectionCacheKB is the least a connection is given, whatever the ceiling.
const minConnectionCacheKB = 1024

// Worker counts of the pools config.yml does not size. Every job still writes through its database's one writer
// (ADR-3), so these bound disk and provider load, not database contention.
const (
	// scanWorkers sweeps several roots at once, so a library waiting on a slow provider does not hold back one that asks
	// others; a root is never swept twice (the scan's action key).
	scanWorkers = 4
	// fileWorkers lets the probe, a cutoff check and tag write-back run beside each other.
	fileWorkers = 2
	// housekeepingWorkers keeps a slow statistics pass from holding back the counters.
	housekeepingWorkers = 2
)

// poolSize is a pool's worker count: the one a person stored, else the built-in or config.yml figure.
func (p *process) poolSize(pool string, fallback int) int {
	snapshot := p.cache.Snapshot()
	for _, def := range settings.PoolSizeDefs {
		if def.Pool == pool && snapshot.PoolSizeStored(pool) {
			return snapshot.PoolSize(pool)
		}
	}
	return fallback
}

func (p *process) storeConfig(profile databaseProfile) store.Config {
	// The writer is one more connection than the read pool.
	cacheSizeKB := max(minConnectionCacheKB, p.config.Database.CacheSizeKB*profile.sharePercent/100/(profile.readPoolSize+1))
	directory := p.config.Paths.DBDir
	if profile.inCacheDir {
		directory = p.metadataDir()
	}
	return store.Config{
		Name:         profile.name,
		Path:         fmt.Sprintf("%s/%s.db", directory, profile.name),
		ReadPoolSize: profile.readPoolSize,
		BusyTimeout:  p.config.Database.BusyTimeout.AsDuration(),
		PageSize:     p.config.Database.PageSize,
		CacheSizeKB:  cacheSizeKB,
		WriteWarn:    p.config.Database.WriteWarn.AsDuration(),
		WriteHard:    p.config.Database.WriteHard.AsDuration(),
		Logger:       p.logger,
	}
}

func (p *process) startJobs(ctx context.Context) error {
	p.placings = p.newPlacingJournal()
	wall := clock.NewSystem()
	p.bus = events.NewBus(wall)
	registry := jobs.NewRegistry()
	queue := jobs.NewQueue(p.jobs, wall, registry, nil)
	p.queue = queue

	// The lease owner must be unique per process run, or the reaper cannot tell
	// a stale lease from a live one after a restart.
	owner := fmt.Sprintf("%s-%d-%d", hostname(), os.Getpid(), wall.Now().UnixNano())

	p.running, p.jobRegistry = jobs.NewRunning(wall), registry
	p.pauses = jobs.NewPauses(p.jobs, wall)
	p.pauses.OnResume = queue.Nudge
	if err := p.pauses.Load(ctx); err != nil {
		return err
	}
	p.indexerCaps = newIndexerCapsCache(wall)
	p.indexerPacing = newIndexerPacing(wall)
	// After the queue and the bus exist, which a module's wiring captures; before any job that asks the registry.
	if err := p.registerMedia(); err != nil {
		return err
	}
	p.definitions = providerdef.NewHolder()
	p.specs = &spec.Library{}
	// Writing the built-in mirror costs a few hundred milliseconds; the embedded data serves meanwhile.
	p.mirroring.Go(func() { p.prepareProviderDefinitions(ctx) })
	p.reloadProviderDefinitions()
	p.disks = &monitoring.DiskManager{
		FS: p.fsys, Cache: p.cache, Clock: wall, Monitor: disklatency.New(p.fsys, wall, diskProbeInterval),
		ExtraPaths: []string{p.config.Paths.ConfigDir},
	}
	p.disks.ScanRoots = p.diskScanRoots
	p.disks.Timings = p.timings.rec.Snapshot
	p.disks.Sample = func(path string, bytes int64, d time.Duration) { p.timings.rec.Sample(measure.Disk, path, bytes, d) }
	p.disks.Seed = func(path string) { p.timings.rec.SeedBaseline(measure.Disk, path) }
	p.diskTurns = newDiskTurns(p.disks, p.disks.Monitor, wall)
	p.disks.Turns = p.diskTurns.PlaybackTurns()
	p.disks.StartTimings = p.startDiskTimings
	p.taskHours = statistics.NewTaskHours(p.statistics)
	p.metrics = statistics.NewMetrics(p.statistics)
	executor := jobs.NewExecutor(queue, wall, jobs.ExecutorConfig{
		Owner:    owner,
		Logger:   p.logger,
		Running:  p.running,
		DiskGate: p.diskTurns,
		Watchdog: p.diskTurns,
		RunLog:   diskWorkRunLog{RunLog: p.taskHours, memory: p.memory, runs: &p.runs, afterRun: p.fetchPicturesAfter},
		Pauses:   p.pauses,
		Gone:     workcatalog.RemovedWorkJob(p.library),
	})
	if err := p.registerScanJob(ctx, registry, executor); err != nil {
		return err
	}
	for _, register := range []func(*jobs.Registry, *jobs.Executor) error{
		p.registerRuleFiguresJob, p.registerDiskTimingsJob, p.registerCategoryCountsJob, p.registerRestoreRetryJob,
		p.registerStatisticsJob, p.registerPollJob, p.registerMaintenanceJobs, p.registerFreshCountsJob,
		p.registerTagCountsJob, p.registerFederationJobs, p.registerProviderOrderJobs, p.registerWebhookJob, p.registerMediaServerPushJob, p.registerMediaServerPlaybackJob,
		p.registerSimilarVideosJob, p.registerComingOutJob, p.registerProbeJob, p.registerCapacityJob,
		p.registerDownloadWatchJob, p.registerFollowJob, p.registerFranchiseExpandJob, p.registerDuplicateWorksJob, p.registerArrPushJob,
		p.registerArrPullJob, p.registerProwlarrSyncJob, p.registerImportListJob, p.registerNameListJob, p.registerAliasFillJob, p.registerDiscoverJob,
		p.registerTranscodeJobs, p.registerImportJob, p.registerLinkJob, p.registerMoverJob,
		p.registerPeopleJobs, p.registerOrganisationLogoJob, p.registerOrphanJob, p.registerSubtitleJob, p.registerCoverJobs,
		p.registerPlanJobs, p.registerCutoffJob, p.registerCacheJob, p.registerLibraryCheckJobs,
	} {
		if err := register(registry, executor); err != nil {
			return err
		}
	}
	p.loadShippedLists(ctx)
	p.dispatcher = jobs.NewDispatcher(queue, wall, executor, jobs.DispatcherConfig{
		ShutdownGrace: p.config.Workers.ShutdownGrace.AsDuration(),
		Pressure:      func() float64 { return p.timings.rec.Load(measure.Disk) },
		Sizes: []jobs.PoolSize{
			{Pool: jobs.PoolSearch, Capacity: p.poolSize("search", p.config.Workers.Search)},
			{Pool: jobs.PoolAcquire, Capacity: p.poolSize("acquire", p.config.Workers.Acquire)},
			{Pool: jobs.PoolMetadata, Capacity: p.poolSize("metadata", p.config.Workers.Metadata)},
			{Pool: jobs.PoolImport, Capacity: jobs.ImportCapacity},
			{Pool: jobs.PoolScan, Capacity: p.poolSize("scan", scanWorkers)},
			{Pool: jobs.PoolRescan, Capacity: 1},
			{Pool: jobs.PoolFiles, Capacity: p.poolSize("files", fileWorkers)},
			{Pool: jobs.PoolMove, Capacity: 1},
			{Pool: jobs.PoolHousekeeping, Capacity: p.poolSize("housekeeping", housekeepingWorkers)},
			{Pool: jobs.PoolMaintenance, Capacity: 1},
			{Pool: jobs.PoolTranscode, Capacity: maxTranscodeJobs},
		},
		Logger: p.logger,
	})
	p.sizeTranscodePool()
	return nil
}

// resolvedServerPort applies ADR-58's order (env, config.yml, settings.db); config.yml always has a port so it wins on disagreement, and UpdateNetworkSettings writes both, so they differ only after a hand edit.
func (p *process) resolvedServerPort() (port int, source string) {
	if config.EnvSet("server.port", p.env) {
		return p.config.Server.Port, "env"
	}
	if p.config.Server.Port != 0 {
		return p.config.Server.Port, "config.yml"
	}
	if stored := p.cache.Snapshot().NetworkSettings().Port; stored != 0 {
		return stored, "settings.db"
	}
	return p.config.Server.Port, "config.yml"
}

func (p *process) startServer(ctx context.Context) error {
	authConfig, err := p.authConfig()
	if err != nil {
		return err
	}
	var portSource string
	p.effectivePort, portSource = p.resolvedServerPort()

	p.reportRootFolders()
	// Ended at shutdown before the databases close, so no tick enqueues into a closing jobs.db.
	background, stopBackground := context.WithCancel(ctx)
	p.background = background
	p.applyImageSettings()
	defer stopBackground()
	// Startup runs are per task and switchable on the Scheduler screen (2026-09-19 review).
	p.closeOrphanedImportSessions(ctx)
	p.startTaskHistory(background)
	p.startMetrics(background)
	p.startUsage(background)
	go p.hub.Run(background)
	p.startLibraryWatch(background)
	p.startRestoreGate(background)
	p.startSchedulers(background)
	if err := p.seedAuthPolicy(ctx); err != nil {
		return err
	}
	p.announceOpenAccess()
	if err := p.ensureOpenAccessAdministrator(ctx); err != nil {
		return err
	}

	check := p.config.Network.PublicIPCheck
	prober := egress.New(egress.Config{
		Enabled:  check.Enabled,
		Endpoint: check.Endpoint,
		Interval: check.Interval.AsDuration(),
		Client:   p.publicIPClient(),
		Clock:    clock.NewSystem(),
		Logger:   p.logger,
	})
	go prober.Run(background)

	p.federation = p.newFederation()
	server, err := p.newServer(authConfig, prober)
	if err != nil {
		return err
	}
	p.server = server

	listener, err := server.Listen()
	if err != nil {
		return err
	}

	requested, requestStop := context.WithCancel(ctx)
	defer requestStop()
	p.requestStop = requestStop
	stopping, stop := signal.NotifyContext(requested, syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	p.memory.startSync(background)

	p.startBackupSchedules()
	go p.transcodeService().Slots.Run(stopping)
	go p.detectTranscodeHardware(stopping)
	go p.endOrphanedLibraries(stopping)
	go p.federation.Run(stopping, server.Handler())
	go p.federation.Reshare(stopping)

	dispatcherDone := make(chan struct{})
	go func() {
		defer close(dispatcherDone)
		// Before any job: a scan or a cleanup would otherwise meet files no import has recorded.
		p.takeBackInterruptedImports(stopping)
		p.dispatcher.Run(stopping)
	}()

	serverDone := make(chan error, 1)
	go func() { serverDone <- server.Serve(listener) }()

	server.MarkReady()
	p.logger.Info("serving",
		slog.String("address", server.Address()),
		slog.String("port_source", portSource),
		slog.String("version", p.build.Version),
		slog.String("sqlite_driver", store.DriverName()),
		slog.String("mode", string(p.solarrMode())))

	select {
	case err := <-serverDone:
		// The server failed on its own: the running jobs still drain before the databases close.
		stopBackground()
		stop()
		<-dispatcherDone
		return err
	case <-stopping.Done():
	}

	// Before the jobs drain, which can outlast a runtime's grace period: what runs from RAM goes to disk at once,
	// and again once the databases are idle (p.close).
	server.MarkNotReady()
	signalCopy, cancelCopy := context.WithTimeout(context.Background(), 2*time.Minute)
	p.memory.finalSync(signalCopy)
	cancelCopy()

	// Shutdown order matters (section 15.2): stop accepting first, then let the
	// dispatcher drain, then close the databases in p.close.
	p.logger.Info("shutting down")
	stopBackground()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		p.logger.Warn("server shutdown", slog.Any("error", err))
	}
	<-dispatcherDone
	if abandoned := p.dispatcher.Abandoned(); abandoned > 0 {
		p.logger.Warn("exiting with jobs abandoned", slog.Int("count", abandoned))
	}
	return nil
}

// newServer wires every adapter into the HTTP server without listening, so a test can drive the same server.
func (p *process) newServer(authConfig apiserver.AuthConfig, prober *egress.Prober) (*apiserver.Server, error) {
	var setupCode string
	if p.env != nil {
		setupCode, _ = p.env("SOLARR_SETUP_CODE")
	}
	config := apiserver.Config{
		Nodes:     p.nodeServices(),
		SetupCode: strings.TrimSpace(setupCode),
		Bind:      p.config.Server.Bind,
		Port:      p.effectivePort,
		BaseURL:   p.config.Server.BaseURL,
		Build: apiserver.BuildInfo{
			Version: p.build.Version, Milestone: p.build.Milestone, Commit: p.build.Commit,
			BuildDate: p.build.BuildDate, SourceURL: p.build.SourceURL, License: p.build.License,
			SQLiteDriver: store.DriverName(),
		},
		Checker:       health.New(p.settings, p.jobs, p.library, p.statistics),
		Auth:          authConfig,
		Jobs:          p.queue,
		Running:       p.running,
		JobRegistry:   p.jobRegistry,
		Events:        p.bus,
		Clock:         clock.NewSystem(),
		Logger:        p.logger,
		WebUI:         webui.Handler(p.config.Server.BaseURL),
		Roots:         apiserver.FilesystemRoots{FS: p.fsys},
		DownloadRoots: apiserver.FilesystemRoots{FS: p.fsys},
		Scheduler: monitoring.Schedule{
			Registry: p.taskRegistry, States: p.scheduleStates, Runners: p.taskRunners, Pauses: p.pauses,
			Cache: p.cache, Clock: clock.NewSystem(),
		},
		CacheManager: monitoring.CacheManager{
			Sweep: p.cacheSweep, Cache: p.cache, Registry: p.settingsRegistry, Clock: clock.NewSystem(),
			Images: &p.imageLookups, Metadata: &p.metadataLookups,
		},
		DiskManager:    p.disks,
		TaskHistory:    monitoring.TaskHistory{Log: p.taskHours, Runs: jobs.NewHistory(p.jobs, clock.NewSystem())},
		SystemMetrics:  monitoring.SystemMetrics{Metrics: p.metrics, Clock: clock.NewSystem()},
		PlaybackTurns:  p.diskTurns.PlaybackTurns(),
		DatabaseMemory: monitoring.DatabaseMemory{Stores: []*store.Store{p.library, p.settings, p.jobs, p.statistics, p.metadata}},
		LibrarySize:    library.NewCounters(p.library),
		Works:          p.worksList(),
		WorkDetail: workcatalog.WorkDetail{
			Works: library.NewWorks(p.library), Cold: library.NewCold(p.library), SearchStatus: p.searchStatus,
			Facets: workcatalog.MediaTypes{Registry: p.media}.WorkFacets, GroupLabel: workcatalog.MediaTypes{Registry: p.media}.GroupLabel,
			PartPosition: workcatalog.MediaTypes{Registry: p.media}.PartPosition, Admits: p.ratingAdmits,
			Names: p.preferredNames, RecordingProvider: recordingProvider,
		},
		Subtitles: storage.Subtitles{
			Store: library.NewSubtitles(p.library), Registry: p.media, Fetcher: p.subtitleFetcher(), CategoryOfRoot: p.categoryOfRoot,
			Lister: subtitles.Lister{
				Profiles: p.cache, Files: library.NewSubtitles(p.library),
				Roots:    func(categoryID int64) []int64 { return rootIDs(p.cache.Snapshot().RootFoldersForCategory(categoryID)) },
				Policies: p.subtitlePolicy,
			},
		},
		Bazarr:       bazarrReader{p: p},
		WorksMonitor: webhookWorksMonitor{WorksMonitor: p.worksMonitor(), p: p},
		WorkEditor: workcatalog.WorkEdit{
			Monitor: p.worksMonitor(), Desired: library.NewDesired(p.library), People: library.NewPeople(p.library),
			Settings: p.cache, Identity: library.NewIdentity(p.library), Facets: workcatalog.MediaTypes{Registry: p.media}.Facets,
			Refreshing: workcatalog.MediaTypes{Registry: p.media}.RefreshingOf, GenreTree: workcatalog.MediaTypes{Registry: p.media}.GenreTreeKey,
		},
		MetadataProviderStatus: p.metadataProviderStatus, ResumeMetadataProvider: p.resumeMetadataProvider,
		LibraryIdentifier: p,
		Scans:             review.ScanProgress{Scans: library.NewScans(p.library), Cache: p.cache},
		SystemHealth:      p.systemHealth(),
		HealthDismissals:  jobs.NewDismissals(p.jobs, clock.NewSystem()),
		Blocklist:         acquire.Blocklist{Store: library.NewBlocklistStore(p.library)},
		History:           acquire.History{History: statistics.NewHistory(p.statistics)},
		Timeline: acquire.Timeline{
			Library: library.NewTimeline(library.NewDesired(p.library)), Statistics: statistics.NewTimeline(p.statistics),
		},
		Orphans: acquire.Orphans{Finder: p.orphanFinder()},
		Queue: acquire.Queue{
			Poll: p.pollJob(), Ready: library.NewReadyQueue(p.library),
			Describer: p.newDescriber, WorkOf: p.newWorkLookup, Clock: clock.NewSystem(), Memo: &acquire.SnapshotMemo{},
		},
		LogReader: logSource{ring: p.logRing}, Databases: p.databaseFacts(),
		ConfigSecrets: []string{p.config.Security.EncryptionKey, strings.TrimPrefix(p.config.Security.EncryptionKey, "base64:")},
		Calendar:      workcatalog.Calendar{Calendar: library.NewCalendar(p.library, p.partListingTypes())},
		ReleaseWeeks:  workcatalog.ReleaseWeeks{Registry: p.media, TypeOf: settingsview.Categories{Cache: p.cache}.MediaTypeOf},
		DatabaseAdmin: databaseAdmin{
			FS: p.fsys, MediaCoverDir: p.config.Paths.MediaCoverDir, PreviewsDir: filepath.Join(p.config.Paths.ConfigDir, "previews"),
			CacheDir: p.config.Paths.CacheDir, BackupDir: p.config.Paths.BackupDir,
			Scratch: filepath.Join(p.config.Paths.BackupDir, stagingDirName), Staging: &p.backupStaging,
			Recompress: &imageRecompress{
				fs: p.fsys, clock: clock.NewSystem(), coverDir: p.config.Paths.MediaCoverDir, previewsDir: filepath.Join(p.config.Paths.ConfigDir, "previews"),
				images: func() settings.ImageSettings { return p.cache.Snapshot().ImageSettings() }, logger: p.logger,
			},
			Apply: p.applyImageSettings, Background: p.background,
		},
		MemoryCopies: memoryCopies{p: p},
		Backups: backupSource{
			FS: p.fsys, Directory: p.config.Paths.BackupDir, ConfigPath: p.configPath,
			Stores: []*store.Store{p.library, p.jobs, p.settings, p.statistics}, Staging: &p.backupStaging, Version: p.build.Version,
		},
		Restores:  restorer{p: p},
		WorkAdder: p.workAdding(),
		ImportLists: acquire.ImportLists{
			Service: p.importListService(), Forgetter: library.NewImportLists(p.library), Queue: p.queue,
		},
		LibrarySuggester:   p.suggester(),
		LibraryChecks:      p.checkStore(),
		FileWorks:          library.NewPhysical(p.library).WorksOfFile,
		Usage:              &p.usage,
		FilesCounters:      storage.FilesCounts{Counters: library.NewCounters(p.library), Records: library.NewCategoryCounters(p.library, clock.NewSystem())},
		ArrSync:            p.arrSync(),
		MediaServerClients: p.mediaServerClients, AfterMediaServerDelete: p.forgetMediaServer,
		WatchState: workcatalog.WatchState{Store: library.NewPlayback(p.library)}, SyncMediaServerPlayback: func(ctx context.Context, id int64) error { return p.syncMediaServerPlayback(ctx, id, true) },
		ArrCompanion: p.arrSync(), AfterWrite: p.memory.requestSync,
		CategoryMerger:  libraryMerger{merges: library.NewCategoryMerges(p.library), queue: p.queue},
		CategoryRemover: libraryRemover{removals: library.NewCategoryRemovals(p.library), queue: p.queue},
		Prowlarr:        arrlink.Prowlarr{Cache: p.cache, List: p.listProwlarr},
		ArrConnections: arrlink.Prowlarr{
			Cache: p.cache, List: p.listProwlarr, Proxies: p.listProwlarrProxies, Lidarr: p.arrClientFactory(), Clock: clock.NewSystem(),
		},
		IndexerTester: connect.ConnectionTester{
			Cache: p.cache, Indexer: p.indexerClientFactory(), Downloader: p.downloaderClientFactory(),
			Clock: clock.NewSystem(), Specs: p.specs,
		},
		DownloaderTester: connect.ConnectionTester{
			Cache: p.cache, Indexer: p.indexerClientFactory(), Downloader: p.downloaderClientFactory(), FS: p.fsys,
			Clock: clock.NewSystem(),
			SharedCategories: arrlink.Prowlarr{
				Cache: p.cache, List: p.listProwlarr, Lidarr: p.arrClientFactory(), Clock: clock.NewSystem(),
			}.SharedCategories,
		},
		DownloaderKinds: connect.DownloaderKinds{},
		IndexerKinds:    connect.IndexerKinds{Specs: p.specs},
		ProviderHidden:  p.providerHidden, ProviderTuned: p.providerTuned,
		ProviderDefinitions: definitionsAdmin{p: p},
		Webhooks:            webhookAdmin{p: p}, NameLists: nameListAdmin{p: p}, LearnedRules: library.NewLearned(p.library), Rules: ruleAdmin{p: p}, InboundWebhooks: inboundWebhookAdmin{p: p}, ConfigExtras: configExtras{p: p},
		CandidateSearcher: p.candidateSearcher(),
		TVProviders:       p.tvProviders(),
		RemoteImages:      p.remoteImages(),
		ImageCrops:        p.fullImageCrops(),
		LibraryHealth: monitoring.LibraryHealth{
			Physical: library.NewPhysical(p.library), Unidentified: library.NewUnidentified(p.library),
			Desired: library.NewDesired(p.library), BlockedContent: library.NewBlockedContentStore(p.library),
			Counters: library.NewCounters(p.library),
		},
		Search:               workcatalog.Search{Search: library.NewSearch(p.library)},
		Unidentified:         review.Unidentified{Unidentified: library.NewUnidentified(p.library)},
		FileUser:             p.fileUser(),
		UnidentifiedResolver: p.unidentifiedResolver(),
		Artwork:              persons.Artwork{Artworks: library.NewArtworks(p.library), Works: library.NewWorks(p.library)},
		ArtworkChoices: persons.ArtworkChoices{
			Artworks: library.NewArtworks(p.library),
			Works:    library.NewWorks(p.library), Picturing: workcatalog.MediaTypes{Registry: p.media}.PicturingOf, People: p.musicPictures(),
			Organisations: library.NewOrganisations(p.library),
			Fallback:      persons.ProviderPictures{Reader: library.NewSeriesReader(p.library), Series: library.NewSeries(p.library), Clock: clock.NewSystem()},
		},
		HuntBudget:       p.huntBudget,
		DownloaderSpeeds: p.downloaderSpeeds,
		ImportDecisions:  review.ImportDecisions{Decisions: library.NewImportDecisions(p.library)}.ForWork,
		Statistics:       monitoring.Statistics{Rollup: statistics.NewRollup(p.statistics)},
		IndexerUsage: func(ctx context.Context) (map[int64]apiserver.IndexerUse, error) {
			counted, err := statistics.NewRollup(p.statistics).IndexerUsage(ctx, clock.NewSystem().Now())
			if err != nil {
				return nil, err
			}
			use := make(map[int64]apiserver.IndexerUse, len(counted))
			for id, one := range counted {
				use[id] = apiserver.IndexerUse{Queries: one.Queries, Results: one.Results}
			}
			return use, nil
		},
		FileRates:      monitoring.FileRates{Works: library.NewWorks(p.library)}.ForCategory,
		QualityPreview: storage.QualityPreview{Cache: p.cache, Registry: p.media}.Preview,
		Duplicates: storage.Duplicates{
			Store: library.NewDuplicates(p.library), Settings: p.cache, ByName: workcatalog.MediaTypes{Registry: p.media}.DuplicatesByName, Registry: p.media,
		},
		SimilarVideos:      storage.SimilarVideos{Store: p.similarVideos(), Queue: p.queueSimilarVideos},
		RecycleBinContents: storage.RecycleBinContents{Bin: library.NewRecycleBin(p.library, p.fsys, clock.NewSystem()).WithOnline(p.rootOnline)},
		DuplicateResolver: storage.DuplicateResolver{
			FS: p.fsys, Physical: library.NewPhysical(p.library), Recycle: p.recycleBin(),
			Recycler: p.fileRemover(), Settings: p.cache, Desired: library.NewDesired(p.library),
			Realign: workcatalog.WorkMerger{Identity: library.NewIdentity(p.library), Registry: p.media, Logger: p.logger}.Realign,
		},
		Ignores:     review.Ignores{Store: library.NewRecommendations(p.library)},
		FileDefects: review.FileDefects{Defects: library.NewFileDefects(p.library), Desired: library.NewDesired(p.library), Recycler: p.fileRemover()},
		Findings:    p.findingsAPI(),
		TagChanges:  p.tagChangesAPI(),
		Retag:       p.retagAPI(),
		IncompleteDiscographies: monitoring.IncompleteDiscographies{
			Coverage: statistics.NewRollup(p.statistics), People: library.NewPeople(p.library),
		},
		FS:                       p.fsys,
		ImagesDir:                p.imagesDir(),
		MediaCoverDir:            p.config.Paths.MediaCoverDir,
		PreviewsDir:              filepath.Join(p.config.Paths.ConfigDir, "previews"),
		VideoPictures:            videoPictures{process: p},
		DiscoverRefresher:        discoverRefresher{process: p},
		DiscoverRows:             discoverRows{process: p},
		DiscoverAutoAddPreviewer: discoverPreviewer{process: p},
		DiscoverPool:             persons.Recommendations{Pool: library.NewRecommendations(p.library), AgeOf: p.certificationAge, MediaTypeOf: p.mediaTypeOf},
		UnreadableFiles:          unreadableFiles{process: p},
		ConfigPath:               p.configPath,
		People: persons.People{
			RootPaths: p.rootPaths,
			Now:       func() int64 { return p.now().Unix() },
			People:    library.NewPeople(p.library), Works: library.NewWorks(p.library), Roles: workcatalog.MediaTypes{Registry: p.media}.RoleKeys,
			Categories:            settingsview.Categories{Cache: p.cache},
			Profiling:             workcatalog.MediaTypes{Registry: p.media}.ProfilingIn(settingsview.Categories{Cache: p.cache}),
			OrganisationProfiling: workcatalog.MediaTypes{Registry: p.media}.OrganisationProfilingIn(settingsview.Categories{Cache: p.cache}),
			Clock:                 clock.NewSystem(), Warm: p.warmPerson, Gaps: peopleGaps,
			Picture: func(ctx context.Context, personID int64) string {
				source, _ := library.NewArtworks(p.library).CurrentSource(ctx, "person", personID)
				return source
			},
		},
		Organisations: persons.Organisations{Now: func() int64 { return p.now().Unix() }, Organisations: library.NewOrganisations(p.library), Works: library.NewWorks(p.library), Imprints: library.NewSeriesReader(p.library).Imprints},
		ArtistActions: persons.ArtistActions{
			People: library.NewPeople(p.library), Monitor: p.worksMonitor(),
			SearchArtist: p.searchArtistJob, RefreshArtist: p.refreshArtistJob,
		},
		WorkExclusions: workcatalog.WorkExclusions{Exclusions: library.NewExclusions(p.library)},
		Favorites:      library.NewFavorites(p.library, clock.NewSystem()),
		Requests:       webhookRequests{Requests: acquire.Requests{Requests: library.NewRequests(p.library, clock.NewSystem())}, p: p},
		WantedParts: acquire.WantedParts{
			Works: library.NewWorks(p.library), Categories: settingsview.Categories{Cache: p.cache}, Clock: clock.NewSystem(),
			PartPosition: workcatalog.MediaTypes{Registry: p.media}.PartPosition, GroupLabel: workcatalog.MediaTypes{Registry: p.media}.GroupLabel,
		},
		WorkRefresher: persons.WorkRefresher{Works: library.NewWorks(p.library), Refreshing: workcatalog.MediaTypes{Registry: p.media}.RefreshingOf},
		PersonRemover: persons.People{Subscriptions: library.NewSubscriptions(p.library), People: library.NewPeople(p.library)},
		PersonEditor:  persons.People{People: library.NewPeople(p.library)},
		Follower: persons.Follow{
			Service: p.followService(), People: library.NewPeople(p.library), Organisations: library.NewOrganisations(p.library),
		},
		Links:            storage.Links{Config: p.linkConfig(), Queue: p.queue},
		BlockedContent:   acquire.BlockedContent{Blocks: library.NewBlockedContentStore(p.library)},
		Packs:            workcatalog.Packs{Packs: library.NewPacks(p.library)},
		RemoveAndBlocker: p.fileRemover(),
		Playback:         storage.Playback{Physical: library.NewPhysical(p.library), Cache: p.cache},
		ComicPages:       p.comicPages(),
		ReadingPlaces:    workcatalog.ReadingPlaces{Store: library.NewReadingPositions(p.library)},
		Transcoder:       p.transcoder,
		TranscodeItems: storage.Transcode{
			Library: library.NewTranscodeItems(p.library, clock.NewSystem()), Service: p.transcodeService(), Stats: statistics.NewTranscodes(p.statistics), Settings: p.cache,
		},
		ImportSessions: review.ImportSessions{
			Sessions: library.NewImportSessions(p.library),
			Revert: library.NewImportRevert(
				library.NewImportSessions(p.library), library.NewPhysical(p.library), library.NewIdentity(p.library),
				p.recycleBin(), settingsview.RootFolderPath(p.cache),
			),
			Manual: p.manualCommitter(), Libraries: settingsview.Categories{Cache: p.cache}, RootPath: settingsview.RootFolderPath(p.cache),
			Rescan: func(ctx context.Context, rootFolderID, categoryID int64, directories []string) {
				_, _ = scan.EnqueueDirectories(ctx, p.queue, rootFolderID, categoryID, directories)
			},
			EnqueuePlacement: func(ctx context.Context, payload importjob.CommitPayload) (jobs.EnqueueResult, error) {
				return importjob.EnqueueCommit(ctx, p.queue, payload)
			},
			CommitsHeld:    workcatalog.MediaTypes{Registry: p.media}.CommitsHeldImports,
			NothingToPlace: workcatalog.MediaTypes{Registry: p.media}.NothingToPlace,
			PlacementRunning: func(ctx context.Context, sessionID int64) (bool, error) {
				return p.queue.HasActive(ctx, importjob.CommitActionKey(sessionID))
			},
			Clock: clock.NewSystem(),
		},
		ImportInspector:    review.ImportInspector{Queue: p.queue, Settings: p.cache, FS: p.fsys, Workspace: p.config.Paths.CacheDir},
		FingerprintRetrier: fingerprintRetrier{p: p},
		DrainStarter: storage.Drain{
			Config: drainjob.Config{
				Roots: settingsview.DrainRoots{Cache: p.cache}, Files: library.NewPhysical(p.library),
				MoveJobs: library.NewMoveJobs(p.library), Queue: p.queue, Clock: clock.NewSystem(),
			},
			Cache: p.cache,
		},
		WorkMover: storage.WorkMove{
			Config: drainjob.Config{
				Roots: settingsview.DrainRoots{Cache: p.cache}, Files: library.NewPhysical(p.library),
				MoveJobs: library.NewMoveJobs(p.library), Queue: p.queue, Clock: clock.NewSystem(),
			},
			Files: library.NewPhysical(p.library), Works: library.NewWorks(p.library), Cache: p.cache,
		},
		VanishedFiles: p.vanishedFiles(),
		ReadingLists:  workcatalog.ReadingLists{Reader: library.NewSeriesReader(p.library), Series: library.NewSeries(p.library)},
		Crossovers: workcatalog.Crossovers{
			Crossovers: library.NewCrossovers(p.library), Desired: library.NewDesired(p.library), SharedFiles: p.enqueueSharedFiles,
		},
		Franchises: persons.LibraryFranchises{
			Cache: p.cache, Registry: p.media, Store: library.NewFranchises(p.library), Clock: clock.NewSystem(),
			MonitorWork: func(ctx context.Context, workID int64) error {
				_, err := p.worksMonitor().MonitorWork(ctx, workID, apiserver.MonitorScope{Monitored: true})
				return err
			},
		},
		WorkNumbering: workcatalog.WorkNumbering{Works: library.NewWorks(p.library), Registry: p.media,
			Renames: storage.Rename{Registry: p.media, Settings: p.cache, Engine: p.renameEngine()}},
		FileSettingPreviews: storage.FileSettingPreviews{Cache: p.cache, Registry: p.media},
		WorkCoverage:        acquire.WorkCoverage{Works: library.NewWorks(p.library), Coverage: library.NewCoverage(p.library), Registry: p.media},
		WorkReleaseFilters:  acquire.WorkReleaseFilters{Works: library.NewWorks(p.library), Filters: library.NewReleaseFilters(p.library), Registry: p.media},
		WorkNarrators: acquire.WorkNarrators{Works: library.NewWorks(p.library), Series: library.NewSeries(p.library), Desired: library.NewDesired(p.library),
			Registry: p.media, Clock: clock.NewSystem(), Recheck: p.enqueueWorkCutoff},
		TagPolicies:    acquire.TagPolicies{Policies: library.NewTagPolicies(p.library), Tags: library.NewPeople(p.library), Settings: p.cache, Works: library.NewWorks(p.library), Filters: library.NewReleaseFilters(p.library), Store: p.library},
		WorkMerger:     p.workMerger(),
		MoveJobs:       storage.MoveJobs{MoveJobs: library.NewMoveJobs(p.library), Queue: p.queue, Clock: clock.NewSystem()},
		Navigation:     workcatalog.MediaTypes{Registry: p.media},
		MediaTypes:     workcatalog.MediaTypes{Registry: p.media},
		LibraryTracks:  workcatalog.Tracks{Tracks: library.NewTrackParts(p.library)},
		LibraryArtists: persons.Artists{People: library.NewPeople(p.library), RootPaths: p.rootPaths, Now: func() int64 { return p.now().Unix() }},
		RenameStarter:  storage.Rename{Registry: p.media, Settings: p.cache, Engine: p.renameEngine()},
		LibraryMover:   p.libraryMove(),
		Replanning:     library.NewDesired(p.library),
		NamingSchemes:  storage.NamingSchemes{Registry: p.media},
		// time.Local.String() reports "Local"; the name the operator set is the useful one.
		Timezone: p.timezone,
		HostName: p.defaultName(),
		Egress:   connect.Egress{Prober: prober},
	}
	// A nil service left as a typed nil would look configured to the server.
	if p.federation != nil {
		config.Federation = p.federation
		config.Cold = coldView{p: p}
	}
	return apiserver.New(config)
}

// close drains and closes the databases. The write queues drain before their
// handles close, which is bounded because every transaction is bounded.
func (p *process) close() {
	p.mirroring.Wait()
	finalCopy, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	p.memory.finalSync(finalCopy)
	cancel()
	if p.dispatcher != nil && p.dispatcher.Abandoned() > 0 {
		// A stuck job may still write; closing under it would hang, and the leases are reclaimed on the next start.
		return
	}
	for _, opened := range []*store.Store{p.library, p.jobs, p.settings, p.statistics, p.metadata} {
		if opened == nil {
			continue
		}
		if err := opened.Close(); err != nil {
			p.logger.Warn("closing database", slog.Any("error", err))
		}
	}
}

func hostname() string {
	name, err := os.Hostname()
	if err != nil {
		return "unknown-host"
	}
	return name
}

// authConfig turns the validated configuration into the server's authentication wiring.
func (p *process) authConfig() (apiserver.AuthConfig, error) {
	key, err := config.DecodeKey(p.config.Security.EncryptionKey)
	if err != nil {
		return apiserver.AuthConfig{}, err
	}

	networks := make([]netip.Prefix, 0, len(p.config.Security.TrustedProxyCIDRs))
	for _, raw := range p.config.Security.TrustedProxyCIDRs {
		network, err := netip.ParsePrefix(raw)
		if err != nil {
			return apiserver.AuthConfig{}, fmt.Errorf("security.trusted_proxy_cidrs: %q: %w", raw, err)
		}
		networks = append(networks, network)
	}

	wall := clock.NewSystem()
	transport, err := auth.NewTransport(key)
	if err != nil {
		return apiserver.AuthConfig{}, err
	}
	return apiserver.AuthConfig{
		SafeMode:      p.config.SafeMode,
		Mode:          apiserver.AuthMode(p.config.Security.AuthMode),
		Sessions:      auth.NewSessions(key, wall, auth.DefaultSessionTTL),
		Transport:     transport,
		Settings:      p.cache,
		Registry:      p.settingsRegistry,
		Clock:         wall,
		ProxyHeader:   p.config.Security.TrustedProxyHeader,
		ProxyNetworks: networks,
	}, nil
}

// reportRootFolders says, once at startup, whether the library can actually be written -- and
// then carries on regardless.
func (p *process) reportRootFolders() {
	roots := apiserver.FilesystemRoots{FS: p.fsys}

	for _, folder := range p.cache.Snapshot().RootFolders() {
		if err := roots.Validate(folder.Path); err != nil {
			p.logger.Warn("library root is unusable", "path", folder.Path, "detail", err.Error())
			continue
		}
		if err := roots.Writable(folder.Path); err != nil {
			p.logger.Warn("library root is not writable; imports into it will fail",
				"path", folder.Path, "detail", err.Error())
		}
	}
}

// worksList is the library list, shared with the bulk actions so a selection matches what the list showed.
func (p *process) worksList() workcatalog.Works {
	return workcatalog.Works{
		RootPaths: p.rootPaths,
		Works:     library.NewWorks(p.library), Clock: clock.NewSystem(), Fresh: p.freshWindow,
		Facets: workcatalog.MediaTypes{Registry: p.media}.WorkFacets, MediaTypeOf: settingsview.Categories{Cache: p.cache}.MediaTypeOf,
		RatingLimit: p.ratingLimit, WantedVideos: p.wantedVideos,
	}
}

// worksMonitor is the album- and track-level monitoring surface, shared by
// the API and by the track search that has to want a track before it can
// look for one.
func (p *process) worksMonitor() workcatalog.WorksMonitor {
	return workcatalog.WorksMonitor{
		List:     p.worksList(),
		Identity: library.NewIdentity(p.library), Works: library.NewWorks(p.library),
		Desired: library.NewDesired(p.library), Categories: settingsview.Categories{Cache: p.cache},
		Libraries: settingsview.Categories{Cache: p.cache}, Remover: p.fileRemover(),
		DefaultProfileID: p.defaultQualityProfileID, ProfileFor: settingsview.Categories{Cache: p.cache}.ProfileFor,
		Clock: clock.NewSystem(), Logger: p.logger,
		Monitoring: workcatalog.MediaTypes{Registry: p.media}.MonitoringOf, GroupLabel: workcatalog.MediaTypes{Registry: p.media}.GroupLabel,
		Exclusions: library.NewExclusions(p.library), ScanHonoursExclusions: workcatalog.MediaTypes{Registry: p.media}.ScanHonoursExclusions,
	}
}

// fileRemover is ADR-53's own composed action, shared by the unwanted-files
// screen and by deleting an album with its files.
func (p *process) fileRemover() acquire.RemoveAndBlock {
	return acquire.RemoveAndBlock{
		Action: library.NewRemoveAndBlock(
			p.recycleBin(),
			library.NewBlockedContentStore(p.library), library.NewBlocklistStore(p.library),
			library.NewDesired(p.library), library.NewPhysical(p.library),
			settingsview.RootFolderPath(p.cache),
		),
		Physical: library.NewPhysical(p.library), Clock: clock.NewSystem(),
	}
}

// vanishedFiles is the one view of mass vanishes a full scan held back, for the root list and the health checks.
func (p *process) vanishedFiles() review.VanishedFiles {
	return review.VanishedFiles{
		Scans: library.NewScans(p.library), Physical: library.NewPhysical(p.library),
		Sweeps: p.mediaSweeps(), Cache: p.cache, Logger: p.logger,
	}
}

// arrSync is the *Arr import over the real stores: the API's import and preview, and the job that sends monitoring back.
func (p *process) arrSync() arrlink.ArrSync {
	return arrlink.ArrSync{
		SafeMode: p.config.SafeMode,
		Progress: arrlink.NewArrProgress(), Registry: p.media, Importers: p.arrImporters(), WorkFacets: workcatalog.MediaTypes{Registry: p.media}.WorkFacets,
		Cache: p.cache, Identity: library.NewIdentity(p.library), People: library.NewPeople(p.library),
		Imports: library.NewArrImports(p.library), Desired: library.NewDesired(p.library), Subscriptions: library.NewSubscriptions(p.library),
		Reverter: library.NewArrImportRevert(
			library.NewArrImports(p.library), library.NewIdentity(p.library),
			library.NewPeople(p.library), library.NewSubscriptions(p.library),
		),
		Clock: clock.NewSystem(), Lidarr: p.arrClientFactory(), Probe: p.arrProbeClientFactory(),
		Setup: arrlink.ArrSetup{Cache: p.cache, Clock: clock.NewSystem(), FS: p.fsys}, Links: library.NewArrLinks(p.library), Logger: p.logger,
		Favorites: library.NewFavorites(p.library, clock.NewSystem()),
		AfterFolders: func(ctx context.Context) {
			if _, err := p.enqueueLibraryScans(ctx); err != nil {
				p.logger.Warn("scan after a pull added root folders not started", slog.Any("error", err))
			}
		},
	}
}

// detectTranscodeHardware tries every GPU encoder once at start, off the serving path: each try runs ffmpeg.
func (p *process) detectTranscodeHardware(ctx context.Context) {
	for _, found := range p.transcoder.Detect(ctx) {
		p.logger.Info("transcode encoder", slog.String("accel", string(found.Accel)), slog.String("device", found.Device),
			slog.String("name", found.Name), slog.Bool("working", found.Working), slog.String("detail", found.Detail))
	}
	for _, row := range p.transcoder.DetectEncoders(ctx) {
		p.logger.Debug("transcode encoder matrix", slog.String("engine", string(row.Engine)), slog.String("codec", string(row.Codec)),
			slog.Bool("working", row.Working), slog.String("detail", row.Detail))
	}
}

// endOrphanedLibraries ends, once at startup, the records of libraries that no longer exist (a removal that was interrupted or made by an earlier build).
func (p *process) endOrphanedLibraries(ctx context.Context) {
	snapshot := p.cache.Snapshot()
	removed, err := library.NewCategoryRemovals(p.library).RemoveOrphans(context.WithoutCancel(ctx), snapshot.CategoryIDs(), snapshot.DetachedRootFolderIDs())
	if err != nil {
		p.logger.Warn("records of deleted libraries not ended", slog.Any("error", err))
		return
	}
	if removed.Works > 0 || removed.Files > 0 {
		p.logger.Info("ended the records of deleted libraries", slog.Int64("works", removed.Works), slog.Int64("files", removed.Files))
	}
}

// frameDecodeArgs is the GPU decode option for reading one video frame, under the player's hardware setting.
func (p *process) frameDecodeArgs() []string {
	policy := p.cache.Snapshot().StreamingSettings()
	return p.transcoder.FrameDecodeArgs(policy.Hardware, policy.Device)
}

// applyImageSettings sets the size and quality new pictures are made with from the stored figures.
func (p *process) applyImageSettings() {
	images := p.cache.Snapshot().ImageSettings()
	artwork.Configure(artwork.Options{FullEdge: int(images.CoverMaxEdge), Quality: int(images.CoverQuality), Format: artwork.Format(images.Format)})
	mediatool.ConfigurePreview(mediatool.PreviewOptions{MaxEdge: int(images.PreviewMaxEdge), Quality: int(images.PreviewQuality)})
}

// diskProbeInterval is the least time between two latency probes of one disk group.
const diskProbeInterval = 5 * time.Second

// playbackStallAfter is how long a conversion may send nothing, while the viewer is reading, before it is ended.
const playbackStallAfter = 45 * time.Second

// locksFor is the lock every caller that resolves a new title of this media type shares.
func (p *process) locksFor(mediaType string) *keyedlock.Locks {
	p.resolverLocksMu.Lock()
	defer p.resolverLocksMu.Unlock()
	if p.resolverLocks == nil {
		p.resolverLocks = map[string]*keyedlock.Locks{}
	}
	locks, found := p.resolverLocks[mediaType]
	if !found {
		locks = &keyedlock.Locks{}
		p.resolverLocks[mediaType] = locks
	}
	return locks
}

// now reads the process clock, the system one when a test built the process bare.
func (p *process) now() time.Time {
	if p.wall == nil {
		return clock.NewSystem().Now()
	}
	return p.wall.Now()
}

// partListingTypes are the media types that list wanted parts, whose dated parts the calendar shows.
func (p *process) partListingTypes() []string {
	var types []string
	for _, descriptor := range p.media.Descriptors() {
		if descriptor.WantedGrain == media.WantedParts {
			types = append(types, string(descriptor.Key))
		}
	}
	return types
}

// systemHealth is the health check set the System page and the health webhooks read.
func (p *process) systemHealth() monitoring.SystemHealth {
	return monitoring.SystemHealth{
		NodeStates: p.nodeStates, NodeWaiting: p.broker.Waiting, PeerFetches: library.NewPeers(p.library).ToCome,
		SafeMode: p.config.SafeMode, Pauses: p.pauses, Queued: library.NewAcquisitions(p.library).QueuedOn,
		Cache: p.cache, Acquisitions: library.NewAcquisitions(p.library), Vanished: p.vanishedFiles(), PeerRemovals: p.peerChecks, ClientQueues: func(ctx context.Context) ([]poll.ClientStatus, error) {
			_, statuses, err := p.pollJob().Queue(ctx)
			return statuses, err
		}, Registry: p.media,
		AboveRating: library.NewWorks(p.library).CountAboveRating, Paused: p.outbound().breaker.Paused,
		Media: p.tool, Findings: p.openFindings, ProbeFailures: library.NewPhysical(p.library).CountProbeFailures, Dangling: p.dangling, FollowsWithoutLibrary: library.NewSubscriptions(p.library).CountWithoutLibrary,
		Folders: p.cache.DownloadFolders, ReadDir: func(path string) error { _, err := p.fsys.ReadDir(path); return err }, Tasks: p.taskRegistry.All, TaskRuns: p.scheduleStates,
		Backups: backupSource{FS: p.fsys, Directory: p.config.Paths.BackupDir}, Now: clock.NewSystem().Now,
		BackupInterval: func(now time.Time) time.Duration {
			return jobs.CadenceInterval(p.cache.Snapshot().ScheduleCadences("backup", backupScheduleCron), backupScheduleCron, now)
		},
	}
}

// rootIDs are the ids of root folders, in the order given.
func rootIDs(folders []settings.RootFolder) []int64 {
	ids := make([]int64, len(folders))
	for index, folder := range folders {
		ids[index] = folder.ID
	}
	return ids
}

// categoryOfRoot answers the library a root folder serves, 0 when none does.
func (p *process) categoryOfRoot(rootFolderID int64) int64 {
	snapshot := p.cache.Snapshot()
	for _, category := range snapshot.Categories() {
		for _, root := range snapshot.RootFoldersForCategory(category.ID) {
			if root.ID == rootFolderID {
				return category.ID
			}
		}
	}
	return 0
}

// workAdding is adding to a library as the API does it, and as a sync with a paired instance does.
func (p *process) workAdding() webhookWorkAdder {
	return webhookWorkAdder{p: p, WorkAdder: workcatalog.WorkAdding{
		Categories: settingsview.Categories{Cache: p.cache},
		Adding:     workcatalog.MediaTypes{Registry: p.media}.AddingOf, AddKinds: workcatalog.MediaTypes{Registry: p.media}.AddKinds,
		Describing:  workcatalog.MediaTypes{Registry: p.media}.DescribingOf,
		AfterAdd:    func(ctx context.Context) { p.requestCategoryCounts(ctx) },
		Suggest:     p.suggester().ForCandidate,
		Placement:   p.addPlacement(),
		Forget:      library.NewRecommendations(p.library).ForgetExternalID,
		ListedNames: library.NewListAliases(p.library).NamesFor,
		KnownNames:  library.NewListAliases(p.library).EachName,
		Logger:      p.logger,
	}}
}

// unidentifiedResolver is the one way a person's choice places a file, from Review or from accepting a finding.
func (p *process) unidentifiedResolver() review.UnidentifiedResolver {
	return review.UnidentifiedResolver{
		Learned: library.NewLearned(p.library), Teach: p.teach(),
		Unidentified: library.NewUnidentified(p.library), Identity: library.NewIdentity(p.library), Attempts: library.NewAttempts(p.library), Cache: p.cache,
		PlacingFiles: workcatalog.MediaTypes{Registry: p.media}.PlacingFilesOf, Clock: clock.NewSystem(),
		Rematching: workcatalog.MediaTypes{Registry: p.media}.RematchingOf,
		Moves:      p.renameEngine(), FS: p.fsys, Objects: library.NewPhysical(p.library), Desired: library.NewDesired(p.library),
		Monitor: func(ctx context.Context, workID int64) error {
			_, err := p.worksMonitor().MonitorWork(ctx, workID, apiserver.MonitorScope{Monitored: true})
			return err
		},
	}
}
