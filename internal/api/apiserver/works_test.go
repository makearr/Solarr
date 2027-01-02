package apiserver_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/api/auth"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/logbuffer"
	"github.com/makearr/Solarr/migrations"
)

// testImagesDir is the fixture's fixed cover art cache directory, inside the
// in-memory filesystem every worksFixture gets.
const testImagesDir = "/images"

// fakeWorksReader records the filter it was called with and answers canned rows,
// so a test can assert what category visibility computed without a real library.db.
type fakeWorksReader struct {
	rows       []apiserver.WorkRow
	lastFilter apiserver.WorksFilter
	lastCursor apiserver.WorksCursor
	calls      int

	nearMisses []apiserver.NearMissRow
	nearBefore apiserver.NearMissCursor
}

func (f *fakeWorksReader) NearMisses(
	_ context.Context, filter apiserver.WorksFilter, before apiserver.NearMissCursor, limit int,
) ([]apiserver.NearMissRow, error) {
	f.lastFilter, f.nearBefore = filter, before
	return f.nearMisses[:min(limit, len(f.nearMisses))], nil
}

func (f *fakeWorksReader) ListWorks(
	_ context.Context, filter apiserver.WorksFilter, cursor apiserver.WorksCursor, pageSize int,
) ([]apiserver.WorkRow, error) {
	f.calls++
	f.lastFilter = filter
	f.lastCursor = cursor
	if len(f.rows) > pageSize {
		return f.rows[:pageSize], nil
	}
	return f.rows, nil
}

// worksFixture wires a real settings.db (categories, root folders, access
// grants) to a Server backed by a fakeWorksReader, so category visibility runs
// through the real repository layer while the library answer stays a fake.
type worksFixture struct {
	logged        *logbuffer.Ring
	resumed       *[]string
	defects       *fakeDefects
	filesCounters *fakeFilesCounters
	crossovers    *fakeCrossovers
	// hidden names the providers a custom descriptor switched off, as "kind/key".
	hidden map[string]bool
	// tuned is what a custom descriptor narrows, as "kind/key".
	tuned                map[string]apiserver.ProviderTune
	definitions          *fakeDefinitions
	webhooks             *fakeWebhooks
	inbound              *fakeInbound
	similarVideos        *fakeSimilarVideos
	duplicates           *fakeDuplicates
	importLists          *fakeImportListSync
	server               *apiserver.Server
	running              *jobs.Running
	jobRegistry          *jobs.Registry
	cache                *settings.Cache
	works                *fakeWorksReader
	workDetail           *fakeWorkDetailReader
	subtitles            *fakeSubtitleService
	worksMonitor         *fakeWorksMonitor
	workEditor           *fakeWorkEditor
	discoverRefresher    *fakeDiscoverRefresher
	wantedParts          *fakeWantedParts
	scans                *fakeScans
	statistics           *fakeStatistics
	search               *fakeSearchReader
	unidentified         *fakeUnidentifiedReader
	unidentifiedResolver *fakeUnidentifiedResolver
	artwork              *fakeArtworkReader
	playback             *fakePlayback
	remoteImages         *fakeRemoteImages
	people               *fakePeopleReader
	organisations        *fakeOrganisationsReader
	subscriber           *fakePeopleSubscriber
	artistActions        *fakeArtistActions
	follower             *fakeFollower
	blockedContent       *fakeBlockedContentLister
	favorites            *fakeFavorites
	packs                *fakePackLister
	removeAndBlocker     *fakeRemoveAndBlocker
	watchState           *fakeWatchState
	importSessions       *fakeImportSessionLister
	importInspector      *fakeImportInspector
	unreadable           *fakeUnreadableFiles
	discoverPool         *fakeDiscoverPool
	discoverRows         *fakeDiscoverRows
	fingerprintRetrier   *fakeFingerprintRetrier
	drainStarter         *fakeDrainStarter
	moveJobs             *fakeMoveJobLister
	renameStarter        *fakeRenameStarter
	namingSchemes        *fakeNamingSchemes
	calendar             *fakeCalendar
	history              *fakeHistory
	queue                *fakeQueue
	libraryTracks        *fakeLibraryTracksReader
	scheduler            *fakeScheduler
	cacheManager         *fakeCacheManager
	diskManager          *fakeDiskManager
	taskHistory          *fakeTaskHistory
	memoryCopies         *fakeMemoryCopies
	workAdder            *fakeWorkAdder
	transcodeItems       *fakeTranscodePipeline
	imageCrops           *fakeImageCrops
	requests             *fakeRequests
	releaseFilters       *fakeReleaseFilters
	arrSync              *fakeArrSync
	indexerTester        *fakeConnectionTester
	downloaderTester     *fakeConnectionTester
	candidateSearcher    *fakeCandidateSearcher
	fsys                 *fsx.Mem
	clock                *clock.Fake
}

