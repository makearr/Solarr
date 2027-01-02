package apiserver

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/auth"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/events"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/httpx"
	"github.com/makearr/Solarr/internal/platform/iogate"
	"github.com/makearr/Solarr/internal/platform/logbuffer"
	"github.com/makearr/Solarr/internal/platform/procstat"
	"github.com/makearr/Solarr/internal/platform/transcode"
)

// APIPrefix is where every versioned endpoint lives (section 13.1).
const APIPrefix = "/api/v1"

// Timeouts that bound a request regardless of what a client does.
const timeFormat = time.RFC3339

const (
	readHeaderTimeout = 10 * time.Second
	writeTimeout      = 60 * time.Second
	idleTimeout       = 120 * time.Second
	shutdownGrace     = 30 * time.Second
)

// Config wires the server.
type Config struct {
	// Federation is the pairings with other instances; nil answers them with 503.
	Federation Federation
	// Cold is the hot set of cold-storage pairs; nil answers with 503.
	Cold ColdStorage
	Bind string
	Port int
	// BaseURL lets the API sit behind a reverse proxy on a subpath.
	BaseURL string
	Build   BuildInfo
	// SetupCode fixes the code a public address needs to claim a fresh install; empty makes a new one at each start.
	SetupCode string
	Checker   Checker
	Auth      AuthConfig
	// Nodes is optional: without it no worker node can register.
	Nodes *Nodes
	// Jobs is optional: a CLI command that only serves health has no queue.
	Jobs *jobs.Queue
	// Running and JobRegistry are optional: the running jobs the status bar shows, and their names.
	Running     *jobs.Running
	JobRegistry *jobs.Registry
	// Events is optional for the same reason.
	Events *events.Bus
	// Clock drives the SSE flush tick. Injected so a test can advance it
	// rather than sleeping (ADR-17).
	Clock  clock.Clock
	Logger *slog.Logger
	// Roots checks a candidate library root. Without it, adding one is refused.
	Roots RootChecker
	// WebUI serves the compiled interface. A handler, not an fs.FS, so this
	// package never learns how the interface is packaged.
	WebUI http.Handler
	// LibrarySize reads library counters for the dashboard. Optional: without it
	// the figures report zero rather than the page failing.
	LibrarySize LibrarySize
	// Timezone is the zone name TZ resolved to. time.Location reports "Local"
	// once time.Local is replaced, which tells a reader nothing.
	Timezone string
	// HostName is what an instance is called until a person names it.
	HostName string
	// Egress reports the public address. Optional.
	Egress EgressReporter
	// Works lists the library. Optional: without it, ListWorks answers 503.
	Works WorksReader
	// WorkDetail reads one work's full structural detail. Optional: without
	// it, GetWork answers 503.
	WorkDetail WorkDetailReader
	// Subtitles reads the subtitles of a work's files. Optional: without it the subtitle routes answer 503.
	Subtitles SubtitleService
	// Bazarr reads an existing Bazarr for the subtitle settings' import. Optional: without it those routes answer 503.
	Bazarr BazarrReader
	// WorksMonitor toggles monitored state at the album and part level
	// (section 19.6). Optional: without it, SetWorkMonitored/SetPartMonitored
	// answer 503.
	WorksMonitor WorksMonitor
	// WorkEditor backs an album's Edit dialog and the tag picker. Optional: without it they answer 503.
	WorkEditor WorkEditor
	// Search ranks the library by title. Optional: without it, Search answers 503.
	Search SearchReader
	// Unidentified lists F29's manual identification queue. Optional: without
	// it, ListUnidentified answers 503.
	Unidentified UnidentifiedReader
	// UnidentifiedResolver confirms a candidate for one queued file (section
	// 21.3). Optional: without it, ResolveUnidentified answers 503.
	UnidentifiedResolver UnidentifiedResolver
	// FileUser places a chosen file on a missing track; nil answers unavailable.
	FileUser FileUser
	// Artwork reads a work's cached cover art. Optional: without it,
	// GetWorkArtwork answers 503.
	Artwork ArtworkReader
	// FS and ImagesDir locate the on-disk cover art cache ArtworkJob writes to.
	// Required together with Artwork -- meaningless alone.
	FS        fsx.FS
	ImagesDir string
	// MediaCoverDir holds the pictures of library items; ImagesDir only what the library does not hold yet.
	MediaCoverDir string
	// PreviewsDir holds the preview pictures of videos; without it a preview is 404.
	PreviewsDir string
	// VideoPictures starts the on-demand preview and hash sweeps; optional.
	VideoPictures VideoPictures
	// DiscoverPool is Discover's recommendations; optional, without it the read API answers 404.
	DiscoverPool DiscoverPool
	// DiscoverRefresher queues the refresh of recommendations after a settings change; optional.
	DiscoverRefresher DiscoverRefresher
	DiscoverRows      DiscoverRows
	// DiscoverAutoAddPreviewer answers the auto-add preview; optional.
	DiscoverAutoAddPreviewer DiscoverAutoAddPreviewer
	// UnreadableFiles has the probe read again the files it gave up on; optional.
	UnreadableFiles UnreadableFiles
	// ConfigPath locates config.yml on disk. Optional: without it,
	// UpdateNetworkSettings writes only settings.db and never touches the
	// file, same as before ADR-58's precedence was revised (2026-09-12).
	ConfigPath string
	// People lists and reads people (ADR-32). Optional: without it, the people
	// endpoints answer 503.
	People PeopleReader
	// Organisations lists and reads labels, networks, studios and publishers. Optional: nil answers 503.
	Organisations OrganisationsReader
	// PersonRemover removes an artist. Optional: nil answers 503.
	PersonRemover PersonRemover
	// PersonEditor renames, edits and merges people. Optional: nil answers 503.
	PersonEditor PersonEditor
	// Follower follows people and organisations into libraries. Optional: nil answers 503.
	Follower Follower
	// IncompleteDiscographies feeds Discover's library-derived suggestions. Optional: nil answers 503.
	IncompleteDiscographies IncompleteDiscographies

	// HuntBudget answers the search budget's spending. Optional: nil answers 503.
	HuntBudget func(ctx context.Context) (HuntBudgetView, error)
	// DownloaderSpeeds answers each client's recent average speed. Optional: nil answers 503.
	DownloaderSpeeds func(ctx context.Context) ([]DownloaderSpeedView, error)
	// ImportDecisions answers a work's replacement decisions. Optional: nil answers 503.
	ImportDecisions func(ctx context.Context, workID int64) ([]ImportDecisionView, error)
	// Statistics reads a library's rolled-up figures. Optional: nil answers 503.
	Statistics StatisticsReader
	// IndexerUsage counts each indexer's recent requests. Optional.
	IndexerUsage func(ctx context.Context) (map[int64]IndexerUse, error)
	// QualityPreview counts what a proposed library quality would change. Optional: nil answers 503.
	QualityPreview QualityPreviewer
	// FileRates answers a library's video files for the Insights target-size section. Optional: nil answers 503.
	FileRates FileRates
	// Duplicates finds a library's likely copies. Optional: nil answers 503.
	Duplicates DuplicateReader
	// SimilarVideos finds a library's videos that look alike. Optional: nil answers 503.
	SimilarVideos SimilarVideoReader
	// RecycleBinContents lists and empties the recycle bins. Optional: nil answers 503.
	RecycleBinContents RecycleBinContents
	// DuplicateResolver keeps one copy of a track and links or recycles the others. Optional: nil answers 503.
	DuplicateResolver DuplicateResolver
	// Ignores keeps what people never want offered as missing. Optional.
	Ignores IgnoreStore
	// FileDefects lists and recycles the files the probe found broken. Optional.
	FileDefects FileDefects
	// Findings reads and acts on the library problems the checks found. Optional.
	Findings LibraryFindings
	// TagChanges is what the tag writer changed, and putting it back.
	TagChanges TagChanges
	// Retag moves an album's files to another of its releases.
	Retag Retag
	// Links previews and queues the linking of a library's identical copies. Optional: nil answers 503.
	Links LinkManager

	// ArtworkChoices browses and picks provider images. Optional: nil answers 503.
	ArtworkChoices ArtworkChoices

	// ArtistActions are the artist page's bulk verbs. Optional: nil answers 503.
	ArtistActions ArtistActions
	// WorkRefresher is a work's Refresh. Optional: nil answers 503.
	WorkRefresher WorkRefresher
	// Favorites keeps each user's hearts. Optional: nil answers 503.
	Favorites Favorites
	// Requests keeps the requests of users who may ask but not add. Optional: nil answers 503.
	Requests Requests
	// WorkExclusions lists and lifts "do not add it back". Optional: nil answers 503.
	WorkExclusions WorkExclusions
	// WantedParts is Wanted at the grain of a part. Optional: nil answers 503.
	WantedParts WantedPartsReader
	// ArrConnections reads a connection's indexers and download clients. Optional: nil answers 503.
	ArrConnections ArrConnections
	// BlockedContent lists and removes ADR-53 part 2's hash blocks. Optional:
	// without it, ListBlockedContent/RemoveBlockedContent answer 503.
	BlockedContent BlockedContentLister
	// Packs lists ADR-50's own detected packs (todo 4.11). Optional:
	// without it, ListPacks/GetPack answer 503.
	Packs PackLister
	// RemoveAndBlocker runs ADR-53 section 3's compound action. Optional:
	// without it, RemoveAndBlockFile answers 503.
	RemoveAndBlocker RemoveAndBlocker
	// ImportSessions lists ADR-48 import sessions and their units. Optional:
	// without it, ListImportSessions/GetImportSession/ListImportUnits answer
	// 503.
	ImportSessions ImportSessionLister
	// ImportInspector enqueues ADR-48's own inspection job. Optional: without
	// it, InspectImport answers 503.
	ImportInspector ImportInspector
	// MetadataProviderStatus says how a provider stands. Optional: without it every provider reads as answering.
	MetadataProviderStatus func(key string) MetadataProviderStatus
	// ResumeMetadataProvider asks a paused provider again now. Optional.
	ResumeMetadataProvider func(key string)
	// LibraryIdentifier asks again about a library's waiting files; nil answers 503.
	LibraryIdentifier LibraryIdentifier
	// Scans reports the library scans under way; nil answers 503.
	Scans ScanReader
	// FingerprintRetrier re-runs what a missing AcoustID key skipped, once one
	// is entered (D12). Optional: without it the key is still stored, and a full
	// rescan still recovers those files.
	FingerprintRetrier FingerprintRetrier
	// DrainStarter starts and stops ADR-51's own drain. Optional: without
	// it, DrainRootFolder/StopDrainingRootFolder answer 503.
	DrainStarter DrainStarter
	// WorkMover moves one work to another root folder. Optional: without it MoveWork answers 503.
	WorkMover WorkMover
	// LibraryMover moves or copies works to another library; nil answers 503.
	LibraryMover LibraryMover
	// LibrarySuggester checks libraries against their rules; nil answers 503 and no kind's rules.
	LibrarySuggester LibrarySuggester
	// LibraryChecks keeps the check's answers across restarts; nil holds them in memory only.
	LibraryChecks LibraryCheckStore
	// Usage keeps the recent process figures of this instance and its nodes; nil keeps none.
	Usage *procstat.History
	// FileWorks answers the items a file belongs to; nil lists files without a link to one.
	FileWorks func(ctx context.Context, mediaObjectID int64) ([]int64, error)
	// Franchises are the groups a provider puts works in. Optional: without it every library lists none.
	Franchises Franchises
	// Crossovers are events across works and one broadcast listed twice. Optional: without it, 503.
	Crossovers Crossovers
	// ReadingLists matches an uploaded reading list to a comic library. Optional: without it, 503.
	ReadingLists ReadingLists
	// WorkNumbering numbers a work by another of its sources' lists. Optional: without it, none is offered.
	WorkNumbering WorkNumbering
	// FileSettingPreviews counts the files a File Management option would write. Optional: without it, 503.
	FileSettingPreviews FileSettingPreviews
	// WorkCoverage edits what a held part stands for. Optional: without it, 503.
	WorkCoverage WorkCoverage
	// WorkReleaseFilters holds a series' own rules for the releases offered for it. Optional: without it, 503.
	WorkReleaseFilters WorkReleaseFilters
	// WorkNarrators holds an audiobook's wanted narrators. Optional: without it, 503.
	WorkNarrators WorkNarrators
	// TagPolicies holds what tags do beside release filters. Optional: without it, 503.
	TagPolicies TagPolicies
	// WorkMerger folds an album held twice into one. Optional: without it, MergeWork answers 503.
	WorkMerger WorkMerger
	// VanishedFiles reports and accepts a mass vanish a full scan held back. Optional: without it, roots report none
	// and AcceptVanishedFiles answers 503.
	VanishedFiles VanishedFiles
	// MoveJobs lists ADR-51 move jobs. Optional: without it, ListMoveJobs
	// answers 503.
	MoveJobs MoveJobLister
	// RenameStarter applies section 11.8's naming template to a root.
	// Optional: without it, RenameRootFolder answers 503.
	RenameStarter RenameStarter
	// Replanning has the planner look at a library again after a change of what it may hold; nil waits for its sweep.
	Replanning Replanning
	// NamingSchemes answers each media type's naming declaration. Optional: without it, the
	// naming endpoints answer 503.
	NamingSchemes NamingSchemes
	// Navigation resolves ADR-54's declared levels per media type. Optional:
	// without it, ListLibraries reports every library with no levels rather
	// than failing.
	Navigation NavigationProvider
	// MediaTypes says which media types have a module. Optional: without it every planned type is accepted.
	MediaTypes MediaTypeCatalog
	// LibraryTracks lists the Tracks navigation level (ADR-54). Optional:
	// without it, a work_part-entity level answers 503.
	LibraryTracks LibraryTracksReader
	// LibraryArtists lists the Artists navigation level (ADR-54). Optional:
	// without it, a person-entity level answers 503.
	LibraryArtists LibraryArtistsReader
	// DownloadRoots probes a candidate download folder; optional, without it AddDownloadFolder accepts the path unprobed.
	DownloadRoots DownloadFolderChecker
	// Scheduler exposes ADR-59's task registry, live settings and run-state
	// (todo 4.19). Optional: without it, the schedule endpoints answer 503.
	Scheduler Scheduler
	// CacheManager exposes ADR-60's cache budget, measurement and manual
	// clear (todo 4.19). Optional: without it, the cache endpoints answer
	// 503.
	CacheManager CacheManager
	// DatabaseAdmin serves the expert Database page. Optional: nil answers 503.
	DatabaseAdmin DatabaseAdmin
	// DiskManager serves the expert Disk page. Optional: nil answers 503.
	DiskManager DiskManager
	// TaskHistory answers the scheduler's heatmap of the last seven days. Optional.
	TaskHistory TaskHistory
	// SystemMetrics answers Manage > Statistics' charts of what Solarr measured of itself. Optional.
	SystemMetrics SystemMetrics
	// PlaybackTurns makes each read of a file served to a viewer a turn on its disk. Optional.
	PlaybackTurns iogate.Turns
	// ArrCompanion is told of each add when Solarr runs as an *Arr's companion. Optional.
	ArrCompanion ArrCompanion
	// AfterWrite is called after each API write that succeeded (a recycle, a removal, a setting), so state kept in RAM
	// can be copied to disk soon after. Optional; it must not block.
	AfterWrite func()
	// MemoryCopies serves the Cache page's RAM options. Optional: nil answers 503.
	MemoryCopies MemoryCopies
	// Playback finds the file the built-in player opens; Transcoder converts it. Both optional: without them the player answers 503.
	Playback   PlaybackLocator
	Transcoder *transcode.Service
	// ComicPages and ReadingPlaces serve the in-browser reader. Optional: nil answers 503.
	ComicPages    ComicPages
	ReadingPlaces ReadingPlaces
	// TranscodeItems is the conversion pipeline behind the transcode page. Optional: nil answers 503.
	TranscodeItems TranscodePipeline
	// DatabaseMemory reports each database's page cache; optional.
	DatabaseMemory DatabaseMemoryReader
	// WorkAdder looks works up and adds them (ADR-56). Optional: nil answers 503.
	WorkAdder WorkAdder
	// ImportLists previews, checks and runs import lists (ADR-38). Optional: nil leaves them unchecked, never previewed.
	ImportLists ImportListSync

	// SystemHealth supplies the health checks that need more than the settings
	// snapshot. Optional: nil means only the settings-derived checks are run.
	SystemHealth SystemHealthSource
	// HealthDismissals keeps dismissed warnings. Optional: nil dismisses nothing.
	HealthDismissals HealthDismissals

	// Blocklist reads and reverses section 10.11's failure memory.
	Blocklist Blocklist
	// History reads what happened to downloads: grabbed, imported, failed.
	History History
	// Timeline reads what happened to one work, from every record of it.
	Timeline Timeline
	// Orphans previews the clean-up of unclaimed downloads.
	Orphans OrphanPreviewer
	// Queue is optional: nil answers the queue as unavailable.
	Queue Queue

	// Backups lists and takes backups (ADR-15). Restoring stays offline.
	Backups Backups

	// LogReader answers the most recent log records.
	LogReader LogReader
	// Databases answers the databases' facts for a diagnostics bundle. Optional.
	Databases DatabaseInspector
	// Restores takes a backup from the web interface.
	Restores Restores
	// ConfigSecrets are config.yml's own secrets, struck out of a diagnostics bundle with the stored ones.
	ConfigSecrets []string

	// Calendar answers releases in a date window.
	Calendar CalendarReader
	// ReleaseWeeks lists a week's releases; nil answers 503.
	ReleaseWeeks ReleaseWeekReader
	ArrSync      ArrSync
	// MediaServerClients builds the client of a media server connection; nil leaves testing one unavailable.
	MediaServerClients MediaServerClients
	// AfterMediaServerDelete drops what is queued or stored for a deleted connection; nil does nothing.
	AfterMediaServerDelete func(ctx context.Context, serverID int64)
	// WatchState reads the watch state stored from media servers; nil hides it.
	WatchState WatchStateReads
	// SyncMediaServerPlayback queues a read of one connection's watch state.
	SyncMediaServerPlayback func(ctx context.Context, serverID int64) error
	// CategoryMerger moves what the library holds for one category to another; nil leaves merging unavailable.
	CategoryMerger CategoryMerger
	// CategoryRemover ends a deleted library's records in the library file; nil deletes only the settings.
	CategoryRemover CategoryRemover
	// FilesCounters answers the Manage > Files tab figures from the counters; nil leaves them unavailable.
	FilesCounters FilesCounters
	// LibraryHealth answers todo 4.8's own aggregate report (unprobed files,
	// unmatched files, incomplete works, roots near reserve, blocked hashes
	// found in the library). Optional: without it, the endpoint answers 503.
	LibraryHealth LibraryHealth
	// IndexerTester and DownloaderTester run todo 5.2's own "every connection
	// tested before it is accepted" against the real indexer/download client.
	IndexerTester IndexerTester
	// Prowlarr lists a Prowlarr's indexers to add from.
	Prowlarr         ProwlarrLister
	DownloaderTester DownloaderTester
	// DownloaderKinds are the download clients the user may add. Optional: without it none are listed, and a client
	// is checked only for an address.
	DownloaderKinds DownloaderKinds
	// IndexerKinds is the indexer catalog the user may add from. Optional: without it none is listed, and any impl
	// is accepted.
	IndexerKinds IndexerKinds
	// ProviderHidden says a custom descriptor switched the compiled provider off for new use (kind "metadata", "indexer" or
	// "download"); optional: without it nothing is hidden. Rows that exist keep working.
	ProviderHidden func(kind, key string) bool
	// ProviderTuned answers what a custom descriptor narrows of a compiled provider; optional.
	ProviderTuned func(kind, key string) ProviderTune
	// ProviderDefinitions administers the definition files (Settings > Providers); optional.
	ProviderDefinitions ProviderDefinitions
	// Webhooks administers the outgoing webhooks; optional.
	Webhooks Webhooks
	// LearnedRules lists and undoes what corrections taught; optional.
	LearnedRules LearnedRules
	// NameLists administers the alias and block lists; optional.
	NameLists NameLists
	// Rules administers the rules; optional.
	Rules Rules
	// InboundWebhooks administers and runs the incoming ones; optional.
	InboundWebhooks InboundWebhooks
	// ConfigExtras adds webhooks and definition files to the configuration export and import; optional.
	ConfigExtras ConfigExtras
	// CandidateSearcher is stage 5's own candidate pipeline (section 10.1/10.2).
	CandidateSearcher CandidateSearcher
	// RemoteImages serves provider pictures from the local cache. Optional: nil answers 503.
	RemoteImages RemoteImages
	// PictureWait is how long a request waits for a picture not yet cached; zero takes the default.
	PictureWait time.Duration
	// ImageCrops keeps the part of a picture to show. Optional: nil answers 503.
	ImageCrops ImageCrops
	// TVProviders reports and tests the TV metadata providers; without it those endpoints answer 503.
	TVProviders TVProviders
}