// fakeLibraryArtistsReader answers canned rows for the Artists navigation
// level, so a test can assert ListLibraryLevel's dispatch without a real
// library.People.
type fakeLibraryArtistsReader struct {
	rows       []apiserver.ArtistRow
	lastFilter apiserver.ArtistsFilter
	lastCursor apiserver.ArtistsCursor
}

func (f *fakeLibraryArtistsReader) ListLibraryArtists(
	_ context.Context, filter apiserver.ArtistsFilter, cursor apiserver.ArtistsCursor, _ int,
) ([]apiserver.ArtistRow, error) {
	f.lastFilter = filter
	f.lastCursor = cursor
	return f.rows, nil
}

// fakeLibraryTracksReader answers canned rows for the Tracks navigation
// level, so a test can assert ListLibraryLevel's dispatch without a real
// library.TrackParts.
type fakeLibraryTracksReader struct {
	rows       []apiserver.TrackRow
	nextCursor apiserver.TracksCursor
	hasMore    bool
	lastFilter apiserver.TracksFilter
	lastCursor apiserver.TracksCursor
}

func (f *fakeLibraryTracksReader) ListLibraryTracks(
	_ context.Context, filter apiserver.TracksFilter, cursor apiserver.TracksCursor, _ int,
) ([]apiserver.TrackRow, apiserver.TracksCursor, bool, error) {
	f.lastFilter = filter
	f.lastCursor = cursor
	return f.rows, f.nextCursor, f.hasMore, nil
}

func newWorksFixture(t *testing.T) worksFixture {
	t.Helper()
	return newWorksFixtureWithLibrarySize(t, nil)
}

// newWorksFixtureWithLibrarySize is newWorksFixture plus an injectable
// LibrarySize, for tests asserting on the counters ListCategories reads
// (categories_test.go) without every other worksFixture caller needing one.
func newWorksFixtureWithLibrarySize(t *testing.T, librarySize apiserver.LibrarySize) worksFixture {
	t.Helper()
	return newWorksFixtureWithLibrarySizeAndNavigation(t, librarySize, nil)
}

// newWorksFixtureWithLibrarySizeAndNavigation is newWorksFixtureWithLibrarySize
// plus an injectable NavigationProvider, for libraries_test.go's assertions on
// ADR-54's per-level counts without every other caller needing one.
func newWorksFixtureWithLibrarySizeAndNavigation(
	t *testing.T, librarySize apiserver.LibrarySize, navigation apiserver.NavigationProvider,
) worksFixture {
	t.Helper()
	return newWorksFixtureWithLibrarySizeNavigationAndArtists(t, librarySize, navigation, nil, nil)
}

// newWorksFixtureWithRegistry is newWorksFixture plus an injectable
// settings.Registry, for network_test.go/importsettings_test.go/
// authpolicy_test.go's proof that a write path refuses a key the registry
// does not know (ADR-26, todo 4.14) -- the mutation this guards against is
// a Set* handler forgetting its own Registry.LookupAll check.
func newWorksFixtureWithRegistry(t *testing.T, registry *settings.Registry) worksFixture {
	t.Helper()
	return newWorksFixtureWithLibrarySizeNavigationAndArtists(t, nil, nil, nil, registry)
}

// newWorksFixtureWithLibrarySizeNavigationAndArtists is
// newWorksFixtureWithLibrarySizeAndNavigation plus an injectable
// LibraryArtistsReader, for libraries_test.go's assertion that the Artists
// level dispatches when one is actually wired (nil elsewhere, so the "no
// reader yet" 503 case stays real). registry nil means
// settings.NewDefaultRegistry(), the shape every other parameter here uses.
func newWorksFixtureWithLibrarySizeNavigationAndArtists(
	t *testing.T, librarySize apiserver.LibrarySize, navigation apiserver.NavigationProvider,
	libraryArtists apiserver.LibraryArtistsReader, registry *settings.Registry,
) worksFixture {
	return newWorksFixtureWithLibrarySizeNavigationArtistsAndConfigPath(
		t, librarySize, navigation, libraryArtists, registry, "")
}

// newWorksFixtureWithConfigPath is newWorksFixture plus an injectable
// config.yml path (todo: ADR-58's revised precedence, 2026-09-12), for
// network_test.go's own proof that UpdateNetworkSettings patches the real
// file. Empty everywhere else (the default) means "config.yml write-back
// unavailable," matching the ConfigPath field's own optional shape.
func newWorksFixtureWithConfigPath(t *testing.T, configPath string) worksFixture {
	t.Helper()
	return newWorksFixtureWithLibrarySizeNavigationArtistsAndConfigPath(t, nil, nil, nil, nil, configPath)
}

func newWorksFixtureWithLibrarySizeNavigationArtistsAndConfigPath(
	t *testing.T, librarySize apiserver.LibrarySize, navigation apiserver.NavigationProvider,
	libraryArtists apiserver.LibraryArtistsReader, registry *settings.Registry, configPath string, configure ...func(*apiserver.Config),
) worksFixture {
	t.Helper()
	if registry == nil {
		registry = settings.NewDefaultRegistry()
	}
	directory := t.TempDir()
	backups := filepath.Join(directory, "backups")
	if err := os.MkdirAll(backups, 0o755); err != nil {
		t.Fatalf("create backup directory: %v", err)
	}

	fake := clock.NewFakeAtEpoch()
	opened, err := storetest.Open(t, fake, store.Config{
		Name: "settings", Path: filepath.Join(directory, "settings.db"),
		Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = opened.Close() })

	owner, err := migrations.Settings()
	if err != nil {
		t.Fatalf("migrations: %v", err)
	}
	if err := store.Migrate(t.Context(), opened, backups, owner); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	cache, err := settings.NewCache(t.Context(), opened)
	if err != nil {
		t.Fatalf("NewCache: %v", err)
	}

	works := &fakeWorksReader{}
	workDetail := &fakeWorkDetailReader{}
	subtitles := &fakeSubtitleService{}
	worksMonitor := &fakeWorksMonitor{}
	workEditor := &fakeWorkEditor{}
	discoverRefresher := &fakeDiscoverRefresher{}
	search := &fakeSearchReader{}
	unidentified := &fakeUnidentifiedReader{}
	defects := &fakeDefects{}
	filesCounters := &fakeFilesCounters{}
	unidentifiedResolver := &fakeUnidentifiedResolver{}
	artwork := &fakeArtworkReader{}
	playback := &fakePlayback{}
	remoteImages := &fakeRemoteImages{keys: map[string]string{}}
	people := &fakePeopleReader{}
	organisations := &fakeOrganisationsReader{}
	subscriber := &fakePeopleSubscriber{}
	artistActions := &fakeArtistActions{}
	follower := &fakeFollower{}
	blockedContent := &fakeBlockedContentLister{}
	favorites := &fakeFavorites{}
	packs := &fakePackLister{}
	removeAndBlocker := &fakeRemoveAndBlocker{}
	watchState := &fakeWatchState{}
	importSessions := &fakeImportSessionLister{}
	importInspector := &fakeImportInspector{}
	unreadable := &fakeUnreadableFiles{count: 4}
	discoverPool := &fakeDiscoverPool{}
	discoverRows := &fakeDiscoverRows{}
	fingerprintRetrier := &fakeFingerprintRetrier{}
	drainStarter := &fakeDrainStarter{}
	moveJobs := &fakeMoveJobLister{}
	renameStarter := &fakeRenameStarter{}
	namingSchemes := &fakeNamingSchemes{}
	calendar := &fakeCalendar{}
	history := &fakeHistory{}
	queue := &fakeQueue{}
	libraryTracks := &fakeLibraryTracksReader{}
	scheduler := &fakeScheduler{states: map[string]jobs.ScheduleRun{}}
	cacheManager := &fakeCacheManager{}
	diskManager := &fakeDiskManager{}
	taskHistory := &fakeTaskHistory{}
	memoryCopies := &fakeMemoryCopies{}
	hidden := map[string]bool{}
	tuned := map[string]apiserver.ProviderTune{}
	definitions := &fakeDefinitions{}
	webhooks := &fakeWebhooks{}
	inbound := &fakeInbound{}
	workAdder := &fakeWorkAdder{}
	transcodeItems := &fakeTranscodePipeline{}
	imageCrops := &fakeImageCrops{}
	requests := &fakeRequests{}
	releaseFilters := &fakeReleaseFilters{}
	arrSync := &fakeArrSync{}
	indexerTester := &fakeConnectionTester{}
	downloaderTester := &fakeConnectionTester{}
	candidateSearcher := &fakeCandidateSearcher{}
	wantedParts := &fakeWantedParts{}
	scans := &fakeScans{}
	statistics := &fakeStatistics{}
	crossovers := &fakeCrossovers{}
	similarVideos := &fakeSimilarVideos{}
	duplicates := &fakeDuplicates{}
	importLists := &fakeImportListSync{previewed: map[int64]string{}, cache: cache}
	fsys := fsx.NewMem(fake)
	running, jobRegistry := jobs.NewRunning(fake), jobs.NewRegistry()
	logged := logbuffer.NewRing(slog.NewTextHandler(io.Discard, nil), 100)
	resumed := &[]string{}
	serverConfig := apiserver.Config{
		Bind: "127.0.0.1", Port: 0, BaseURL: "/",
		Running: running, JobRegistry: jobRegistry,
		Checker:                fakeChecker{},
		Works:                  works,
		WorkDetail:             workDetail,
		Subtitles:              subtitles,
		FileRates:              func(context.Context, int64) ([]apiserver.FileRateView, error) { return statistics.fileRates, nil },
		Bazarr:                 fakeBazarr{},
		WorksMonitor:           worksMonitor,
		WorkEditor:             workEditor,
		DiscoverRefresher:      discoverRefresher,
		Duplicates:             duplicates,
		SimilarVideos:          similarVideos,
		Links:                  &fakeLinks{},
		Search:                 search,
		Unidentified:           unidentified,
		FileDefects:            defects,
		FilesCounters:          filesCounters,
		UnidentifiedResolver:   unidentifiedResolver,
		Artwork:                artwork,
		Playback:               playback,
		PreviewsDir:            "/config/previews",
		RemoteImages:           remoteImages,
		PictureWait:            200 * time.Millisecond,
		People:                 people,
		Organisations:          organisations,
		PersonRemover:          subscriber,
		Follower:               follower,
		ArtistActions:          artistActions,
		BlockedContent:         blockedContent,
		Favorites:              favorites,
		Packs:                  packs,
		RemoveAndBlocker:       removeAndBlocker,
		WatchState:             watchState,
		ImportSessions:         importSessions,
		ImportInspector:        importInspector,
		UnreadableFiles:        unreadable,
		DiscoverPool:           discoverPool,
		DiscoverRows:           discoverRows,
		FingerprintRetrier:     fingerprintRetrier,
		DrainStarter:           drainStarter,
		MoveJobs:               moveJobs,
		RenameStarter:          renameStarter,
		NamingSchemes:          namingSchemes,
		Calendar:               calendar,
		History:                history,
		Queue:                  queue,
		FS:                     fsys,
		ConfigPath:             configPath,
		ConfigSecrets:          []string{"ab/cd+ef/gh+ij="},
		DownloadRoots:          apiserver.FilesystemRoots{FS: fsys},
		Scheduler:              scheduler,
		CacheManager:           cacheManager,
		DiskManager:            diskManager,
		TaskHistory:            taskHistory,
		MemoryCopies:           memoryCopies,
		WorkAdder:              workAdder,
		TranscodeItems:         transcodeItems,
		ImageCrops:             imageCrops,
		ArtworkChoices:         fakeArtworkChoices{},
		Requests:               requests,
		WorkReleaseFilters:     releaseFilters,
		ArrSync:                arrSync,
		IndexerTester:          indexerTester,
		DownloaderTester:       downloaderTester,
		DownloaderKinds:        fakeDownloaderKinds{},
		IndexerKinds:           fakeIndexerKinds{},
		ProviderHidden:         func(kind, key string) bool { return hidden[kind+"/"+key] },
		ProviderTuned:          func(kind, key string) apiserver.ProviderTune { return tuned[kind+"/"+key] },
		ProviderDefinitions:    definitions,
		Webhooks:               webhooks,
		InboundWebhooks:        inbound,
		CandidateSearcher:      candidateSearcher,
		WantedParts:            wantedParts,
		Scans:                  scans,
		Statistics:             statistics,
		Crossovers:             crossovers,
		ImportLists:            importLists,
		ImagesDir:              testImagesDir,
		LibrarySize:            librarySize,
		Navigation:             navigation,
		MediaTypes:             fakeMediaTypes{},
		LibraryTracks:          libraryTracks,
		LibraryArtists:         libraryArtists,
		Clock:                  fake,
		Logger:                 slog.New(logged),
		LogReader:              fakeLogs{logged},
		ResumeMetadataProvider: func(key string) { *resumed = append(*resumed, key) },
		Auth: apiserver.AuthConfig{
			Mode:     apiserver.AuthLocal,
			Sessions: auth.NewSessions([]byte("0123456789abcdef0123456789abcdef"), fake, time.Hour),
			Settings: cache,
			Registry: registry,
			Clock:    fake,
		},
	}
	for _, change := range configure {
		change(&serverConfig)
	}
	server, err := apiserver.New(serverConfig)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return worksFixture{
		logged: logged, resumed: resumed,
		hidden: hidden, tuned: tuned, definitions: definitions, webhooks: webhooks, inbound: inbound,
		server: server, running: running, jobRegistry: jobRegistry, cache: cache, works: works, workDetail: workDetail, subtitles: subtitles, worksMonitor: worksMonitor, workEditor: workEditor, discoverRefresher: discoverRefresher,
		scans: scans, statistics: statistics,
		wantedParts: wantedParts, crossovers: crossovers, similarVideos: similarVideos, duplicates: duplicates, importLists: importLists,
		defects: defects, filesCounters: filesCounters, search: search, unidentified: unidentified, unidentifiedResolver: unidentifiedResolver,
		artwork: artwork, playback: playback, remoteImages: remoteImages, people: people, organisations: organisations, subscriber: subscriber, artistActions: artistActions,
		follower:       follower,
		blockedContent: blockedContent, favorites: favorites, packs: packs, removeAndBlocker: removeAndBlocker, watchState: watchState,
		importSessions: importSessions, importInspector: importInspector, unreadable: unreadable, discoverPool: discoverPool, discoverRows: discoverRows,
		fingerprintRetrier: fingerprintRetrier,
		drainStarter:       drainStarter, moveJobs: moveJobs, renameStarter: renameStarter, namingSchemes: namingSchemes, calendar: calendar,
		history:       history,
		queue:         queue,
		libraryTracks: libraryTracks, scheduler: scheduler, cacheManager: cacheManager, diskManager: diskManager, taskHistory: taskHistory, memoryCopies: memoryCopies, workAdder: workAdder, transcodeItems: transcodeItems, imageCrops: imageCrops, requests: requests, releaseFilters: releaseFilters,
		arrSync: arrSync, indexerTester: indexerTester, downloaderTester: downloaderTester,
		candidateSearcher: candidateSearcher, fsys: fsys, clock: fake,
	}
}