// Server is the HTTP listener. Everything stays an http.Handler (ADR-31), so
// nothing here owns the shape of the code.
type Server struct {
	// nodes is the worker node side; nil takes none.
	nodes *Nodes
	http  *http.Server
	// streams is cancelled when shutdown begins: an event stream never goes idle, so Shutdown would wait out its grace.
	streams      context.Context
	closeStreams context.CancelFunc
	router       chi.Router
	logger       *slog.Logger
	build        BuildInfo
	checker      Checker
	auth         AuthConfig
	jobs         *jobs.Queue
	running      *jobs.Running
	jobDefs      *jobs.Registry
	events       *events.Bus
	// logins limits failed sign-ins per client address.
	logins     *auth.LoginLimiter
	wall       clock.Clock
	webui      http.Handler
	roots      RootChecker
	address    string
	rootProbes rootProbes

	librarySize             LibrarySize
	timezone                string
	hostName                string
	egress                  EgressReporter
	works                   WorksReader
	workDetail              WorkDetailReader
	subtitles               SubtitleService
	bazarr                  BazarrReader
	worksMonitor            WorksMonitor
	workEditor              WorkEditor
	search                  SearchReader
	providerStatus          func(key string) MetadataProviderStatus
	resumeProvider          func(key string)
	libraryIdentifier       LibraryIdentifier
	scans                   ScanReader
	unidentified            UnidentifiedReader
	unidentifiedResolver    UnidentifiedResolver
	fileUser                FileUser
	artwork                 ArtworkReader
	fsys                    fsx.FS
	imagesDir               string
	mediaCoverDir           string
	previewsDir             string
	videoPictures           VideoPictures
	discoverRefresher       DiscoverRefresher
	discoverRows            DiscoverRows
	discoverPreviewer       DiscoverAutoAddPreviewer
	discoverPool            DiscoverPool
	unreadableFiles         UnreadableFiles
	configPath              string
	people                  PeopleReader
	organisations           OrganisationsReader
	personRemover           PersonRemover
	personEditor            PersonEditor
	follower                Follower
	artistActions           ArtistActions
	artworkChoices          ArtworkChoices
	indexerUsage            func(ctx context.Context) (map[int64]IndexerUse, error)
	statistics              StatisticsReader
	fileRates               FileRates
	qualityPreview          QualityPreviewer
	huntBudget              func(ctx context.Context) (HuntBudgetView, error)
	downloaderSpeeds        func(ctx context.Context) ([]DownloaderSpeedView, error)
	importDecisions         func(ctx context.Context, workID int64) ([]ImportDecisionView, error)
	duplicates              DuplicateReader
	similarVideos           SimilarVideoReader
	recycleContents         RecycleBinContents
	duplicateResolver       DuplicateResolver
	fileDefects             FileDefects
	findings                LibraryFindings
	federation              Federation
	cold                    ColdStorage
	tagChanges              TagChanges
	retag                   Retag
	ignores                 IgnoreStore
	links                   LinkManager
	incompleteDiscographies IncompleteDiscographies
	workRefresher           WorkRefresher
	workExclusions          WorkExclusions
	favorites               Favorites
	requests                Requests
	wantedParts             WantedPartsReader
	arrConnections          ArrConnections
	blockedContent          BlockedContentLister
	packs                   PackLister
	removeAndBlocker        RemoveAndBlocker
	importSessions          ImportSessionLister
	importInspector         ImportInspector
	fingerprintRetrier      FingerprintRetrier
	drainStarter            DrainStarter
	workMover               WorkMover
	libraryMover            LibraryMover
	librarySuggester        LibrarySuggester
	libraryChecks           *slowChecks[LibraryCheck]
	duplicateScans          *slowChecks[duplicateReport]
	vanishedFiles           VanishedFiles
	workMerger              WorkMerger
	workNumbering           WorkNumbering
	workReleaseFilters      WorkReleaseFilters
	workNarrators           WorkNarrators
	tagPolicies             TagPolicies
	workCoverage            WorkCoverage
	fileSettingPreviews     FileSettingPreviews
	crossovers              Crossovers
	readingLists            ReadingLists
	franchises              Franchises
	moveJobs                MoveJobLister
	renameStarter           RenameStarter
	replanning              Replanning
	namingSchemes           NamingSchemes
	navigation              NavigationProvider
	mediaTypes              MediaTypeCatalog
	releaseWeeks            ReleaseWeekReader
	libraryTracks           LibraryTracksReader
	libraryArtists          LibraryArtistsReader
	downloadRoots           DownloadFolderChecker
	scheduler               Scheduler
	cacheManager            CacheManager
	diskManager             DiskManager
	playbackTurns           iogate.Turns
	taskHistory             TaskHistory
	systemMetrics           SystemMetrics
	databaseAdmin           DatabaseAdmin
	arrCompanion            ArrCompanion
	afterWrite              func()
	memoryCopies            MemoryCopies
	playback                PlaybackLocator
	comicPages              ComicPages
	readingPlaces           ReadingPlaces
	transcoder              *transcode.Service
	transcodeItems          TranscodePipeline
	databaseMemory          DatabaseMemoryReader
	workAdder               WorkAdder
	importLists             ImportListSync
	arrSync                 ArrSync
	mediaServerClients      MediaServerClients
	afterMediaServerDelete  func(ctx context.Context, serverID int64)
	watchState              WatchStateReads
	syncMediaServerPlayback func(ctx context.Context, serverID int64) error
	categoryMerger          CategoryMerger
	categoryRemover         CategoryRemover
	filesCounters           FilesCounters
	libraryHealth           LibraryHealth
	systemHealth            SystemHealthSource
	healthDismissals        HealthDismissals
	blocklist               Blocklist
	history                 History
	timeline                Timeline
	orphans                 OrphanPreviewer
	queue                   Queue
	backups                 Backups
	logReader               LogReader
	clientErrorLimit        *windowLimiter
	databases               DatabaseInspector
	restores                Restores
	configSecrets           []string
	diagnostics             diagnostics
	calendar                CalendarReader
	indexerTester           IndexerTester
	prowlarr                ProwlarrLister
	downloaderTester        DownloaderTester
	downloaderKinds         DownloaderKinds
	indexerKinds            IndexerKinds
	providerHidden          func(kind, key string) bool
	providerTuned           func(kind, key string) ProviderTune
	providerDefinitions     ProviderDefinitions
	webhooks                Webhooks
	nameLists               NameLists
	learnedRules            LearnedRules
	rules                   Rules
	inbound                 InboundWebhooks
	configExtras            ConfigExtras
	inboundLimit            *windowLimiter
	tvProviders             TVProviders
	remoteImages            RemoteImages
	pictureWait             time.Duration
	failedPictures          sync.Map
	fileWorks               func(ctx context.Context, mediaObjectID int64) ([]int64, error)
	usage                   *procstat.History
	imageCropper            ImageCrops
	candidateSearcher       CandidateSearcher
	// effectivePort is the port actually bound at startup (ADR-58); a port changed on the Network screen needs a restart to match.
	effectivePort int
	// healthPath is exempt from ADR-58's IP allowlist so container healthchecks are never locked out; computed against BaseURL.
	healthPath string

	// ready gates /ready independently of the checks themselves, so the answer
	// is false while starting and false again the moment shutdown begins.
	ready atomic.Bool

	// claim serialises the unauthenticated first-run writes, so a request that found no account yet cannot act on
	// that once another request has created one.
	claim sync.Mutex
	// configMu serialises edits of config.yml.
	configMu sync.Mutex
	// setupCode is what a public address must send to claim an unclaimed install; empty once it was used or when
	// an account exists. Guarded by claim.
	setupCode string
}

// New builds a server. It does not listen until Start.
func New(config Config) (*Server, error) {
	if config.Checker == nil {
		return nil, errors.New("apiserver: a Checker is required")
	}
	if config.Logger == nil {
		config.Logger = slog.Default()
	}
	if config.Clock == nil {
		config.Clock = clock.NewSystem()
	}
	base := strings.TrimSuffix(config.BaseURL, "/")

	server := &Server{
		logger:  config.Logger,
		build:   config.Build,
		checker: config.Checker,
		auth:    config.Auth,
		nodes:   config.Nodes,
		logins:  auth.NewLoginLimiter(config.Clock),
		jobs:    config.Jobs,
		running: config.Running,
		jobDefs: config.JobRegistry,
		events:  config.Events,
		wall:    config.Clock,
		webui:   config.WebUI,
		roots:   config.Roots,

		librarySize:          config.LibrarySize,
		timezone:             config.Timezone,
		hostName:             config.HostName,
		egress:               config.Egress,
		works:                config.Works,
		workDetail:           config.WorkDetail,
		subtitles:            config.Subtitles,
		bazarr:               config.Bazarr,
		worksMonitor:         config.WorksMonitor,
		workEditor:           config.WorkEditor,
		search:               config.Search,
		providerStatus:       config.MetadataProviderStatus,
		resumeProvider:       config.ResumeMetadataProvider,
		libraryIdentifier:    config.LibraryIdentifier,
		scans:                config.Scans,
		unidentified:         config.Unidentified,
		unidentifiedResolver: config.UnidentifiedResolver,
		fileUser:             config.FileUser,
		artwork:              config.Artwork,
		fsys:                 config.FS,
		imagesDir:            config.ImagesDir,
		mediaCoverDir:        config.MediaCoverDir,
		previewsDir:          config.PreviewsDir,
		videoPictures:        config.VideoPictures,
		discoverRefresher:    config.DiscoverRefresher,
		discoverRows:         config.DiscoverRows,
		discoverPreviewer:    config.DiscoverAutoAddPreviewer,
		discoverPool:         config.DiscoverPool,
		unreadableFiles:      config.UnreadableFiles,
		configPath:           config.ConfigPath,
		people:               config.People,
		organisations:        config.Organisations,
		personRemover:        config.PersonRemover,
		personEditor:         config.PersonEditor,
		follower:             config.Follower,
		artistActions:        config.ArtistActions,
		artworkChoices:       config.ArtworkChoices,
		statistics:           config.Statistics,
		indexerUsage:         config.IndexerUsage,
		fileRates:            config.FileRates,
		qualityPreview:       config.QualityPreview,
		huntBudget:           config.HuntBudget,
		downloaderSpeeds:     config.DownloaderSpeeds,
		importDecisions:      config.ImportDecisions,
		duplicates:           config.Duplicates,
		similarVideos:        config.SimilarVideos,
		recycleContents:      config.RecycleBinContents,
		duplicateResolver:    config.DuplicateResolver,
		fileDefects:          config.FileDefects,
		findings:             config.Findings,
		tagChanges:           config.TagChanges, retag: config.Retag,
		federation:              config.Federation,
		cold:                    config.Cold,
		ignores:                 config.Ignores,
		links:                   config.Links,
		incompleteDiscographies: config.IncompleteDiscographies,
		workRefresher:           config.WorkRefresher,
		workExclusions:          config.WorkExclusions,
		favorites:               config.Favorites,
		requests:                config.Requests,
		wantedParts:             config.WantedParts,
		arrConnections:          config.ArrConnections,
		blockedContent:          config.BlockedContent,
		packs:                   config.Packs,
		removeAndBlocker:        config.RemoveAndBlocker,
		importSessions:          config.ImportSessions,
		importInspector:         config.ImportInspector,
		fingerprintRetrier:      config.FingerprintRetrier,
		drainStarter:            config.DrainStarter,
		workMover:               config.WorkMover,
		libraryMover:            config.LibraryMover,
		librarySuggester:        config.LibrarySuggester,
		fileWorks:               config.FileWorks,
		usage:                   config.Usage,
		vanishedFiles:           config.VanishedFiles,
		workMerger:              config.WorkMerger,
		workNumbering:           config.WorkNumbering,
		workReleaseFilters:      config.WorkReleaseFilters,
		workNarrators:           config.WorkNarrators,
		tagPolicies:             config.TagPolicies,
		workCoverage:            config.WorkCoverage,
		fileSettingPreviews:     config.FileSettingPreviews,
		crossovers:              config.Crossovers,
		readingLists:            config.ReadingLists,
		franchises:              config.Franchises,
		moveJobs:                config.MoveJobs,
		renameStarter:           config.RenameStarter,
		replanning:              config.Replanning,
		namingSchemes:           config.NamingSchemes,
		navigation:              config.Navigation,
		mediaTypes:              config.MediaTypes,
		libraryTracks:           config.LibraryTracks,
		libraryArtists:          config.LibraryArtists,
		downloadRoots:           config.DownloadRoots,
		scheduler:               config.Scheduler,
		cacheManager:            config.CacheManager,
		diskManager:             config.DiskManager,
		playbackTurns:           config.PlaybackTurns,
		taskHistory:             config.TaskHistory,
		systemMetrics:           config.SystemMetrics,
		databaseAdmin:           config.DatabaseAdmin,
		arrCompanion:            config.ArrCompanion,
		afterWrite:              config.AfterWrite,
		memoryCopies:            config.MemoryCopies,
		playback:                config.Playback,
		comicPages:              config.ComicPages,
		readingPlaces:           config.ReadingPlaces,
		watchState:              config.WatchState,
		transcoder:              config.Transcoder,
		transcodeItems:          config.TranscodeItems,
		databaseMemory:          config.DatabaseMemory,
		workAdder:               config.WorkAdder,
		importLists:             config.ImportLists,
		arrSync:                 config.ArrSync,
		mediaServerClients:      config.MediaServerClients,
		afterMediaServerDelete:  config.AfterMediaServerDelete,
		syncMediaServerPlayback: config.SyncMediaServerPlayback,
		categoryMerger:          config.CategoryMerger,
		categoryRemover:         config.CategoryRemover,
		filesCounters:           config.FilesCounters,
		libraryHealth:           config.LibraryHealth,
		systemHealth:            config.SystemHealth,
		healthDismissals:        config.HealthDismissals,
		blocklist:               config.Blocklist,
		history:                 config.History,
		timeline:                config.Timeline,
		orphans:                 config.Orphans,
		queue:                   config.Queue,
		backups:                 config.Backups,
		logReader:               config.LogReader,
		databases:               config.Databases,
		restores:                config.Restores,
		configSecrets:           config.ConfigSecrets,
		calendar:                config.Calendar,
		releaseWeeks:            config.ReleaseWeeks,
		indexerTester:           config.IndexerTester,
		prowlarr:                config.Prowlarr,
		downloaderTester:        config.DownloaderTester,
		downloaderKinds:         config.DownloaderKinds,
		indexerKinds:            config.IndexerKinds,
		providerHidden:          config.ProviderHidden,
		providerTuned:           config.ProviderTuned,
		providerDefinitions:     config.ProviderDefinitions,
		webhooks:                config.Webhooks,
		nameLists:               config.NameLists,
		learnedRules:            config.LearnedRules,
		rules:                   config.Rules,
		inbound:                 config.InboundWebhooks,
		configExtras:            config.ConfigExtras,
		inboundLimit:            newWindowLimiter(),
		clientErrorLimit:        newWindowLimiter(),
		candidateSearcher:       config.CandidateSearcher,
		tvProviders:             config.TVProviders,
		remoteImages:            config.RemoteImages,
		pictureWait:             cmp.Or(config.PictureWait, defaultPictureWait),
		imageCropper:            config.ImageCrops,
		effectivePort:           config.Port,
		setupCode:               config.SetupCode,
		healthPath:              base + APIPrefix + "/health",
		address:                 net.JoinHostPort(config.Bind, fmt.Sprint(config.Port)),
	}

	if server.auth.Settings != nil && len(server.auth.Settings.Snapshot().Users()) == 0 {
		if server.setupCode == "" {
			server.setupCode = newSetupCode()
		}
		server.logger.Info("setup code: a request from a public address needs it to create the first administrator",
			"setup_code", server.setupCode)
	}

	router := chi.NewRouter()
	router.Use(server.logRequest, server.recoverPanic, server.boundBody(requestBodyTimeout), server.ipAllowlist, server.securityHeaders, server.crossOrigin, server.userPriority, server.compress)
	// chi's defaults answer in plain text; section 13.1 says every error is problem+json with a
	// stable slug, and "every" includes the ones a client reaches by mistake.
	router.NotFound(server.handleNotFound)
	router.MethodNotAllowed(server.handleMethodNotAllowed)
	router.Route(base+APIPrefix, func(api chi.Router) {
		api.Use(server.openSealed)
		// Unauthenticated by design: an orchestrator has no credentials, and
		// AGPL section 13 obliges About to be reachable without logging in.
		api.Get("/health", server.GetHealth)
		api.Get("/ready", server.GetReady)
		api.Get("/about", server.GetAbout)
		api.Get("/about/license", server.GetAboutLicense)
		api.Get("/about/attribution", server.GetAboutAttribution)
		api.Post("/auth/login", server.Login)
		api.Post("/auth/logout", server.Logout)
		api.Get("/auth/transport-key", server.GetTransportKey)

		// Unauthenticated: before the first account there is nobody to authenticate (section 21.11), and with login off the same holds, so the wizard and UI can discover it.
		api.Get("/settings/auth", server.GetAuthPolicy)
		api.Put("/settings/auth", server.SetAuthPolicy)
		api.Get("/setup", server.GetSetupStatus)
		api.Post("/setup/admin", server.CreateFirstAdministrator)
		// Calendar clients cannot log in; the token in the URL is the credential (2026-09-19).
		api.Get("/calendar/feed.ics", server.routeCalendarFeedICS)
		// Incoming webhooks: the token is the credential, so no session (an outside tool has none).
		api.Post("/hooks/{id}", server.routeRunInboundWebhook)

		// Everything else needs an identity.
		wrapped := gen.ServerInterfaceWrapper{Handler: server, ErrorHandlerFunc: server.badParameter}
		api.Group(func(secured chi.Router) {
			secured.Use(server.authenticate)
			secured.Get("/me", server.GetMe)
			secured.Patch("/me/tier", server.SetMyTier)
			secured.Get("/me/preferences", server.GetMyPreferences)
			secured.Put("/me/preferences/{key}", wrapped.SetMyPreference)
			secured.Get("/me/apikeys", server.ListMyAPIKeys)
			secured.Post("/me/apikeys", server.CreateMyAPIKey)
			secured.Delete("/me/apikeys/{id}", wrapped.DeleteMyAPIKey)
			secured.Get("/me/apikeys/{id}/key", wrapped.RevealMyAPIKey)
			secured.Patch("/me/apikeys/{id}", wrapped.UpdateMyAPIKey)
			secured.Post("/me/apikeys/{id}/deactivate", wrapped.DeactivateMyAPIKey)
			secured.Post("/me/apikeys/{id}/reactivate", wrapped.ReactivateMyAPIKey)
			secured.Get("/me/calendar-feed", server.GetMyCalendarFeed)
			secured.Post("/me/calendar-feed", server.CreateMyCalendarFeed)
			secured.Delete("/me/calendar-feed", server.DeleteMyCalendarFeed)
			secured.Get("/dashboard", server.GetDashboard)
			secured.Get("/library/health", server.GetLibraryHealth)
			secured.Get("/system/health", server.GetSystemHealth)
			secured.Put("/system/health/{checkId}/dismissal", func(w http.ResponseWriter, r *http.Request) {
				server.DismissHealthCheck(w, r, chi.URLParam(r, "checkId"))
			})
			secured.Delete("/system/health/{checkId}/dismissal", func(w http.ResponseWriter, r *http.Request) {
				server.RestoreHealthCheck(w, r, chi.URLParam(r, "checkId"))
			})
			secured.Get("/system/instance", server.GetSystemInstance)
			secured.Patch("/system/instance", server.UpdateSystemInstance)
			secured.Get("/federation/hello", server.GetFederationHello)
			secured.Post("/node/register", server.RegisterNode)
			secured.Get("/node/roots", server.ListNodeRoots)
			secured.Post("/node/paths", server.ReportNodePaths)
			secured.Post("/node/poll", server.PollNode)
			secured.Post("/node/changes", server.ReportNodeChanges)
			secured.Post("/node/errands/{token}/progress", wrapped.ReportErrandProgress)
			secured.Post("/node/errands/{token}/parts", wrapped.SendErrandPart)
			secured.Post("/node/errands/{token}/result", wrapped.SendErrandResult)
			secured.Get("/node/errands/{token}/files/{name}", wrapped.GetErrandFile)
			secured.Put("/node/errands/{token}/files/{name}", wrapped.PutErrandFile)
			secured.Get("/nodes", server.ListNodes)
			secured.Get("/settings/nodes", wrapped.GetNodeSettings)
			secured.Put("/settings/nodes", wrapped.SaveNodeSettings)
			secured.Get("/nodes/{id}", wrapped.GetNode)
			secured.Patch("/nodes/{id}", wrapped.UpdateNode)
			secured.Delete("/nodes/{id}", wrapped.DeleteNode)
			secured.Post("/nodes/{id}/approve", wrapped.ApproveNode)
			secured.Post("/nodes/{id}/disable", wrapped.DisableNode)
			secured.Post("/nodes/{id}/pause", wrapped.PauseNode)
			secured.Post("/nodes/{id}/resume", wrapped.ResumeNode)
			secured.Post("/nodes/{id}/stop-work", wrapped.StopWorkNode)
			secured.Post("/nodes/{id}/detect", wrapped.DetectNode)
			secured.Put("/nodes/{id}/paths/{rootFolderId}", wrapped.SetNodePath)
			secured.Delete("/nodes/{id}/paths/{rootFolderId}", wrapped.ResetNodePath)
			secured.Post("/federation/offer", server.OfferFederationPairing)
			secured.Post("/federation/accepted", server.AcceptFederationPairing)
			secured.Post("/federation/link/poll", server.PollFederationLink)
			secured.Post("/federation/link/answer/{id}", wrapped.AnswerFederationLink)
			secured.Get("/federation/metadata", wrapped.GetFederationMetadata)
			secured.Get("/federation/libraries", server.ListFederationLibraries)
			secured.Post("/federation/facts", wrapped.LookupFederationFacts)
			secured.Get("/federation/files/{id}", wrapped.GetFederationFile)
			secured.Get("/federation/files/{id}/digest", wrapped.GetFederationFileDigest)
			secured.Post("/federation/files/{id}/proof", wrapped.LookFederationFileProof)
			secured.Post("/federation/have", wrapped.LookupFederationHave)
			secured.Get("/federation/previews/{id}/{kind}", wrapped.GetFederationPreview)
			secured.Get("/federation/metadata/entries", wrapped.ListFederationMetadata)
			secured.Get("/federation/pictures", wrapped.GetFederationPicture)
			secured.Get("/federation/libraries/{id}/sample", wrapped.SampleFederationLibrary)
			secured.Get("/federation/libraries/{id}/changes", wrapped.ListFederationChanges)
			secured.Post("/federation/libraries/{id}/works", wrapped.LookupFederationWorks)
			secured.Get("/federation/export", wrapped.ExportFederationSettings)
			secured.Get("/federation/users", wrapped.ListFederationUsers)
			secured.Get("/federation/accounts", server.ListFederationAccounts)
			secured.Get("/federation/libraries/{id}/playback", wrapped.ListFederationPlayback)
			secured.Get("/federation/libraries/{id}/removals", wrapped.ListFederationRemovals)
			secured.Get("/federation/libraries/{id}/followed", wrapped.ListFederationFollowed)
			secured.Post("/federation/libraries/{id}/notify", wrapped.NotifyFederationChange)
			secured.Get("/peers", server.ListPeers)
			secured.Get("/peers/{id}/detail", wrapped.GetPeerDetail)
			secured.Post("/peers/{id}/detect", wrapped.DetectPeer)
			secured.Post("/peers/{id}/sync", wrapped.SyncPeer)
			secured.Post("/peers/{id}/migrate", wrapped.MigratePeer)
			secured.Get("/peers/{id}/migrate", wrapped.GetPeerMigration)
			secured.Get("/peers/{id}/compare", wrapped.ComparePeerLibrary)
			secured.Get("/peers/{id}/skipped", wrapped.ListPeerSkipped)
			secured.Post("/peers/{id}/skipped", wrapped.AddPeerSkippedAgain)
			secured.Get("/peers/transfers", wrapped.ListPeerTransfers)
			secured.Post("/peers/transfers/retry", wrapped.RetryPeerTransfers)
			secured.Get("/peers/{id}/users", wrapped.ListPeerUsers)
			secured.Get("/peers/{id}/libraries/{library_id}/cold", wrapped.PreviewColdStorage)
			secured.Get("/cold/holders", wrapped.ListColdHolders)
			secured.Get("/works/{id}/pin", wrapped.GetWorkPin)
			secured.Put("/works/{id}/pin", wrapped.SetWorkPin)
			secured.Put("/peers/{id}/users/{peer_user_id}", wrapped.SetPeerUser)
			secured.Post("/peers/{id}/users/{peer_user_id}/role", wrapped.AcceptPeerRole)
			secured.Post("/peers/{id}/libraries/{library_id}/removals", wrapped.DecidePeerRemovals)
			secured.Put("/peers/{id}/folders/{root_id}", wrapped.SetPeerFolder)
			secured.Delete("/peers/{id}/folders/{root_id}", wrapped.ResetPeerFolder)
			secured.Put("/peers/{id}/libraries/{library_id}", wrapped.LinkPeerLibrary)
			secured.Delete("/peers/{id}/libraries/{library_id}", wrapped.UnlinkPeerLibrary)
			secured.Post("/peers", server.AddPeer)
			secured.Patch("/peers/{id}", wrapped.UpdatePeer)
			secured.Delete("/peers/{id}", wrapped.RemovePeer)
			secured.Post("/peers/{id}/approve", wrapped.ApprovePeer)
			secured.Post("/peers/{id}/enable", wrapped.EnablePeer)
			secured.Post("/peers/{id}/disable", wrapped.DisablePeer)
			secured.Get("/calendar", server.routeListCalendar)
			secured.Get("/calendar/dates", server.routeListCalendarDates)
			secured.Get("/calendar/on-this-day", wrapped.ListOnThisDay)
			secured.Get("/calendar/releases", wrapped.ListWeekReleases)
			secured.Get("/system/logs", server.routeListLogs)
			secured.Get("/system/logs/problems", server.ListLogProblems)
			secured.Post("/system/logs/problems/{id}/reviewed", server.routeReviewLogProblem)
			secured.Post("/system/logs/client", server.ReportClientError)
			secured.Post("/system/diagnostics", server.BuildDiagnostics)
			secured.Get("/system/diagnostics/{id}", server.routeDownloadDiagnostics)
			secured.Get("/system/backups", server.ListBackups)
			secured.Post("/system/backups", server.RunBackupNow)
			secured.Get("/system/backups/latest", server.DownloadLatestBackup)
			secured.Get("/system/backups/latest-without-key", server.DownloadBackupWithoutKey)
			secured.Get("/system/restore", server.GetRestore)
			secured.Post("/system/restore", server.ScheduleRestore)
			secured.Delete("/system/restore", server.CancelRestore)
			secured.Put("/system/restore/upload", wrapped.UploadRestore)
			secured.Post("/system/restore/check", server.CheckRestore)
			secured.Get("/blocklist", server.routeListBlocklist)
			secured.Get("/history", server.routeListHistory)
			secured.Delete("/blocklist/{id}", wrapped.RemoveBlocklistEntry)
			secured.Get("/queue", server.routeListQueue)
			secured.Delete("/queue/{id}", server.routeRemoveQueueItem)
			secured.Post("/queue/clients/{id}/{action}", server.routeSetQueueClientPaused)
			secured.Get("/system/egress", server.GetEgress)
			secured.Get("/system/usage", server.GetSystemUsage)
			secured.Get("/system/activity", server.GetActivity)
			secured.Post("/system/activity/{jobId}/stop", wrapped.StopActivity)
			secured.Get("/jobs", server.routeListJobs)
			secured.Get("/works", server.routeListWorks)
			secured.Get("/works/{id}", wrapped.GetWork)
			secured.Post("/works/bulk/monitor", server.BulkSetWorkMonitored)
			secured.Post("/works/bulk/edit", server.BulkEditWorks)
			secured.Post("/works/bulk/library", server.BulkMoveWorksToLibrary)
			secured.Post("/works/{id}/monitor", wrapped.SetWorkMonitored)
			secured.Get("/works/{id}/edit", wrapped.GetWorkEdit)
			secured.Put("/works/{id}/edit", wrapped.SaveWorkEdit)
			secured.Get("/tags", func(w http.ResponseWriter, r *http.Request) {
				var params gen.ListTagsParams
				if r.URL.Query().Has("genre_tree") {
					genreTree := r.URL.Query().Get("genre_tree")
					params.GenreTree = &genreTree
				}
				server.ListTags(w, r, params)
			})
			secured.Post("/tags", server.CreateTag)
			secured.Get("/categories/{id}/tags", server.routeListLibraryTags)
			secured.Put("/tags/{id}", server.withTagID(server.EditTag))
			secured.Delete("/tags/{id}", server.withTagID(server.DeleteTag))
			secured.Post("/tags/{id}/block", server.withTagID(server.BlockTag))
			secured.Get("/tags/blocked", server.ListBlockedTags)
			secured.Delete("/tags/blocked", server.routeUnblockTag)
			secured.Post("/tags/{id}/merge", server.withTagID(server.MergeTag))
			secured.Post("/works/{id}/remove", wrapped.RemoveWork)
			secured.Get("/duplicate-works", wrapped.ListDuplicateWorks)
			secured.Post("/duplicate-works/resolve", server.ResolveDuplicateWorks)
			secured.Get("/works/{id}/merge-suggestion", func(w http.ResponseWriter, r *http.Request) {
				server.routeWorkID(w, r, server.GetWorkMergeSuggestion)
			})
			secured.Post("/works/{id}/merge", func(w http.ResponseWriter, r *http.Request) { server.routeWorkID(w, r, server.MergeWork) })
			secured.Get("/works/{id}/merges", func(w http.ResponseWriter, r *http.Request) { server.routeWorkID(w, r, server.ListWorkMerges) })
			secured.Post("/works/{id}/merges/{merge_id}/undo", server.routeUndoWorkMerge)
			secured.Get("/franchises", server.routeListFranchises)
			secured.Post("/franchises", server.CreateFranchise)
			secured.Post("/franchises/duplicates", server.MergeDuplicateFranchises)
			secured.Get("/franchises/{id}", server.routeGetFranchise)
			secured.Post("/franchises/{id}/links", wrapped.LinkFranchise)
			secured.Delete("/franchises/{id}/links", server.routeUnlinkFranchise)
			secured.Patch("/franchises/{id}", server.routeRenameFranchise)
			secured.Delete("/franchises/{id}", server.routeDeleteFranchise)
			secured.Put("/franchises/{id}/members/{workId}", server.routeFranchiseMember(true))
			secured.Delete("/franchises/{id}/members/{workId}", server.routeFranchiseMember(false))
			secured.Post("/franchises/{id}/monitor", server.routeMonitorFranchise)
			secured.Get("/crossovers", server.routeListCrossovers)
			secured.Post("/crossovers", server.CreateCrossover)
			secured.Get("/crossovers/{id}", func(w http.ResponseWriter, r *http.Request) { server.routeCrossoverID(w, r, server.GetCrossover) })
			secured.Put("/crossovers/{id}", func(w http.ResponseWriter, r *http.Request) { server.routeCrossoverID(w, r, server.UpdateCrossover) })
			secured.Delete("/crossovers/{id}", func(w http.ResponseWriter, r *http.Request) { server.routeCrossoverID(w, r, server.DeleteCrossover) })
			secured.Post("/crossovers/{id}/monitor", func(w http.ResponseWriter, r *http.Request) { server.routeCrossoverID(w, r, server.MonitorCrossover) })
			secured.Get("/works/{id}/franchises", server.routeListWorkFranchises)
			secured.Get("/works/{id}/crossovers", func(w http.ResponseWriter, r *http.Request) { server.routeCrossoverID(w, r, server.GetWorkCrossovers) })
			secured.Post("/parts/{id}/same-content", func(w http.ResponseWriter, r *http.Request) { server.routeCrossoverID(w, r, server.LinkSameContent) })
			secured.Delete("/parts/{id}/same-content", server.routeUnlinkSameContent)
			secured.Post("/parts/{id}/not-same", func(w http.ResponseWriter, r *http.Request) { server.routeCrossoverID(w, r, server.MarkNotSameContent) })
			secured.Get("/works/{id}/numbering", func(w http.ResponseWriter, r *http.Request) { server.routeWorkID(w, r, server.GetWorkNumbering) })
			secured.Get("/works/{id}/coverage", func(w http.ResponseWriter, r *http.Request) { server.routeWorkID(w, r, server.GetWorkCoverage) })
			secured.Put("/works/{id}/coverage", func(w http.ResponseWriter, r *http.Request) { server.routeWorkID(w, r, server.SetWorkCoverage) })
			secured.Get("/works/{id}/release-filters", func(w http.ResponseWriter, r *http.Request) { server.routeWorkID(w, r, server.GetWorkReleaseFilters) })
			secured.Get("/works/{id}/narrators", wrapped.GetWorkNarrators)
			secured.Put("/works/{id}/narrators", wrapped.SetWorkNarrators)
			secured.Put("/works/{id}/release-filters", func(w http.ResponseWriter, r *http.Request) { server.routeWorkID(w, r, server.SetWorkReleaseFilters) })
			secured.Post("/works/{id}/numbering", func(w http.ResponseWriter, r *http.Request) { server.routeWorkID(w, r, server.SetWorkNumbering) })
			secured.Post("/works/{id}/parts/{partId}/remove", wrapped.RemovePart)
			secured.Get("/categories/{id}/metadata-sources", wrapped.GetLibraryMetadataSources)
			secured.Put("/categories/{id}/metadata-sources", wrapped.SetLibraryMetadataSources)
			secured.Get("/categories/{id}/release-types", wrapped.GetLibraryReleaseTypes)
			secured.Put("/categories/{id}/release-types", wrapped.SetLibraryReleaseTypes)
			secured.Get("/libraries/{id}/settings", wrapped.GetLibrarySettings)
			secured.Patch("/libraries/{id}/settings", wrapped.PatchLibrarySettings)
			secured.Get("/categories/{id}/quality", wrapped.GetLibraryQuality)
			secured.Put("/categories/{id}/quality", wrapped.SetLibraryQuality)
			secured.Post("/categories/{id}/quality/preview", wrapped.PreviewLibraryQuality)
			secured.Get("/categories/{id}/naming", wrapped.GetLibraryNaming)
			secured.Put("/categories/{id}/naming", wrapped.SetLibraryNaming)
			secured.Post("/categories/{id}/reading-list", wrapped.PreviewReadingList)
			secured.Get("/categories/{id}/file-settings/{key}/preview", wrapped.PreviewLibraryFileSetting)
			secured.Get("/categories/{id}/file-management", wrapped.GetLibraryFileManagement)
			secured.Put("/categories/{id}/file-management", wrapped.SetLibraryFileManagement)
			secured.Get("/categories/{id}/tagging", wrapped.GetLibraryTagging)
			secured.Put("/categories/{id}/tagging", wrapped.SetLibraryTagging)
			secured.Post("/categories/{id}/naming/examples", wrapped.PreviewLibraryNaming)
			secured.Post("/categories/{id}/rename", wrapped.RenameLibrary)
			secured.Post("/works/{id}/parts/{partId}/wanted", wrapped.SetTrackWanted)
			secured.Get("/works/{id}/parts", server.routeListWorkParts)
			secured.Get("/works/{id}/file-details", server.routeGetWorkFileDetails)
			secured.Get("/works/{id}/subtitles", server.routeGetWorkSubtitles)
			secured.Get("/works/{id}/subtitles/search", wrapped.SearchSubtitles)
			secured.Post("/works/{id}/subtitles/download", wrapped.DownloadSubtitle)
			secured.Post("/works/{id}/subtitles/block", wrapped.BlockSubtitle)
			secured.Get("/categories/{id}/subtitles/missing", wrapped.GetMissingSubtitles)
			secured.Get("/subtitles/missing", wrapped.ListSubtitlesMissing)
			secured.Get("/settings/subtitles", server.GetSubtitleSettings)
			secured.Put("/settings/subtitles/providers/{provider}", wrapped.SetSubtitleProvider)
			secured.Put("/settings/subtitles/libraries/{category_id}", wrapped.SetSubtitleLibrary)
			secured.Post("/settings/subtitles/bazarr/read", server.ReadBazarr)
			secured.Post("/settings/subtitles/bazarr/apply", server.ApplyBazarr)
			secured.Get("/works/{id}/artwork", server.routeGetWorkArtwork)
			secured.Put("/works/{id}/artwork", wrapped.ChooseWorkArtwork)
			secured.Get("/works/{id}/artwork/options", wrapped.GetWorkArtworkOptions)
			secured.Get("/works/{id}/candidates", server.routeListWorkCandidates)
			secured.Get("/works/{id}/import-decisions", func(w http.ResponseWriter, r *http.Request) {
				if id, err := parsePathID(w, server, r, "id", "a work id must be a number"); err == nil {
					server.ListWorkImportDecisions(w, r, id)
				}
			})
			secured.Post("/works/{id}/candidates/{decisionId}/send", server.routeSendCandidate)
			secured.Post("/works/{id}/candidates/{decisionId}/blocklist", server.routeBlocklistCandidate)
			secured.Post("/works/{id}/search", server.routeSearchWork)
			secured.Post("/works/{id}/grab", server.routeGrabWork)
			secured.Post("/works/{id}/request-search", wrapped.RequestWorkSearch)
			secured.Post("/works/{id}/refresh", wrapped.RefreshWork)
			secured.Get("/wanted/parts", server.routeListWantedParts)
			secured.Get("/wanted/causes", wrapped.ListWantedCauses)
			secured.Get("/wanted/near-misses", wrapped.ListNearMisses)
			secured.Get("/works/{id}/timeline", wrapped.ListWorkTimeline)
			secured.Get("/images/remote", server.routeGetRemoteImage)
			secured.Get("/requests", server.routeListRequests)
			secured.Post("/requests/{id}/approve", server.routeRequestDecision(server.ApproveRequest))
			secured.Post("/requests/{id}/decline", server.routeRequestDecision(server.DeclineRequest))
			secured.Get("/favorites", server.routeListFavorites)
			secured.Put("/favorites/{subjectType}/{id}", server.routeFavorite(true))
			secured.Delete("/favorites/{subjectType}/{id}", server.routeFavorite(false))
			secured.Get("/works/exclusions", server.routeListWorkExclusions)
			secured.Delete("/works/exclusions", server.routeRemoveWorkExclusion)
			secured.Get("/works/lookup", server.routeLookupWorks)
			secured.Get("/works/describe", server.routeDescribeWork)
			secured.Post("/works", server.AddWork)
			secured.Get("/learned-rules", wrapped.ListLearnedRules)
			secured.Delete("/learned-rules/{id}", wrapped.DeleteLearnedRule)
			secured.Post("/learned-rules/{id}/answer", wrapped.AnswerLearnedRule)
			secured.Get("/name-lists", wrapped.ListNameLists)
			secured.Post("/name-lists", server.AddNameList)
			secured.Get("/name-lists/export", wrapped.ExportNameList)
			secured.Post("/name-lists/import", server.ImportNameList)
			secured.Put("/name-lists/{id}", wrapped.UpdateNameList)
			secured.Delete("/name-lists/{id}", wrapped.DeleteNameList)
			secured.Post("/name-lists/{id}/refresh", wrapped.RefreshNameList)
			secured.Get("/alias-entries", wrapped.ListAliasEntries)
			secured.Post("/alias-entries", server.AddAliasEntry)
			secured.Put("/alias-entries/{id}", wrapped.UpdateAliasEntry)
			secured.Delete("/alias-entries/{id}", wrapped.DeleteAliasEntry)
			secured.Get("/block-entries", wrapped.ListBlockEntries)
			secured.Post("/block-entries", server.AddBlockEntry)
			secured.Put("/block-entries/{id}", wrapped.UpdateBlockEntry)
			secured.Delete("/block-entries/{id}", wrapped.DeleteBlockEntry)
			secured.Get("/webhooks", server.ListWebhooks)
			secured.Post("/webhooks", server.AddWebhook)
			secured.Get("/webhooks/events", server.ListWebhookEvents)
			secured.Put("/webhooks/{id}", wrapped.UpdateWebhook)
			secured.Delete("/webhooks/{id}", wrapped.DeleteWebhook)
			secured.Post("/webhooks/{id}/test", wrapped.TestWebhook)
			secured.Get("/webhooks/{id}/pending", wrapped.ListWebhookPending)
			secured.Get("/rules", server.ListRules)
			secured.Post("/rules", server.AddRule)
			secured.Post("/rules/preview", server.PreviewRule)
			secured.Put("/rules/{id}", wrapped.UpdateRule)
			secured.Delete("/rules/{id}", wrapped.DeleteRule)
			secured.Get("/rules/{id}/runs", wrapped.ListRuleRuns)
			secured.Get("/incoming-webhooks", server.ListInboundWebhooks)
			secured.Post("/incoming-webhooks", server.AddInboundWebhook)
			secured.Put("/incoming-webhooks/{id}", wrapped.UpdateInboundWebhook)
			secured.Delete("/incoming-webhooks/{id}", wrapped.DeleteInboundWebhook)
			secured.Post("/incoming-webhooks/{id}/token", wrapped.RotateInboundWebhookToken)
			secured.Get("/provider-definitions", wrapped.ListProviderDefinitions)
			secured.Post("/provider-definitions/reload", server.ReloadProviderDefinitions)
			secured.Get("/provider-definitions/{kind}/{key}", wrapped.GetProviderDefinition)
			secured.Put("/provider-definitions/{kind}/{key}", wrapped.PutProviderDefinition)
			secured.Delete("/provider-definitions/{kind}/{key}", wrapped.DeleteProviderDefinition)
			secured.Post("/provider-definitions/{kind}/{key}/enable", wrapped.EnableProviderDefinition)
			secured.Post("/provider-definitions/{kind}/{key}/disable", wrapped.DisableProviderDefinition)
			secured.Put("/provider-definitions/{kind}/{key}/settings", wrapped.PutProviderDefinitionSettings)
			secured.Post("/provider-definitions/{kind}/{key}/test", wrapped.TestProviderDefinition)
			secured.Get("/media-servers/kinds", server.ListMediaServerKinds)
			secured.Get("/media-servers", server.ListMediaServers)
			secured.Post("/media-servers", server.AddMediaServer)
			secured.Post("/media-servers/test", server.TestMediaServer)
			secured.Get("/media-servers/{id}", wrapped.GetMediaServer)
			secured.Put("/media-servers/{id}", wrapped.UpdateMediaServer)
			secured.Delete("/media-servers/{id}", wrapped.DeleteMediaServer)
			secured.Get("/media-servers/{id}/libraries", wrapped.ListMediaServerLibraries)
			secured.Put("/media-servers/{id}/libraries", wrapped.SetMediaServerLibraries)
			secured.Put("/media-servers/{id}/paths", wrapped.SetMediaServerPaths)
			secured.Put("/media-servers/{id}/users", wrapped.SetMediaServerUsers)
			secured.Post("/media-servers/{id}/sync-playback", wrapped.SyncMediaServerPlayback)
			secured.Get("/works/{id}/playback", wrapped.GetWorkPlayback)
			secured.Get("/libraries/{id}/watched", wrapped.ListWatchedWorks)
			secured.Post("/libraries/{id}/watched/recycle", wrapped.RecycleWatchedWorks)
			secured.Get("/arr/instances", server.ListArrInstances)
			secured.Post("/arr/instances", server.AddArrInstance)
			secured.Post("/arr/test", wrapped.TestArrConnection)
			secured.Post("/arr/discover", wrapped.DiscoverArrServices)
			secured.Patch("/arr/instances/{id}", wrapped.UpdateArrInstance)
			secured.Delete("/arr/instances/{id}", wrapped.DeleteArrInstance)
			secured.Post("/arr/instances/{id}/apikey", wrapped.SetArrInstanceKey)
			secured.Post("/arr/instances/{id}/sync", wrapped.SyncArrInstance)
			secured.Post("/arr/instances/{id}/preview", wrapped.PreviewArrImport)
			secured.Get("/arr/instances/{id}/preview/progress", wrapped.GetArrPreviewProgress)
			secured.Post("/arr/instances/{id}/push", wrapped.PushArrMonitoring)
			secured.Get("/arr/instances/{id}/rootfolders", wrapped.ListArrInstanceRootFolders)
			secured.Get("/arr/instances/{id}/indexers", wrapped.ListArrInstanceIndexers)
			secured.Post("/arr/instances/{id}/indexers", wrapped.UseArrInstanceIndexers)
			secured.Get("/arr/instances/{id}/prowlarr-sync", server.routeArrInstanceSync)
			secured.Put("/arr/instances/{id}/prowlarr-sync", server.routeArrInstanceSync)
			secured.Post("/arr/instances/{id}/prowlarr-sync", server.routeArrInstanceSync)
			secured.Get("/arr/instances/{id}/pull", server.routeArrInstancePull)
			secured.Put("/arr/instances/{id}/pull", server.routeArrInstancePull)
			secured.Post("/arr/instances/{id}/pull", server.routeArrInstancePull)
			secured.Get("/arr/instances/{id}/downloadclients", wrapped.ListArrInstanceDownloadClients)
			secured.Get("/arr/imports", server.routeListArrImports)
			secured.Get("/arr/imports/{id}", wrapped.GetArrImport)
			secured.Post("/arr/imports/{id}/revert", wrapped.RevertArrImport)
			secured.Get("/proxies", server.ListProxies)
			secured.Post("/proxies", server.AddProxy)
			secured.Put("/proxies/{id}", wrapped.UpdateProxy)
			secured.Delete("/proxies/{id}", wrapped.DeleteProxy)
			secured.Get("/indexers", server.ListIndexers)
			secured.Post("/indexers", server.AddIndexer)
			secured.Post("/indexers/prowlarr", server.ListProwlarrIndexers)
			secured.Get("/indexers/schema", server.ListIndexerKinds)
			secured.Post("/indexers/test", server.TestIndexerConfig)
			secured.Post("/indexers/{id}/companion", wrapped.AddIndexerCompanion)
			secured.Patch("/indexers/{id}", wrapped.UpdateIndexer)
			secured.Delete("/indexers/{id}", wrapped.DeleteIndexer)
			secured.Post("/indexers/{id}/apikey", wrapped.SetIndexerAPIKey)
			secured.Post("/indexers/{id}/use-upstream", wrapped.UseIndexerUpstream)
			secured.Post("/indexers/{id}/test", wrapped.TestIndexer)
			secured.Get("/downloaders", server.ListDownloaders)
			secured.Post("/downloaders", server.AddDownloader)
			secured.Get("/downloaders/schema", server.ListDownloaderKinds)
			secured.Get("/scheduler/pools", server.GetPoolSizes)
			secured.Put("/scheduler/pools", server.SetPoolSize)
			secured.Get("/downloaders/queue-limit", server.GetReadyQueueLimit)
			secured.Put("/downloaders/queue-limit", server.SetReadyQueueLimit)
			secured.Post("/downloaders/{id}/companion", wrapped.AddDownloaderCompanion)
			secured.Post("/downloaders/test", server.TestDownloaderConfig)
			secured.Patch("/downloaders/{id}", server.routeUpdateDownloader)
			secured.Delete("/downloaders/{id}", wrapped.DeleteDownloader)
			secured.Post("/downloaders/{id}/credentials", wrapped.SetDownloaderCredentials)
			secured.Post("/downloaders/{id}/test", wrapped.TestDownloader)
			secured.Get("/library/unidentified", server.routeListUnidentified)
			secured.Post("/library/unidentified/{mediaObjectId}/resolve", wrapped.ResolveUnidentified)
			secured.Post("/library/unidentified/{mediaObjectId}/not-media", wrapped.MarkUnidentifiedNotMedia)
			secured.Post("/library/unidentified/{mediaObjectId}/move", wrapped.MoveUnidentified)
			secured.Post("/library/unmatch", wrapped.UnmatchFolder)
			secured.Get("/library/unidentified/{mediaObjectId}/attempts", wrapped.ListIdentificationAttempts)
			secured.Get("/search", server.routeSearch)
			secured.Post("/score/simulate", server.SimulateScore)
			secured.Get("/mediatypes", server.ListMediaTypes)
			secured.Get("/libraries", server.ListLibraries)
			secured.Put("/libraries/{id}/last-level", wrapped.SetLibraryLastLevel)
			secured.Post("/libraries/{id}/identify-again", wrapped.IdentifyLibraryAgain)
			secured.Get("/scans", server.ListScans)
			secured.Get("/libraries/{id}/import-lists", wrapped.ListImportLists)
			secured.Post("/libraries/{id}/import-lists", wrapped.CreateImportList)
			secured.Get("/libraries/{id}/import-list-types", wrapped.ListImportListTypes)
			secured.Patch("/import-lists/{id}", wrapped.UpdateImportList)
			secured.Post("/import-lists/{id}/preview", wrapped.PreviewImportList)
			secured.Post("/import-lists/{id}/run", wrapped.RunImportList)
			secured.Delete("/import-lists/{id}", wrapped.DeleteImportList)
			secured.Get("/libraries/{id}/{level}", server.routeListLibraryLevel)
			secured.Get("/categories", server.ListCategories)
			secured.Post("/categories", server.CreateCategory)
			secured.Post("/categories/order", server.OrderCategories)
			secured.Post("/categories/{id}/search", server.routeSearchCategory)
			secured.Get("/categories/{id}", wrapped.GetCategory)
			secured.Get("/categories/{id}/statistics", wrapped.GetCategoryStatistics)
			secured.Get("/categories/{id}/target-size", wrapped.GetCategoryTargetSize)
			secured.Get("/categories/{id}/duplicates", wrapped.GetCategoryDuplicates)
			secured.Get("/ignores", wrapped.ListIgnores)
			secured.Post("/ignores", server.CreateIgnore)
			secured.Delete("/ignores", wrapped.DeleteIgnore)
			secured.Post("/ignores/held", server.IgnoreHeld)
			secured.Delete("/ignores/held", server.UnignoreHeld)
			secured.Get("/library/defects", wrapped.ListDefects)
			secured.Get("/library/files-counts", wrapped.GetFilesCounts)
			secured.Get("/library/findings", wrapped.ListFindings)
			secured.Get("/library/findings/summary", wrapped.GetFindingsSummary)
			secured.Post("/library/findings/fix", server.FixFindings)
			secured.Post("/library/findings/dismiss", server.DismissFindings)
			secured.Post("/library/findings/undo", server.UndoFindings)
			secured.Get("/library/findings/runs/{batchId}", wrapped.GetFindingsRun)
			secured.Get("/library/tags/changes", wrapped.ListTagRuns)
			secured.Get("/library/tags/changes/{runId}", wrapped.ListTagWrites)
			secured.Post("/library/tags/changes/{runId}/restore", wrapped.RestoreTags)
			secured.Get("/works/{id}/retag/releases", wrapped.ListRetagReleases)
			secured.Get("/works/{id}/retag", wrapped.PreviewRetag)
			secured.Post("/works/{id}/retag", wrapped.RetagWork)
			secured.Get("/categories/{id}/defects", wrapped.ListCategoryDefects)
			secured.Post("/categories/{id}/defects/resolve", wrapped.ResolveCategoryDefects)
			secured.Get("/categories/{id}/similar-videos", server.routeGetCategorySimilarVideos)
			secured.Post("/categories/{id}/duplicates/resolve", wrapped.ResolveCategoryDuplicates)
			secured.Get("/duplicates/similar-videos", server.routeGetSimilarVideos)
			secured.Post("/duplicates/similar-videos/refresh", server.RefreshSimilarVideos)
			secured.Post("/duplicates/similar-videos/resolve", server.ResolveSimilarVideos)
			secured.Get("/settings/general", server.GetGeneralSettings)
			secured.Patch("/settings/general", server.PatchGeneralSettings)
			secured.Get("/settings/discover", server.GetDiscoverSettings)
			secured.Put("/settings/discover", server.SetDiscoverSettings)
			secured.Put("/settings/discover/libraries/{category_id}", wrapped.SetLibraryDiscoverSettings)
			secured.Get("/settings/discover/rows", server.GetDiscoverAutoRows)
			secured.Put("/settings/discover/rows", server.SetDiscoverAutoRow)
			secured.Post("/settings/discover/rows/preview", server.PreviewDiscoverAutoRow)
			secured.Delete("/settings/discover/rows/{id}", wrapped.DeleteDiscoverAutoRow)
			secured.Post("/settings/discover/libraries/{category_id}/preview", wrapped.PreviewLibraryDiscoverAutoAdd)
			secured.Get("/images/versions", server.GetImageVersions)
			secured.Get("/images/crop", wrapped.GetImageCrop)
			secured.Put("/images/crop", server.SetImageCrop)
			secured.Delete("/images/crop", wrapped.DeleteImageCrop)
			secured.Get("/images/original", wrapped.GetOriginalImage)
			secured.Get("/settings/searching", server.GetSearchingSettings)
			secured.Put("/settings/searching/libraries/{category_id}", wrapped.SetLibrarySearching)
			secured.Get("/transcode/hardware", server.GetTranscodeHardware)
			secured.Post("/transcode/hardware/detect", server.DetectTranscodeHardware)
			secured.Get("/transcode/summary", server.GetTranscodeSummary)
			secured.Get("/transcode/overview", wrapped.GetTranscodeOverview)
			secured.Get("/transcode/running", server.ListRunningConversions)
			secured.Get("/transcode/figures", wrapped.GetTranscodeFigures)
			secured.Get("/transcode/items", wrapped.ListTranscodeItems)
			secured.Post("/transcode/items/retry", server.RetryTranscodeItems)
			secured.Get("/transcode/items/{media_object_id}", wrapped.GetTranscodeItem)
			secured.Post("/transcode/items/{media_object_id}/restore", wrapped.RestoreTranscodeItem)
			secured.Post("/transcode/items/{media_object_id}/run", wrapped.RunTranscodeItem)
			secured.Post("/transcode/health/{kind}/resume", wrapped.ResumeTranscodeKind)
			secured.Get("/settings/transcode", server.GetTranscodeSettings)
			secured.Put("/settings/transcode", server.SetTranscodeSettings)
			secured.Put("/settings/transcode/libraries/{category_id}", wrapped.SetTranscodeLibrary)
			secured.Get("/settings/transcode/targets/{target_id}", wrapped.GetTranscodeSetup)
			secured.Put("/settings/transcode/targets/{target_id}", wrapped.SetTranscodeSetup)
			secured.Delete("/settings/transcode/targets/{target_id}", wrapped.ResetTranscodeSetup)
			secured.Post("/settings/general/video-previews/generate", server.GenerateVideoPreviews)
			secured.Post("/settings/general/video-hashes/generate", server.GenerateVideoHashes)
			secured.Post("/settings/general/unreadable-files/retry", server.RetryUnreadableFiles)
			secured.Get("/settings/video-hashing", server.GetVideoHashing)
			secured.Put("/settings/video-hashing", server.SetVideoHashing)
			secured.Get("/settings/orphan-cleanup", server.GetOrphanCleanup)
			secured.Put("/settings/orphan-cleanup", server.SetOrphanCleanup)
			secured.Get("/settings/orphan-cleanup/preview", server.PreviewOrphanCleanup)
			secured.Get("/settings/import-duplicates", server.GetImportDuplicates)
			secured.Put("/settings/import-duplicates", server.SetImportDuplicates)
			secured.Get("/categories/{id}/links", wrapped.GetCategoryLinks)
			secured.Post("/categories/{id}/links", wrapped.LinkCategoryCopies)
			secured.Get("/discover/libraries", wrapped.ListDiscoverLibraries)
			secured.Get("/discover/recommendations", wrapped.ListRecommendations)
			secured.Get("/discover/genres", wrapped.ListRecommendationGenres)
			secured.Get("/discover/rows/fields", wrapped.GetDiscoverRowFields)
			secured.Get("/discover/rows/options", wrapped.ListDiscoverRowOptions)
			secured.Post("/discover/rows", server.ReadDiscoverRow)
			secured.Get("/discover/dashboard", wrapped.GetDiscoverDashboard)
			secured.Post("/discover/more", server.LoadMoreRecommendations)
			secured.Post("/discover/recommendations/{id}/dismiss", wrapped.DismissRecommendation)
			secured.Get("/discover/dismissals", wrapped.ListRecommendationDismissals)
			secured.Delete("/discover/dismissals/{provider}/{external_id}", wrapped.RestoreRecommendation)
			secured.Get("/discover/incomplete", server.routeListIncompleteDiscographies)
			secured.Patch("/categories/{id}", wrapped.UpdateCategory)
			secured.Post("/categories/{id}/types", wrapped.AddLibraryType)
			secured.Get("/categories/{id}/check/keep", wrapped.ListKeptWorks)
			secured.Post("/categories/{id}/check/keep", wrapped.KeepWorkInLibrary)
			secured.Get("/categories/{id}/rules", wrapped.GetLibraryRules)
			secured.Put("/categories/{id}/rules", wrapped.SetLibraryRules)
			secured.Get("/categories/{id}/check", wrapped.CheckLibrary)
			secured.Get("/categories/{id}/suggested-types", wrapped.SuggestLibraryTypes)
			secured.Delete("/categories/{id}", wrapped.DeleteCategory)
			secured.Post("/categories/{id}/merge", wrapped.MergeCategory)
			secured.Post("/categories/{id}/rootfolders", wrapped.AttachRootFolderToCategory)
			secured.Patch("/categories/{id}/rootfolders", wrapped.OrderCategoryRootFolders)
			secured.Delete("/categories/{id}/rootfolders/{rootFolderId}", wrapped.DetachRootFolderFromCategory)
			secured.Get("/people", server.routeListPeople)
			server.mountFollows(secured)
			server.mountReleaseFilters(secured)
			server.mountTagPolicies(secured)
			secured.Get("/people/{id}/known-for", server.routeListPersonKnownFor)
			secured.Get("/organisations/{id}/known-for", server.routeListOrganisationKnownFor)
			secured.Get("/organisations", server.routeListOrganisations)
			secured.Get("/organisations/{id}", wrapped.GetOrganisation)
			secured.Get("/organisations/{id}/credits", wrapped.ListOrganisationCredits)
			secured.Get("/people/{id}", wrapped.GetPerson)
			secured.Get("/people/{id}/credits", wrapped.ListPersonCredits)
			secured.Patch("/people/{id}", wrapped.EditPerson)
			secured.Post("/people/{id}/merge", wrapped.MergePerson)
			secured.Get("/people/{id}/ids", wrapped.GetPersonIDs)
			secured.Post("/people/{id}/ids/forget", wrapped.ForgetPersonID)
			secured.Post("/people/{id}/ids/restore", wrapped.RestorePersonID)
			secured.Get("/people/{id}/merges", wrapped.ListPersonMerges)
			secured.Post("/people/{id}/merges/{merge_id}/undo", wrapped.UndoPersonMerge)
			secured.Get("/people/{id}/artwork", server.routeGetPersonArtwork)
			secured.Put("/people/{id}/artwork", wrapped.ChoosePersonArtwork)
			secured.Get("/people/{id}/artwork/options", wrapped.GetPersonArtworkOptions)
			secured.Put("/organisations/{id}/artwork", wrapped.ChooseOrganisationArtwork)
			secured.Get("/organisations/{id}/artwork/options", wrapped.GetOrganisationArtworkOptions)
			secured.Post("/people/{id}/remove", wrapped.RemovePerson)
			secured.Post("/people/{id}/search", wrapped.SearchPersonMissing)
			secured.Post("/people/{id}/monitor-all", wrapped.MonitorPersonAll)
			secured.Post("/people/{id}/refresh", wrapped.RefreshPerson)
			secured.Get("/exclusions", server.ListExclusionPatterns)
			secured.Post("/exclusions", server.CreateExclusionPattern)
			secured.Patch("/exclusions/{id}", wrapped.UpdateExclusionPattern)
			secured.Delete("/exclusions/{id}", wrapped.DeleteExclusionPattern)
			secured.Get("/qualityprofiles", server.ListQualityProfiles)
			secured.Post("/qualityprofiles", server.CreateQualityProfile)
			secured.Post("/qualityprofiles/validate", server.ValidateQualityProfile)
			secured.Patch("/qualityprofiles/{id}", wrapped.UpdateQualityProfile)
			secured.Delete("/qualityprofiles/{id}", wrapped.DeleteQualityProfile)
			secured.Get("/qualitytargets", server.ListQualityTargets)
			secured.Post("/qualitytargets", server.CreateQualityTarget)
			secured.Put("/qualitytargets/{id}", wrapped.UpdateQualityTarget)
			secured.Delete("/qualitytargets/{id}", wrapped.DeleteQualityTarget)
			secured.Get("/library-type-defaults", server.ListLibraryTypeDefaults)
			secured.Put("/library-type-defaults/{mediaType}", wrapped.SetLibraryTypeDefaults)
			secured.Get("/defaultlanguages", server.GetDefaultLanguages)
			secured.Put("/defaultlanguages", server.SetDefaultLanguages)
			secured.Get("/targetprofiles", server.ListTargetProfiles)
			secured.Post("/targetprofiles", server.CreateTargetProfile)
			secured.Put("/targetprofiles/{id}", wrapped.UpdateTargetProfile)
			secured.Delete("/targetprofiles/{id}", wrapped.DeleteTargetProfile)
			secured.Get("/languageprofiles", server.ListLanguageProfiles)
			secured.Post("/languageprofiles", server.CreateLanguageProfile)
			secured.Patch("/languageprofiles/{id}", wrapped.UpdateLanguageProfile)
			secured.Delete("/languageprofiles/{id}", wrapped.DeleteLanguageProfile)
			secured.Get("/blocked", server.routeListBlockedContent)
			secured.Delete("/blocked/{id}", wrapped.RemoveBlockedContent)
			secured.Post("/files/{mediaObjectId}/remove-block", wrapped.RemoveAndBlockFile)
			secured.Post("/import/inspect", server.InspectImport)
			secured.Get("/import/sessions", server.routeListImportSessions)
			secured.Get("/import/sessions/{id}", wrapped.GetImportSession)
			secured.Post("/import/sessions/{id}/category", wrapped.AssignImportSessionCategory)
			secured.Post("/import/sessions/{id}/cancel", wrapped.CancelImportSession)
			secured.Post("/import/sessions/{id}/dismiss", wrapped.DismissImportSession)
			secured.Post("/import/sessions/dismiss", server.DismissFinishedImportSessions)
			secured.Post("/import/sessions/{id}/commit", wrapped.CommitHeldImportUnits)
			secured.Post("/import/sessions/{id}/revert", wrapped.RevertImportSession)
			secured.Get("/import/sessions/{id}/units", server.routeListImportUnits)
			secured.Post("/import/sessions/{id}/units/{unitId}/commit", wrapped.CommitImportUnit)
			secured.Post("/import/sessions/{id}/units/{unitId}/pairing", wrapped.PairImportUnit)
			secured.Post("/import/sessions/{id}/units/{unitId}/dismiss", wrapped.DismissImportUnit)
			secured.Post("/works/{id}/rematch", wrapped.RematchWork)
			secured.Post("/works/{id}/parts/{partId}/use-file", wrapped.UseFileForPart)
			secured.Post("/import/sessions/{id}/units/{unitId}/library", wrapped.MoveImportUnit)
			secured.Get("/import/settings", server.GetImportSettings)
			secured.Patch("/import/settings", server.UpdateImportSettings)
			secured.Get("/packs", server.routeListPacks)
			secured.Get("/packs/{id}", wrapped.GetPack)
			secured.Get("/rootfolders", server.ListRootFolders)
			secured.Patch("/rootfolders/{id}", wrapped.UpdateRootFolderPolicy)
			secured.Delete("/rootfolders/{id}", wrapped.DeleteRootFolder)
			secured.Patch("/rootfolders/{id}/online", wrapped.SetRootFolderOnline)
			secured.Post("/rootfolders/{id}/vanished/accept", wrapped.AcceptVanishedFiles)
			secured.Get("/downloadfolders", server.ListDownloadFolders)
			secured.Post("/downloadfolders", server.AddDownloadFolder)
			secured.Patch("/downloadfolders/{id}", wrapped.UpdateDownloadFolder)
			secured.Delete("/downloadfolders/{id}", wrapped.DeleteDownloadFolder)
			secured.Get("/downloadfolders/{id}/contents", wrapped.ListDownloadFolderContents)
			secured.Get("/storage/browse", server.routeBrowsePath)
			secured.Get("/settings/registry", server.ListSettingDefinitions)
			secured.Get("/schedules", server.ListSchedules)
			secured.Put("/schedules/paused", server.SetAllSchedulesPaused)
			secured.Patch("/schedules/{key}", wrapped.UpdateSchedule)
			secured.Post("/schedules/{key}/run", server.routeRunSchedule)
			secured.Get("/network", server.GetNetworkSettings)
			secured.Patch("/network", server.UpdateNetworkSettings)
			secured.Get("/files/{mediaObjectId}/playback", server.routeGetFilePlayback)
			secured.Get("/files/{mediaObjectId}/preview/{kind}", server.routeGetFilePreview)
			secured.Get("/files/{mediaObjectId}/stream", server.routeStreamFile)
			secured.Get("/files/{mediaObjectId}/pages", server.routeGetFilePages)
			secured.Get("/files/{mediaObjectId}/pages/{index}", server.routeGetFilePage)
			secured.Get("/files/{mediaObjectId}/reading-position", server.routeGetReadingPosition)
			secured.Put("/files/{mediaObjectId}/reading-position", server.routeSetReadingPosition)
			secured.Get("/files/{mediaObjectId}/transcode", server.routeTranscodeFile)
			secured.Get("/files/{mediaObjectId}/remux", server.routeRemuxFile)
			secured.Get("/files/{mediaObjectId}/subtitles/{track}", server.routeSubtitleRequest)
			secured.Get("/streaming", server.GetStreaming)
			secured.Patch("/streaming", server.UpdateStreaming)
			secured.Post("/streaming/detect", server.DetectStreamingHardware)
			secured.Get("/schedules/history", server.GetTaskHistory)
			secured.Get("/statistics/system/scopes", server.GetSystemMetricScopes)
			secured.Get("/statistics/system/series", wrapped.GetSystemMetricSeries)
			secured.Get("/settings/disk", server.GetDiskSettings)
			secured.Put("/settings/disk", server.SetDiskOverrides)
			secured.Post("/settings/disk/measure", server.MeasureDisks)
			secured.Post("/settings/disk/timings/measure", server.MeasureDiskTimings)
			secured.Put("/settings/disk/scan", server.SetDiskScan)
			secured.Get("/cache", server.GetCache)
			secured.Patch("/cache", server.UpdateCacheBudget)
			secured.Get("/cache/memory-copies", server.GetMemoryCopies)
			secured.Put("/cache/memory-copies", server.SetMemoryCopies)
			secured.Post("/cache/shrink", server.ShrinkCache)
			secured.Get("/database", server.GetDatabaseUsage)
			secured.Post("/database/backups/clear", server.ClearOldBackups)
			secured.Get("/database/images", server.GetImageSettings)
			secured.Put("/database/images", server.SetImageSettings)
			secured.Post("/database/images/recompress", server.RecompressImages)
			secured.Get("/cache/memory", server.GetDatabaseMemory)
			secured.Put("/cache/memory", server.SetDatabaseMemory)
			secured.Get("/recyclebin", server.GetRecycleBinLimits)
			secured.Patch("/recyclebin", server.UpdateRecycleBinLimits)
			secured.Get("/recyclebin/entries", server.ListRecycleBinEntries)
			secured.Post("/recyclebin/empty", server.EmptyRecycleBin)
			secured.Get("/priority", server.GetPrioritySettings)
			secured.Patch("/priority", server.UpdatePrioritySettings)
			secured.Get("/hunt/budget", server.GetHuntBudget)
			secured.Get("/priority/request", func(w http.ResponseWriter, r *http.Request) {
				id, err := strconv.ParseInt(r.URL.Query().Get("category_id"), 10, 64)
				if err != nil {
					writeProblem(w, server.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", "category_id must be a number")
					return
				}
				server.GetRequestPriority(w, r, gen.GetRequestPriorityParams{CategoryId: id})
			})
			secured.Get("/downloaders/speeds", server.ListDownloaderSpeeds)
			secured.Get("/rootfolders/check", server.routeCheckRootFolder)
			secured.Get("/metadata/providers", server.ListMetadataProviders)
			secured.Put("/metadata/providers/acoustid/userkey", server.SetAcoustidUserKey)
			secured.Post("/metadata/providers/{key}/resume", func(w http.ResponseWriter, r *http.Request) {
				server.ResumeMetadataProvider(w, r, chi.URLParam(r, "key"))
			})
			secured.Put("/metadata/providers/{key}/apikey", func(w http.ResponseWriter, r *http.Request) {
				server.SetMetadataProviderKey(w, r, chi.URLParam(r, "key"))
			})
			secured.Put("/metadata/providers/{key}", func(w http.ResponseWriter, r *http.Request) {
				server.SetMetadataProviderEnabled(w, r, chi.URLParam(r, "key"))
			})
			secured.Put("/metadata/providers/{key}/pace", func(w http.ResponseWriter, r *http.Request) {
				server.SetMetadataProviderPace(w, r, chi.URLParam(r, "key"))
			})
			secured.Get("/metadata/settings", server.GetMetadataSettings)
			secured.Patch("/metadata/settings", server.UpdateMetadataSettings)
			secured.Get("/metadata/tv/providers", server.ListTVProviders)
			secured.Post("/metadata/tv/providers/{id}/test", func(w http.ResponseWriter, r *http.Request) {
				server.TestTVProvider(w, r, chi.URLParam(r, "id"))
			})
			secured.Post("/cache/clear", server.ClearCache)
			secured.Post("/rootfolders/{id}/drain", wrapped.DrainRootFolder)
			secured.Post("/works/{id}/move", wrapped.MoveWork)
			secured.Post("/works/{id}/library", wrapped.MoveWorkToLibrary)
			secured.Delete("/rootfolders/{id}/drain", wrapped.StopDrainingRootFolder)
			secured.Get("/moves", server.routeListMoveJobs)
			secured.Post("/moves/{id}/pause", func(w http.ResponseWriter, r *http.Request) { server.PauseMoveJob(w, r, 0) })
			secured.Post("/moves/{id}/resume", func(w http.ResponseWriter, r *http.Request) { server.ResumeMoveJob(w, r, 0) })
			secured.Delete("/moves/{id}", func(w http.ResponseWriter, r *http.Request) { server.CancelMoveJob(w, r, 0) })
			secured.Post("/moves/{id}/back", wrapped.MoveJobBack)
			secured.Post("/rootfolders/{id}/rename", wrapped.RenameRootFolder)
			secured.Get("/users", server.ListUsers)
			secured.Post("/users", server.CreateUser)
			secured.Get("/settings/users", server.GetUserDefaults)
			secured.Put("/settings/users", server.SetUserDefaults)
			secured.Get("/settings/backups", server.GetBackupRetention)
			secured.Put("/settings/backups", server.SetBackupRetention)
			secured.Patch("/users/{id}", server.routeUser(server.UpdateUser))
			secured.Delete("/users/{id}", server.routeUser(server.DeleteUser))
			secured.Put("/users/{id}/access", server.routeUser(server.SetUserAccess))
			secured.Get("/users/{id}/apikeys", wrapped.ListUserAPIKeys)
			secured.Post("/users/{id}/apikeys", wrapped.CreateUserAPIKey)
			secured.Delete("/users/{id}/apikeys/{key_id}", wrapped.DeleteUserAPIKey)
			secured.Patch("/users/{id}/apikeys/{key_id}", wrapped.UpdateUserAPIKey)
			secured.Post("/users/{id}/apikeys/{key_id}/deactivate", wrapped.DeactivateUserAPIKey)
			secured.Post("/users/{id}/apikeys/{key_id}/reactivate", wrapped.ReactivateUserAPIKey)
			secured.Get("/settings/export", server.ExportSettings)
			secured.Post("/settings/import", server.ImportSettings)
			secured.Post("/rootfolders", server.AddRootFolder)
			secured.Get("/events", server.routeStreamEvents)
		})
	})

	// Registered after the API subtree, and that order is load-bearing:
	// documentation/contributing/web-interface.md.
	if server.webui != nil {
		router.NotFound(server.webui.ServeHTTP)
	}

	server.router = router
	server.http = &http.Server{
		Addr:              server.address,
		Handler:           router,
		ReadHeaderTimeout: readHeaderTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		ErrorLog:          slog.NewLogLogger(config.Logger.Handler(), slog.LevelWarn),
	}
	server.streams, server.closeStreams = context.WithCancel(context.Background())
	server.duplicateScans = newSlowChecks(server.streams, "duplicates", server.logger, server.wall.Now, server.readDuplicates)
	server.libraryChecks = newSlowChecks(server.streams, "belongs elsewhere", server.logger, server.wall.Now, func(ctx context.Context, id int64) (LibraryCheck, error) {
		return server.librarySuggester.Check(ctx, id)
	})
	if config.LibraryChecks != nil {
		server.libraryChecks.load, server.libraryChecks.save = config.LibraryChecks.LoadLibraryCheck, config.LibraryChecks.SaveLibraryCheck
	}
	server.http.RegisterOnShutdown(server.closeStreams)
	return server, nil
}

// Handler exposes the router, so tests can drive it without a socket.
func (s *Server) Handler() http.Handler { return s.router }

// Address reports what the server listens on.
func (s *Server) Address() string { return s.address }

// MarkReady flips /ready to 200. Called once startup has finished every step
// that must precede serving traffic (section 15.1).
func (s *Server) MarkReady() { s.ready.Store(true) }

// MarkNotReady flips /ready to 503 when a stop begins, before the slow copy of the RAM databases.
func (s *Server) MarkNotReady() { s.ready.Store(false) }

// Serve listens and blocks until the server stops. A closed server returns nil
// rather than http.ErrServerClosed, because an orderly stop is not an error.
func (s *Server) Serve(listener net.Listener) error {
	if err := s.http.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("apiserver: serve: %w", err)
	}
	return nil
}