func (f worksFixture) do(request *http.Request) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(recorder, request)
	return recorder
}

func (f worksFixture) createUser(t *testing.T, username string, role settings.Role) settings.User {
	t.Helper()
	hashed, err := auth.HashPassword(testPassword)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	user, err := f.cache.CreateUser(t.Context(), f.clock, username, hashed, role)
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	return user
}

func (f worksFixture) signIn(t *testing.T, username string) []*http.Cookie {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login",
		strings.NewReader(`{"username":"`+username+`","password":"`+testPassword+`"}`))
	request.Header.Set("Content-Type", "application/json")

	recorder := f.do(request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("login: %d (%s)", recorder.Code, recorder.Body)
	}
	return recorder.Result().Cookies()
}

func (f worksFixture) createCategoryWithRoot(t *testing.T, name string, rootPath string) (settings.Category, settings.RootFolder) {
	t.Helper()
	category, err := f.cache.CreateCategory(t.Context(), "music", name, 100)
	if err != nil {
		t.Fatalf("CreateCategory: %v", err)
	}
	root, err := f.cache.CreateRootFolder(t.Context(), rootPath, name)
	if err != nil {
		t.Fatalf("CreateRootFolder: %v", err)
	}
	if err := f.cache.AttachRootFolder(t.Context(), settings.CategoryRoot{
		CategoryID: category.ID, RootFolderID: root.ID, AcceptsNew: true,
	}); err != nil {
		t.Fatalf("AttachRootFolder: %v", err)
	}
	return category, root
}