// Listen opens the socket. Separated from Serve so a caller can report a bound
// address, or fail on a port clash, before anything else starts.
func (s *Server) Listen() (net.Listener, error) {
	listener, err := net.Listen("tcp", s.address)
	if err != nil {
		return nil, fmt.Errorf("apiserver: listen on %s: %w", s.address, err)
	}
	return listener, nil
}

// Shutdown stops accepting connections and waits for in-flight requests (section 15.2).
func (s *Server) Shutdown(ctx context.Context) error {
	s.ready.Store(false)

	stopping, cancel := context.WithTimeout(ctx, shutdownGrace)
	defer cancel()

	if err := s.http.Shutdown(stopping); err != nil {
		return fmt.Errorf("apiserver: shutdown: %w", err)
	}
	return nil
}

// recoverPanic turns a panicking handler into a 500 rather than a dead process.
func (s *Server) recoverPanic(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				if err, isError := recovered.(error); isError && errors.Is(err, http.ErrAbortHandler) {
					panic(recovered)
				}
				s.logger.ErrorContext(r.Context(), "handler panicked",
					slog.String("path", r.URL.Path), slog.Any("panic", recovered), slog.String("stack", string(debug.Stack())))
				writeProblem(w, s.logger, http.StatusInternalServerError, TypeInternal,
					"Internal error", "the request could not be completed")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// securityHeaders are the response headers every answer carries. No frame policy: an instance embedded in a
// dashboard's frame is an ordinary deployment.
func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

// userPriority puts every outbound request a person's request causes in the first lane, so what they are looking at
// never queues behind a scan or a fill.
func (s *Server) userPriority(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(httpx.WithPriority(r.Context(), httpx.PriorityUser)))
	})
}