func authedGet(t *testing.T, cookies []*http.Cookie, target string) *http.Request {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, target, nil)
	for _, cookie := range cookies {
		request.AddCookie(cookie)
	}
	return request
}

// An admin is a system identity (authz.Access.system), which VisibleCategoryIDs
// treats as "every category" -- so an admin still only sees works under a root
// folder some category actually claims, never truly unfiltered.
func TestListWorks_AdminSeesRootFoldersOfEveryCategory(t *testing.T) {
	fixture := newWorksFixture(t)
	_, rootA := fixture.createCategoryWithRoot(t, "Music", "/media/music")
	_, rootB := fixture.createCategoryWithRoot(t, "Soundtracks", "/media/soundtracks")
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/works"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d (%s)", recorder.Code, recorder.Body)
	}

	got := fixture.works.lastFilter.RootFolderIDs
	slices.Sort(got)
	want := []int64{rootA.ID, rootB.ID}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("RootFolderIDs = %v, want %v", got, want)
	}
}

// The core guarantee: a readonly user with access to only one category must
// never have the other category's root folder reach the library query.
func TestListWorks_ExcludesRootFoldersOfCategoriesNotGranted(t *testing.T) {
	fixture := newWorksFixture(t)
	visible, rootVisible := fixture.createCategoryWithRoot(t, "Music", "/media/music")
	_, rootHidden := fixture.createCategoryWithRoot(t, "Private Stash", "/media/private")
	user := fixture.createUser(t, "listener", settings.RoleReadonly)
	if err := fixture.cache.SetCategoryAccess(t.Context(), user.ID, visible.ID, settings.PermissionRead); err != nil {
		t.Fatalf("SetCategoryAccess: %v", err)
	}
	cookies := fixture.signIn(t, "listener")

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/works"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d (%s)", recorder.Code, recorder.Body)
	}

	got := fixture.works.lastFilter.RootFolderIDs
	if slices.Contains(got, rootHidden.ID) {
		t.Errorf("RootFolderIDs = %v, must not include the ungranted category's root %d", got, rootHidden.ID)
	}
	if !slices.Contains(got, rootVisible.ID) {
		t.Errorf("RootFolderIDs = %v, must include the granted category's root %d", got, rootVisible.ID)
	}
}