// crossOrigin refuses a state-changing request a browser sent from another origin, so a page elsewhere cannot act
// through a visitor's session, or on an instance that asks for no login at all. A client that is not a browser sends
// neither Sec-Fetch-Site nor Origin and is not affected.
func (s *Server) crossOrigin(next http.Handler) http.Handler {
	protection := http.NewCrossOriginProtection()
	protection.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeProblem(w, s.logger, http.StatusForbidden, TypeForbidden,
			"Forbidden", "a request from another site was refused")
	}))
	return protection.Handler(next)
}

// logRequest records one line per request at debug, so an ordinary run is not
// drowned in traffic but a diagnosis has it.
func (s *Server) logRequest(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := requestID()
		w.Header().Set("X-Request-ID", id)
		r = r.WithContext(logbuffer.With(r.Context(), slog.String("request_id", id)))
		recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(recorder, r)
		if s.afterWrite != nil && recorder.status < http.StatusBadRequest &&
			(r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch || r.Method == http.MethodDelete) {
			s.afterWrite()
		}
		s.logger.DebugContext(r.Context(), "request",
			slog.String("method", r.Method),
			slog.String("path", r.URL.Path),
			slog.Int("status", recorder.status))
	})
}

// requestID tells one request's lines apart; an inbound header is not trusted with it.
func requestID() string {
	var id [8]byte
	_, _ = rand.Read(id[:])
	return hex.EncodeToString(id[:])
}

type statusRecorder struct {
	http.ResponseWriter
	status  int
	written bool
}

func (r *statusRecorder) WriteHeader(status int) {
	if !r.written {
		r.status, r.written = status, true
	}
	r.ResponseWriter.WriteHeader(status)
}

// Unwrap exposes the writer underneath, so http.ResponseController can reach Flush and
// SetWriteDeadline through this wrapper.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (s *Server) handleNotFound(w http.ResponseWriter, r *http.Request) {
	s.notFound(w, fmt.Sprintf("no route for %s %s", r.Method, r.URL.Path))
}

func (s *Server) handleMethodNotAllowed(w http.ResponseWriter, r *http.Request) {
	writeProblem(w, s.logger, http.StatusMethodNotAllowed, TypeMethodNotAllowed,
		"Method not allowed", fmt.Sprintf("%s is not allowed on %s", r.Method, r.URL.Path))
}

// clock returns the SSE flush tick. A separate method so the ticker's lifetime
// belongs to the connection rather than the server.
func (s *Server) newFlushTicker() clock.Ticker { return s.wall.NewTicker(FlushInterval) }

// An operation added to api/openapi.yaml stops the build until a handler exists
// (ADR-31). See documentation/contributing/api-generation.md.
var _ gen.ServerInterface = (*Server)(nil)