// A user granted nothing must produce a non-nil empty filter -- nil means
// unfiltered (library.WorkFilter's own distinction), which here would mean
// showing every category's works to someone who can see none of them.
func TestListWorks_NoGrantsProducesNonNilEmptyFilter(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createCategoryWithRoot(t, "Music", "/media/music")
	fixture.createUser(t, "nobody", settings.RoleReadonly)
	cookies := fixture.signIn(t, "nobody")

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/works"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d (%s)", recorder.Code, recorder.Body)
	}

	got := fixture.works.lastFilter.RootFolderIDs
	if got == nil {
		t.Fatal("RootFolderIDs is nil, want a non-nil empty slice -- nil is unfiltered")
	}
	if len(got) != 0 {
		t.Errorf("RootFolderIDs = %v, want empty: this user has no category grants", got)
	}
}

func TestListWorks_CategoryIDNarrowsToOneCategory(t *testing.T) {
	fixture := newWorksFixture(t)
	first, rootFirst := fixture.createCategoryWithRoot(t, "Music", "/media/music")
	second, _ := fixture.createCategoryWithRoot(t, "Soundtracks", "/media/soundtracks")
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/works?category_id="+itoa(first.ID)))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d (%s)", recorder.Code, recorder.Body)
	}

	got := fixture.works.lastFilter.RootFolderIDs
	if !slices.Equal(got, []int64{rootFirst.ID}) {
		t.Errorf("RootFolderIDs = %v, want just %d's root", got, first.ID)
	}
	_ = second
}

// Invariant 37: naming a category the caller cannot read answers 404, never 403
// (which would confirm the category exists at all) and never 200 with an
// unfiltered list (which would ignore the parameter silently).
func TestListWorks_CategoryIDForAnUngrantedCategoryAnswers404(t *testing.T) {
	fixture := newWorksFixture(t)
	_, _ = fixture.createCategoryWithRoot(t, "Music", "/media/music")
	hidden, _ := fixture.createCategoryWithRoot(t, "Private Stash", "/media/private")
	user := fixture.createUser(t, "listener", settings.RoleReadonly)
	if err := fixture.cache.SetCategoryAccess(t.Context(), user.ID, hidden.ID, settings.PermissionNone); err != nil {
		t.Fatalf("SetCategoryAccess: %v", err)
	}
	cookies := fixture.signIn(t, "listener")

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/works?category_id="+itoa(hidden.ID)))
	if recorder.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404 for a category this caller cannot read", recorder.Code)
	}
}

func TestListWorks_ResponseShapeAndCursor(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createCategoryWithRoot(t, "Music", "/media/music")
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	year := int64(1997)
	fixture.works.rows = []apiserver.WorkRow{
		{ID: 1, MediaType: "music", Title: "KI Pecezinu", SortTitle: "ki pecezinu", Year: &year,
			AddedAt: fixture.clock.Now(), UpdatedAt: fixture.clock.Now()},
		{ID: 2, MediaType: "music", Title: "Zor A", SortTitle: "zor a",
			AddedAt: fixture.clock.Now(), UpdatedAt: fixture.clock.Now()},
	}

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/works?limit=1"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d (%s)", recorder.Code, recorder.Body)
	}

	var body struct {
		Items []struct {
			ID    int64  `json:"id"`
			Title string `json:"title"`
			Year  *int   `json:"year"`
		} `json:"items"`
		NextCursor string `json:"next_cursor"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(body.Items) != 1 || body.Items[0].Title != "KI Pecezinu" {
		t.Fatalf("items = %+v, want exactly the first row (limit=1)", body.Items)
	}
	if body.Items[0].Year == nil || *body.Items[0].Year != 1997 {
		t.Errorf("Year = %v, want 1997", body.Items[0].Year)
	}
	if body.NextCursor == "" {
		t.Error("NextCursor is empty, want a cursor: there is a second row beyond the limit")
	}
}

func TestListWorks_ArtistFieldPassesThrough(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createCategoryWithRoot(t, "Music", "/media/music")
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	artist := "Katupoken"
	fixture.works.rows = []apiserver.WorkRow{
		{ID: 1, MediaType: "music", Title: "KI Pecezinu", SortTitle: "ki pecezinu", Artist: &artist,
			AddedAt: fixture.clock.Now(), UpdatedAt: fixture.clock.Now()},
	}

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/works"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d (%s)", recorder.Code, recorder.Body)
	}

	var body struct {
		Items []struct {
			Artist *string `json:"artist"`
		} `json:"items"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(body.Items) != 1 || body.Items[0].Artist == nil || *body.Items[0].Artist != "Katupoken" {
		t.Fatalf("items = %+v, want an artist of Katupoken", body.Items)
	}
}