// Adapters build the generated parameter types; routing stays hand-written so
// the authenticated group keeps its meaning.
func (s *Server) routeListJobs(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	var params gen.ListJobsParams

	if raw := query.Get("cursor"); raw != "" {
		params.Cursor = &raw
	}
	if raw := query.Get("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil {
			s.badRequest(w, "limit must be a number")
			return
		}
		params.Limit = &limit
	}
	if raw := query.Get("state"); raw != "" {
		state := gen.JobState(raw)
		params.State = &state
	}

	s.ListJobs(w, r, params)
}

// worksSortPattern is the spec's pattern for GET /works' sort.
var worksSortPattern = regexp.MustCompile(`^(title|year|added|artist|searched|imported|size|profile|status|genre|tag|facet:[a-z_]+)$`)

// listStatuses are the statuses and presets a list's `status` parameter may name.
var listStatuses = []string{"present", "wanted", "downloading", "upcoming", "missing", "incomplete", "unmonitored", "needs_transcode", "elsewhere"}

// readListStatus reads a list's optional `status`; an unknown value is answered 400 and false is returned.
func (s *Server) readListStatus(w http.ResponseWriter, r *http.Request) (status string, ok bool) {
	raw := r.URL.Query().Get("status")
	if raw != "" && !slices.Contains(listStatuses, raw) {
		s.badRequest(w, "status must be one of "+strings.Join(listStatuses, ", "))
		return "", false
	}
	return raw, true
}

func (s *Server) routeListWorks(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	var params gen.ListWorksParams

	if raw := query.Get("cursor"); raw != "" {
		params.Cursor = &raw
	}
	if raw := query.Get("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil {
			s.badRequest(w, "limit must be a number")
			return
		}
		params.Limit = &limit
	}
	if raw := query.Get("from"); raw != "" {
		params.From = &raw
	}
	if raw := query.Get("category_id"); raw != "" {
		categoryID, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			s.badRequest(w, "category_id must be a number")
			return
		}
		params.CategoryId = &categoryID
	}
	if raw := query.Get("sort"); raw != "" {
		if !worksSortPattern.MatchString(raw) {
			s.badRequest(w, "sort must be title, year, added, artist, searched, imported, size, profile, status, genre, tag or facet:<key>")
			return
		}
		params.Sort = &raw
	}
	if raw := query.Get("dir"); raw != "" {
		switch gen.ListWorksParamsDir(raw) {
		case gen.ListWorksParamsDirAsc, gen.ListWorksParamsDirDesc:
			dir := gen.ListWorksParamsDir(raw)
			params.Dir = &dir
		default:
			s.badRequest(w, "dir must be asc or desc")
			return
		}
	}
	if raw := query.Get("fresh"); raw != "" {
		fresh, err := strconv.ParseBool(raw)
		if err != nil {
			s.badRequest(w, "fresh must be a boolean")
			return
		}
		params.Fresh = &fresh
	}
	if raw := query.Get("wanted"); raw != "" {
		wanted, err := strconv.ParseBool(raw)
		if err != nil {
			s.badRequest(w, "wanted must be a boolean")
			return
		}
		params.Wanted = &wanted
	}
	if raw := query.Get("cutoff_unmet"); raw != "" {
		cutoffUnmet, err := strconv.ParseBool(raw)
		if err != nil {
			s.badRequest(w, "cutoff_unmet must be a boolean")
			return
		}
		params.CutoffUnmet = &cutoffUnmet
	}
	if raw := query.Get("favorite"); raw != "" {
		favorite := raw == "true"
		params.Favorite = &favorite
	}
	switch raw := gen.ListWorksParamsWatched(query.Get("watched")); raw {
	case gen.ListWorksParamsWatchedYes, gen.ListWorksParamsWatchedNo, gen.ListWorksParamsWatchedInProgress:
		params.Watched = &raw
	}
	if raw := query.Get("where"); raw != "" {
		params.Where = &raw
	}
	if raw := query.Get("tags"); raw != "" {
		params.Tags = &raw
	}
	if raw := query.Get("whole_library"); raw != "" {
		whole := raw == "true"
		params.WholeLibrary = &whole
	}
	if raw := query.Get("media_type"); raw != "" {
		params.MediaType = &raw
	}
	if raw := query.Get("level"); raw != "" {
		params.Level = &raw
	}
	if raw := query.Get("linked"); raw != "" {
		params.Linked = &raw
	}
	if raw := query.Get("person_id"); raw != "" {
		person, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			s.badRequest(w, "person_id must be a number")
			return
		}
		params.PersonId = &person
	}
	if raw := query.Get("section_id"); raw != "" {
		section, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			s.badRequest(w, "section_id must be a number")
			return
		}
		params.SectionId = &section
	}
	if raw := query.Get("own_profile"); raw != "" {
		own := raw == "true"
		params.OwnProfile = &own
	}
	if raw := query.Get("above_rating"); raw != "" {
		above := raw == "true"
		params.AboveRating = &above
	}

	if raw := query.Get("cause"); raw != "" {
		cause := gen.ListWorksParamsCause(raw)
		if !cause.Valid() {
			s.badRequest(w, "cause is not one of the reasons")
			return
		}
		params.Cause = &cause
	}

	status, ok := s.readListStatus(w, r)
	if !ok {
		return
	}
	if status != "" {
		typed := gen.ListWorksParamsStatus(status)
		params.Status = &typed
	}

	s.ListWorks(w, r, params)
}

func (s *Server) routeListUnidentified(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	var params gen.ListUnidentifiedParams

	if raw := query.Get("cursor"); raw != "" {
		params.Cursor = &raw
	}
	if raw := query.Get("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil {
			s.badRequest(w, "limit must be a number")
			return
		}
		params.Limit = &limit
	}
	if raw := query.Get("category_id"); raw != "" {
		categoryID, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			s.badRequest(w, "category_id must be a number")
			return
		}
		params.CategoryId = &categoryID
	}

	s.ListUnidentified(w, r, params)
}

func (s *Server) routeSearch(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	params := gen.SearchParams{Q: query.Get("q")}

	if raw := query.Get("media_type"); raw != "" {
		params.MediaType = &raw
	}
	if raw := query.Get("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil {
			s.badRequest(w, "limit must be a number")
			return
		}
		params.Limit = &limit
	}

	s.Search(w, r, params)
}

func (s *Server) routeStreamEvents(w http.ResponseWriter, r *http.Request) {
	var params gen.StreamEventsParams

	if raw := r.URL.Query().Get("topics"); strings.TrimSpace(raw) != "" {
		requested := make([]gen.EventTopic, 0, 1)
		for _, name := range strings.Split(raw, ",") {
			requested = append(requested, gen.EventTopic(strings.TrimSpace(name)))
		}
		params.Topics = &requested
	}
	if raw := r.Header.Get("Last-Event-ID"); raw != "" {
		params.LastEventID = &raw
	}

	s.StreamEvents(w, r, params)
}

// derefOr reads an optional parameter: absent and zero are different.
func derefOr[T any](value *T, fallback T) T {
	if value == nil {
		return fallback
	}
	return *value
}

// nonNil is a list that must reach the client as [] rather than null.
func nonNil[T any](values []T) []T {
	if values == nil {
		return []T{}
	}
	return values
}

// badParameter answers a path or query parameter the generated wrapper could not read.
func (s *Server) badParameter(w http.ResponseWriter, _ *http.Request, err error) {
	s.badRequest(w, err.Error())
}