func TestListWorks_SortAndDirReachTheFilter(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createCategoryWithRoot(t, "Music", "/media/music")
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/works?sort=year&dir=desc"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d (%s)", recorder.Code, recorder.Body)
	}
	if fixture.works.lastFilter.Sort != apiserver.WorkSortYear {
		t.Errorf("Sort = %q, want year", fixture.works.lastFilter.Sort)
	}
	if fixture.works.lastFilter.Direction != apiserver.SortDescending {
		t.Errorf("Direction = %q, want desc", fixture.works.lastFilter.Direction)
	}
}

// Wanted's "Last searched" column: the sort is accepted and its cursor carries the search time.
func TestListWorks_SortBySearchedPagesOnTheSearchTime(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createCategoryWithRoot(t, "Music", "/media/music")
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")
	searched := time.Unix(1_700_000_000, 0)
	fixture.works.rows = []apiserver.WorkRow{
		{ID: 1, Title: "A", LastSearchedAt: &searched}, {ID: 2, Title: "B"},
	}

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/works?sort=searched&limit=1"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d (%s)", recorder.Code, recorder.Body)
	}
	var body struct {
		NextCursor string `json:"next_cursor"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	recorder = fixture.do(authedGet(t, cookies, "/api/v1/works?sort=searched&cursor="+body.NextCursor))
	if recorder.Code != http.StatusOK {
		t.Fatalf("second page: status %d (%s)", recorder.Code, recorder.Body)
	}
	if fixture.works.lastFilter.Sort != apiserver.WorkSortSearched || fixture.works.lastCursor.SortSearched != searched.Unix() {
		t.Errorf("sort %q, cursor %+v; want searched, SortSearched %d",
			fixture.works.lastFilter.Sort, fixture.works.lastCursor, searched.Unix())
	}
}

func TestListWorks_FreshReachesTheFilter(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createCategoryWithRoot(t, "Music", "/media/music")
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/works?fresh=true"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d (%s)", recorder.Code, recorder.Body)
	}
	if !fixture.works.lastFilter.Fresh {
		t.Errorf("Fresh = false, want true")
	}
}

// The Wanted screen listed complete albums too: the hand-written route never read wanted.
func TestListWorks_WantedReachesTheFilter(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createCategoryWithRoot(t, "Music", "/media/music")
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/works?wanted=true"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d (%s)", recorder.Code, recorder.Body)
	}
	if !fixture.works.lastFilter.Wanted {
		t.Errorf("Wanted = false, want true")
	}
}

// Wanted -> Cutoff Unmet listed every album: the hand-written route never read cutoff_unmet (2026-09-30),
// the same miss wanted once had.
func TestListWorks_CutoffUnmetReachesTheFilter(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createCategoryWithRoot(t, "Music", "/media/music")
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/works?cutoff_unmet=true"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d (%s)", recorder.Code, recorder.Body)
	}
	if !fixture.works.lastFilter.CutoffUnmet || fixture.works.lastFilter.Wanted {
		t.Errorf("filter = %+v, want CutoffUnmet alone", fixture.works.lastFilter)
	}
}

func TestListWorks_FreshDefaultsToFalse(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createCategoryWithRoot(t, "Music", "/media/music")
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/works"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d (%s)", recorder.Code, recorder.Body)
	}
	if fixture.works.lastFilter.Fresh {
		t.Errorf("Fresh = true, want false when the query omits it")
	}
}

func TestListWorks_UnknownSortAnswers400(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/works?sort=runtime"))
	if recorder.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400: runtime is not a valid sort column", recorder.Code)
	}
}

// A year-sorted page's next_cursor must round-trip through the year cursor
// codec, not the title one -- worksCursorFor's whole reason to exist.
func TestListWorks_YearSortedCursorRoundTrips(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createCategoryWithRoot(t, "Music", "/media/music")
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	first := int64(1990)
	second := int64(2010)
	fixture.works.rows = []apiserver.WorkRow{
		{ID: 1, MediaType: "music", Title: "Older", SortTitle: "older", Year: &first,
			AddedAt: fixture.clock.Now(), UpdatedAt: fixture.clock.Now()},
		{ID: 2, MediaType: "music", Title: "Newer", SortTitle: "newer", Year: &second,
			AddedAt: fixture.clock.Now(), UpdatedAt: fixture.clock.Now()},
	}

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/works?sort=year&limit=1"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d (%s)", recorder.Code, recorder.Body)
	}
	var body struct {
		NextCursor string `json:"next_cursor"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if body.NextCursor == "" {
		t.Fatal("NextCursor is empty, want a cursor")
	}

	recorder = fixture.do(authedGet(t, cookies, "/api/v1/works?sort=year&cursor="+body.NextCursor))
	if recorder.Code != http.StatusOK {
		t.Fatalf("second page status %d (%s)", recorder.Code, recorder.Body)
	}
	if fixture.works.lastCursor.SortYear != 1990 || fixture.works.lastCursor.ID != 1 {
		t.Errorf("decoded cursor = %+v, want SortYear 1990, ID 1", fixture.works.lastCursor)
	}
}

// The artist order carries two text values in one cursor; a title or artist
// containing the characters a naive separator would use must survive intact.
func TestListWorks_ArtistSortedCursorRoundTrips(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createCategoryWithRoot(t, "Music", "/media/music")
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	artist := "XT/QK + Friends: Live"
	fixture.works.rows = []apiserver.WorkRow{
		{ID: 7, MediaType: "music", Title: "Kata in Mifed", SortTitle: "kata in mifed: remaster | 2020",
			Artist: &artist, ArtistSortName: "XT/QK + Friends: Live",
			AddedAt: fixture.clock.Now(), UpdatedAt: fixture.clock.Now()},
		{ID: 8, MediaType: "music", Title: "Bopacem to Nedu", SortTitle: "bopacem to nedu",
			AddedAt: fixture.clock.Now(), UpdatedAt: fixture.clock.Now()},
	}

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/works?sort=artist&limit=1"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d (%s)", recorder.Code, recorder.Body)
	}
	var body struct {
		NextCursor string `json:"next_cursor"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if body.NextCursor == "" {
		t.Fatal("NextCursor is empty, want a cursor")
	}

	recorder = fixture.do(authedGet(t, cookies, "/api/v1/works?sort=artist&cursor="+body.NextCursor))
	if recorder.Code != http.StatusOK {
		t.Fatalf("second page status %d (%s)", recorder.Code, recorder.Body)
	}
	want := apiserver.WorksCursor{SortArtist: "XT/QK + Friends: Live", SortTitle: "kata in mifed: remaster | 2020", ID: 7}
	if fixture.works.lastCursor != want {
		t.Errorf("decoded cursor = %+v, want %+v", fixture.works.lastCursor, want)
	}
	if fixture.works.lastFilter.Sort != apiserver.WorkSortArtist {
		t.Errorf("filter sort = %q, want artist", fixture.works.lastFilter.Sort)
	}
}

func itoa(v int64) string {
	return strconv.FormatInt(v, 10)
}

type fakeUnreadableFiles struct {
	count int64
	calls int
}

func (f *fakeUnreadableFiles) Retry(context.Context) (int64, error) {
	f.calls++
	return f.count, nil
}

// The status filter reaches the reader through the real router, and an unknown one is refused, not ignored.
func TestListWorks_StatusReachesTheReaderAndAnUnknownOneIsRefused(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createCategoryWithRoot(t, "Music", "/media/music")
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	for _, status := range []string{"present", "missing", "wanted", "incomplete", "unmonitored", "needs_transcode"} {
		recorder := fixture.do(authedGet(t, cookies, "/api/v1/works?status="+status))
		if recorder.Code != http.StatusOK {
			t.Fatalf("status=%s: %d (%s)", status, recorder.Code, recorder.Body)
		}
		if got := fixture.works.lastFilter.Status; got != status {
			t.Errorf("status=%s reached the reader as %q", status, got)
		}
	}
	if recorder := fixture.do(authedGet(t, cookies, "/api/v1/works?status=bogus")); recorder.Code != http.StatusBadRequest {
		t.Errorf("status=bogus = %d, want 400", recorder.Code)
	}
}
